package otel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	otelsdk "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/capstan-operator/capstan/internal/telemetry"
)

const (
	EndpointEnv = "OTEL_EXPORTER_OTLP_ENDPOINT"

	protocolGRPC = "grpc"
	protocolHTTP = "http/protobuf"

	flushTimeout = 3 * time.Second
	scope        = "github.com/capstan-operator/capstan"
)

var (
	installed atomic.Pointer[Tracing]
	installMu sync.Mutex
)

// Tracing is the tracer provider of the process and what it exports to.
type Tracing struct {
	Endpoint string
	Protocol string

	provider *sdktrace.TracerProvider
	tracer   trace.Tracer
	health   *exportHealth
	stop     sync.Once
}

// Config says how Install builds the provider. A zero Logger uses slog.Default at the time of each line.
type Config struct {
	Name   string
	Logger *slog.Logger
}

// Enabled tells whether the environment turns tracing on.
func Enabled() bool {
	return EndpointFromEnv() != "" && !strings.EqualFold(strings.TrimSpace(os.Getenv("OTEL_SDK_DISABLED")), "true")
}

// ProtocolFromEnv returns the OTLP protocol the environment asks for, grpc when it names none.
func ProtocolFromEnv() (string, error) {
	raw := strings.TrimSpace(firstEnv("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL", "OTEL_EXPORTER_OTLP_PROTOCOL"))
	switch raw {
	case "", protocolGRPC:
		return protocolGRPC, nil
	case protocolHTTP:
		return protocolHTTP, nil
	}

	return "", fmt.Errorf("OTEL_EXPORTER_OTLP_PROTOCOL is %q, want grpc or http/protobuf", raw)
}

// EndpointFromEnv returns the endpoint spans go to.
func EndpointFromEnv() string {
	return firstEnv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", EndpointEnv)
}

func firstEnv(keys ...string) string {
	for _, key := range keys {
		if value := os.Getenv(key); value != "" {
			return value
		}
	}

	return ""
}

// Install turns tracing on when the environment asks for it, and returns nil when it does not.
// It sets the process's tracer, the W3C propagator and the handler of exporter errors.
func Install(ctx context.Context, cfg Config) (*Tracing, error) {
	if !Enabled() {
		return nil, nil
	}
	installMu.Lock()
	defer installMu.Unlock()
	if existing := installed.Load(); existing != nil {
		return existing, nil
	}
	protocol, err := ProtocolFromEnv()
	if err != nil {
		return nil, err
	}
	exporter, err := newExporter(ctx, protocol)
	if err != nil {
		return nil, fmt.Errorf("create the trace exporter: %w", err)
	}

	return start(ctx, exporter, protocol, cfg)
}

func newExporter(ctx context.Context, protocol string) (sdktrace.SpanExporter, error) {
	if protocol == protocolHTTP {
		return otlptracehttp.New(ctx)
	}

	return otlptracegrpc.New(ctx)
}

func start(ctx context.Context, exporter sdktrace.SpanExporter, protocol string, cfg Config) (*Tracing, error) {
	res, err := newResource(ctx, cfg.Name)
	if err != nil {
		_ = exporter.Shutdown(ctx)

		return nil, fmt.Errorf("describe the service: %w", err)
	}
	p := &Tracing{Endpoint: EndpointFromEnv(), Protocol: protocol}
	p.health = &exportHealth{endpoint: p.Endpoint, protocol: protocol, logger: cfg.Logger}
	p.provider = sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(&watchedExporter{SpanExporter: exporter, health: p.health}),
		sdktrace.WithResource(res),
	)
	p.tracer = p.provider.Tracer(scope)
	otelsdk.SetTextMapPropagator(propagation.TraceContext{})
	otelsdk.SetErrorHandler(otelsdk.ErrorHandlerFunc(p.health.failed))
	installed.Store(p)

	return p, nil
}

func newResource(ctx context.Context, name string) (*resource.Resource, error) {
	attrs := []attribute.KeyValue{attribute.String("service.name", name), attribute.String("service.instance.id", uuid.NewString())}
	if version := mainVersion(); version != "" {
		attrs = append(attrs, attribute.String("service.version", version))
	}
	if pod := os.Getenv("POD_NAME"); pod != "" {
		attrs = append(attrs, attribute.String("k8s.pod.name", pod))
	}
	if namespace := os.Getenv("POD_NAMESPACE"); namespace != "" {
		attrs = append(attrs, attribute.String("k8s.namespace.name", namespace))
	}

	return resource.New(ctx, resource.WithAttributes(attrs...), resource.WithFromEnv(), resource.WithTelemetrySDK())
}

func mainVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "(devel)" {
		return ""
	}

	return info.Main.Version
}

// Shutdown sends the spans still waiting and stops the provider. A second call does nothing.
func (p *Tracing) Shutdown(ctx context.Context) error {
	if p == nil {
		return nil
	}
	var err error
	p.stop.Do(func() {
		installed.CompareAndSwap(p, nil)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flushTimeout)
		defer cancel()
		err = p.provider.Shutdown(ctx)
	})

	return err
}

// Describe returns the row of the about command.
func Describe() string {
	if !Enabled() {
		return "off"
	}
	protocol, _ := ProtocolFromEnv()

	return fmt.Sprintf("on, %s (%s)", EndpointFromEnv(), protocol)
}

type watchedExporter struct {
	sdktrace.SpanExporter
	health *exportHealth
}

func (e *watchedExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	err := e.SpanExporter.ExportSpans(ctx, spans)
	if err == nil {
		e.health.succeeded()
	} else if !errors.Is(err, context.Canceled) {
		e.health.failed(err)
	}

	return err
}

type exportHealth struct {
	endpoint string
	protocol string
	logger   *slog.Logger

	mu      sync.Mutex
	failing bool
}

func (h *exportHealth) log() *slog.Logger {
	if h.logger != nil {
		return h.logger
	}

	return slog.Default()
}

func (h *exportHealth) failed(err error) {
	h.mu.Lock()
	first := !h.failing
	h.failing = true
	h.mu.Unlock()
	if first {
		h.log().Warn("cannot export traces, unset OTEL_EXPORTER_OTLP_ENDPOINT to turn tracing off or run a collector at the endpoint",
			"endpoint", h.endpoint, "protocol", h.protocol, "err", err)
	}
}

func (h *exportHealth) succeeded() {
	h.mu.Lock()
	recovered := h.failing
	h.failing = false
	h.mu.Unlock()
	if recovered {
		h.log().Info("trace export recovered", "endpoint", h.endpoint, "protocol", h.protocol)
	}
}

// Ensure returns ctx carrying the installed tracer when ctx has none.
func Ensure(ctx context.Context) context.Context {
	if telemetry.Tracer(ctx) != nil {
		return ctx
	}
	if p := installed.Load(); p != nil {
		return telemetry.WithTracer(ctx, p.tracer)
	}

	return ctx
}

// Tracer returns ctx's tracer, else the installed one, or nil when the application exports no traces.
func Tracer(ctx context.Context) trace.Tracer {
	return telemetry.Tracer(Ensure(ctx))
}

// Start begins a span named name under ctx's span and returns a function that ends it, marked as failed when given an error. It starts nothing when the application exports no traces.
func Start(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, func(error)) {
	ctx = Ensure(ctx)
	tracer := telemetry.Tracer(ctx)
	if tracer == nil {
		return ctx, func(error) {}
	}
	ctx, span := tracer.Start(ctx, name, trace.WithAttributes(attrs...))

	return ctx, func(err error) { telemetry.End(span, err) }
}
