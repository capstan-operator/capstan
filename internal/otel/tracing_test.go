package otel_test

import (
	"log/slog"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/capstan-operator/capstan/internal/telemetry"
	"github.com/capstan-operator/capstan/tracing"
)

func recorder() (*tracetest.InMemoryExporter, *sdktrace.TracerProvider) {
	exporter := tracetest.NewInMemoryExporter()

	return exporter, sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
}

func TestStartWithoutATracerReturnsTheContextAndASpanThatRecordsNothing(t *testing.T) {
	ctx := t.Context()

	got, span := tracing.Start(ctx, "ResolveQuota", "tenant", "acme")
	span.End()

	if got != ctx || span.IsRecording() {
		t.Fatalf("context changed: %v, recording: %v", got != ctx, span.IsRecording())
	}
}

func TestASpanStartedWithTheContextOfAnotherIsItsChildWithTheAttributesGiven(t *testing.T) {
	exporter, provider := recorder()
	ctx := telemetry.WithTracer(t.Context(), provider.Tracer("test"))
	ctx, parent := tracing.Start(ctx, "parent")

	_, child := tracing.Start(ctx, "child", "tenant", "acme", "limit", 10, slog.Bool("dry", true), attribute.String("zone", "eu"))
	child.End()
	parent.End()

	spans := exporter.GetSpans()
	if len(spans) != 2 || spans[0].Name != "child" || spans[0].Parent.SpanID() != spans[1].SpanContext.SpanID() {
		t.Fatalf("spans = %+v", spans)
	}
	want := map[string]string{"tenant": "acme", "limit": "10", "dry": "true", "zone": "eu"}
	for _, kv := range spans[0].Attributes {
		if want[string(kv.Key)] != kv.Value.String() {
			t.Fatalf("attribute %s = %s, want %s", kv.Key, kv.Value.String(), want[string(kv.Key)])
		}
		delete(want, string(kv.Key))
	}
	if len(want) != 0 {
		t.Fatalf("missing attributes %v", want)
	}
}
