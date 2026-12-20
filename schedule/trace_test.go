package schedule_test

import (
	"context"
	"errors"
	"testing"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/capstan-operator/capstan/internal/telemetry"
	"github.com/capstan-operator/capstan/schedule"
	"github.com/capstan-operator/capstan/tracing"
)

func TestARunOfAScheduledTaskIsOneSpanNamedAfterItAndItsOwnSpansNestUnderIt(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	ctx := telemetry.WithTracer(t.Context(), sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)).Tracer("test"))
	s := schedule.New()
	s.Call("prune-sessions", func(ctx context.Context) error {
		_, span := tracing.Start(ctx, "ScanSessions")
		span.End()

		return nil
	})
	s.Call("send-digest", func(context.Context) error { return errors.New("smtp down") })

	if _, err := s.RunDue(ctx, utc(2026, 1, 5, 8, 0)); err == nil {
		t.Fatal("the failing task reported no error")
	}

	byName := map[string]tracetest.SpanStub{}
	for _, span := range exporter.GetSpans() {
		byName[span.Name] = span
	}
	task, scan, failed := byName["schedule prune-sessions"], byName["ScanSessions"], byName["schedule send-digest"]
	if task.Name == "" || scan.Parent.SpanID() != task.SpanContext.SpanID() {
		t.Fatalf("spans = %v", byName)
	}
	if failed.Status.Code != codes.Error {
		t.Fatalf("the failed task has status %v", failed.Status)
	}
}

func TestAPanickingBeforeHookFailsTheSpanOfItsTask(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	ctx := telemetry.WithTracer(t.Context(), sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)).Tracer("test"))
	s := schedule.New()
	s.Call("send-digest", func(context.Context) error { return nil }).Before(func(context.Context) error { panic("boom") })

	if _, err := s.RunDue(ctx, utc(2026, 1, 5, 8, 0)); err == nil {
		t.Fatal("the panic was not reported")
	}

	spans := exporter.GetSpans()
	if len(spans) != 1 || spans[0].Status.Code != codes.Error {
		t.Fatalf("spans = %v", spans)
	}
}
