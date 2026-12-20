package otel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	otelsdk "go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/capstan-operator/capstan/internal/telemetry"
)

type scriptedExporter struct {
	mu       sync.Mutex
	failures int
	spans    []sdktrace.ReadOnlySpan
}

func (e *scriptedExporter) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.failures > 0 {
		e.failures--

		return errors.New("connection refused")
	}
	e.spans = append(e.spans, spans...)

	return nil
}

func (e *scriptedExporter) Shutdown(context.Context) error { return nil }

func (e *scriptedExporter) exported() []sdktrace.ReadOnlySpan {
	e.mu.Lock()
	defer e.mu.Unlock()

	return append([]sdktrace.ReadOnlySpan(nil), e.spans...)
}

func tracing(t *testing.T, exporter sdktrace.SpanExporter, logger *slog.Logger, name string) *Tracing {
	t.Helper()
	t.Setenv(EndpointEnv, "http://otel-collector:4317")
	p, err := start(t.Context(), exporter, protocolGRPC, Config{Name: name, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = p.Shutdown(context.Background())
		otelsdk.SetErrorHandler(otelsdk.ErrorHandlerFunc(func(error) {}))
	})

	return p
}

func emit(t *testing.T, p *Tracing, name string) error {
	t.Helper()
	_, span := p.tracer.Start(t.Context(), name)
	span.End()

	return p.provider.ForceFlush(t.Context())
}

func resourceOf(t *testing.T, exporter *scriptedExporter) map[string]string {
	t.Helper()
	spans := exporter.exported()
	if len(spans) == 0 {
		t.Fatal("no span was exported")
	}
	got := map[string]string{}
	for _, kv := range spans[0].Resource().Attributes() {
		got[string(kv.Key)] = kv.Value.String()
	}

	return got
}

func TestAFailedExportIsLoggedOnceAndItsRecoveryOnce(t *testing.T) {
	var out bytes.Buffer
	exporter := &scriptedExporter{failures: 2}
	p := tracing(t, exporter, slog.New(slog.NewTextHandler(&out, nil)), "caches")

	for range 4 {
		_ = emit(t, p, "reconcile Cache")
	}

	log := out.String()
	if strings.Count(log, "cannot export traces") != 1 || strings.Count(log, "trace export recovered") != 1 {
		t.Fatalf("log:\n%s", log)
	}
	if !strings.Contains(log, "level=WARN") || !strings.Contains(log, "endpoint=http://otel-collector:4317") || !strings.Contains(log, "OTEL_EXPORTER_OTLP_ENDPOINT") {
		t.Fatalf("the warning misses the endpoint or the hint:\n%s", log)
	}
}

func TestAnErrorTheExporterReportsToOpenTelemetryIsLoggedOnce(t *testing.T) {
	var out bytes.Buffer
	tracing(t, &scriptedExporter{}, slog.New(slog.NewTextHandler(&out, nil)), "caches")

	otelsdk.Handle(errors.New("first"))
	otelsdk.Handle(errors.New("second"))

	if got := strings.Count(out.String(), "cannot export traces"); got != 1 {
		t.Fatalf("%d warnings:\n%s", got, out.String())
	}
}

func TestTheServiceNameIsTheOperatorNameAndThePodComesFromItsEnvironment(t *testing.T) {
	t.Setenv("POD_NAME", "caches-7d9f")
	t.Setenv("POD_NAMESPACE", "operators")
	exporter := &scriptedExporter{}
	p := tracing(t, exporter, nil, "caches")

	if err := emit(t, p, "reconcile Cache"); err != nil {
		t.Fatal(err)
	}

	got := resourceOf(t, exporter)
	if got["service.name"] != "caches" || got["k8s.pod.name"] != "caches-7d9f" || got["k8s.namespace.name"] != "operators" {
		t.Fatalf("resource = %v", got)
	}
}

func TestOtelServiceNameAndResourceAttributesOverrideTheDefaults(t *testing.T) {
	t.Setenv("OTEL_SERVICE_NAME", "billing-operator")
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "deployment.environment=staging")
	exporter := &scriptedExporter{}
	p := tracing(t, exporter, nil, "caches")

	if err := emit(t, p, "reconcile Cache"); err != nil {
		t.Fatal(err)
	}

	got := resourceOf(t, exporter)
	if got["service.name"] != "billing-operator" || got["deployment.environment"] != "staging" {
		t.Fatalf("resource = %v", got)
	}
}

func TestWithoutTheEndpointNoTracerIsInstalled(t *testing.T) {
	t.Setenv(EndpointEnv, "")

	p, err := Install(t.Context(), Config{Name: "caches"})

	if p != nil || err != nil || Tracer(t.Context()) != nil {
		t.Fatalf("provider = %v, err = %v, tracer = %v", p, err, Tracer(t.Context()))
	}
}

func TestOtelSdkDisabledKeepsTracingOffWhateverTheEndpoint(t *testing.T) {
	t.Setenv(EndpointEnv, "http://localhost:4317")
	t.Setenv("OTEL_SDK_DISABLED", "true")

	p, err := Install(t.Context(), Config{Name: "caches"})

	if p != nil || err != nil || Describe() != "off" {
		t.Fatalf("provider = %v, err = %v, describe = %q", p, err, Describe())
	}
}

func TestAnUnknownProtocolIsRefusedWithTheValuesItAccepts(t *testing.T) {
	t.Setenv(EndpointEnv, "http://localhost:4317")
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/json")

	_, err := Install(t.Context(), Config{Name: "caches"})

	if err == nil || !strings.Contains(err.Error(), "grpc or http/protobuf") {
		t.Fatalf("err = %v", err)
	}
}

func TestDescribeNamesTheEndpointAndTheProtocolWithGrpcAsTheDefault(t *testing.T) {
	t.Setenv(EndpointEnv, "http://otel-collector:4317")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")

	overGRPC := Describe()
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")
	overHTTP := Describe()

	if overGRPC != "on, http://otel-collector:4317 (grpc)" || overHTTP != "on, http://otel-collector:4317 (http/protobuf)" {
		t.Fatalf("grpc = %q, http = %q", overGRPC, overHTTP)
	}
}

func TestSpansReachACollectorOverHTTPProtobufWhenTheProtocolAsksForIt(t *testing.T) {
	paths := make(chan string, 8)
	collector := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		paths <- r.URL.Path
	}))
	t.Cleanup(collector.Close)
	t.Setenv(EndpointEnv, collector.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")
	p, err := Install(t.Context(), Config{Name: "caches"})
	if err != nil {
		t.Fatal(err)
	}

	_, span := Tracer(t.Context()).Start(t.Context(), "reconcile Cache")
	span.End()
	if err := p.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}

	if got := <-paths; got != "/v1/traces" {
		t.Fatalf("path = %q", got)
	}
	if Tracer(t.Context()) != nil {
		t.Fatal("the tracer is still installed after Shutdown")
	}
}

func TestAContextTracerWinsOverTheInstalledOne(t *testing.T) {
	exporter := &scriptedExporter{}
	p := tracing(t, exporter, nil, "caches")
	other := sdktrace.NewTracerProvider().Tracer("other")

	got := Tracer(telemetry.WithTracer(t.Context(), other))

	if got != other || Tracer(t.Context()) != p.tracer {
		t.Fatal("the context tracer did not win, or the installed tracer is not the fallback")
	}
}

func instanceID(t *testing.T) string {
	t.Helper()
	exporter := &scriptedExporter{}
	p := tracing(t, exporter, nil, "caches")
	if err := emit(t, p, "reconcile Cache"); err != nil {
		t.Fatal(err)
	}

	return resourceOf(t, exporter)["service.instance.id"]
}

func TestEachStartGetsItsOwnInstanceId(t *testing.T) {
	first, second := instanceID(t), instanceID(t)

	if first == "" || second == "" || first == second {
		t.Fatalf("first = %q, second = %q", first, second)
	}
}

func TestTheInstanceIdFromTheEnvironmentWins(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.instance.id=fixed")

	if got := instanceID(t); got != "fixed" {
		t.Fatalf("service.instance.id = %q", got)
	}
}

func TestStartWithoutAnInstalledTracerReturnsTheContextAndANoOpEnd(t *testing.T) {
	ctx := t.Context()

	got, end := Start(ctx, "exec")
	end(errors.New("ignored"))

	if got != ctx {
		t.Fatal("Start changed a context that has no tracer")
	}
}

func TestStartPutsTheInstalledTracerOnTheContextItReturns(t *testing.T) {
	exporter := &scriptedExporter{}
	p := tracing(t, exporter, nil, "caches")

	ctx, end := Start(t.Context(), "exec")
	end(nil)

	if telemetry.Tracer(ctx) != p.tracer {
		t.Fatal("the returned context does not carry the installed tracer")
	}
}

func TestOnlyTheTracesEndpointTurnsTracingOn(t *testing.T) {
	t.Setenv(EndpointEnv, "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "http://collector:4318/v1/traces")

	if !Enabled() {
		t.Fatal("Enabled = false with only OTEL_EXPORTER_OTLP_TRACES_ENDPOINT set")
	}
}

type closingExporter struct{ closed bool }

func (e *closingExporter) ExportSpans(context.Context, []sdktrace.ReadOnlySpan) error { return nil }

func (e *closingExporter) Shutdown(context.Context) error {
	e.closed = true

	return nil
}

func TestTheExporterIsShutDownWhenTheServiceCannotBeDescribed(t *testing.T) {
	t.Setenv(EndpointEnv, "http://collector:4317")
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "broken")
	exporter := &closingExporter{}

	p, err := start(t.Context(), exporter, protocolGRPC, Config{Name: "caches"})

	if err == nil || p != nil || !exporter.closed {
		t.Fatalf("provider = %v, err = %v, exporter closed = %v", p, err, exporter.closed)
	}
}

func TestConcurrentInstallsShareOneProvider(t *testing.T) {
	t.Setenv(EndpointEnv, "http://collector:4317")
	got := make([]*Tracing, 8)
	var wg sync.WaitGroup
	for i := range got {
		wg.Go(func() {
			p, err := Install(t.Context(), Config{Name: "caches"})
			if err != nil {
				t.Error(err)
			}
			got[i] = p
		})
	}
	wg.Wait()
	t.Cleanup(func() { _ = got[0].Shutdown(context.Background()) })

	for _, p := range got {
		if p == nil || p != got[0] {
			t.Fatalf("installs returned %v, want one shared provider", got)
		}
	}
}
