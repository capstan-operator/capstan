// Package tracing adds your own spans to the traces of an operator.
//
// The operator exports traces when OTEL_EXPORTER_OTLP_ENDPOINT is set. It
// traces each reconcile, console command, scheduled task, webhook call and
// outgoing HTTP request. Call [Start] with the context of a request to
// add a span for a step of your own:
//
//	ctx, span := tracing.Start(request, "ResolveQuota", "tenant", tenant.Name)
//	defer span.End()
package tracing

import (
	"context"
	"fmt"
	"log/slog"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/capstan-operator/capstan/internal/telemetry"
)

// Span is an active OpenTelemetry span returned by [Start].
type Span = trace.Span

// Start creates a span named name with optional attributes and returns a
// context that carries it. The span is a child of the span in ctx, such as the
// reconcile or command span, and starts a new trace when ctx has none.
// Spans that the operator starts with the returned context are its children.
//
// Attributes may be alternating key-value pairs (like [slog]), [slog.Attr]
// values, or [attribute.KeyValue] values. Call span.End when the step ends.
// When the operator exports no traces, Start returns ctx and a no-op span.
func Start(ctx context.Context, name string, args ...any) (context.Context, Span) {
	tracer := telemetry.Tracer(ctx)
	if tracer == nil {
		return ctx, noop.Span{}
	}
	if len(args) == 0 {
		return tracer.Start(ctx, name)
	}

	return tracer.Start(ctx, name, trace.WithAttributes(parseAttrs(args)...))
}

func parseAttrs(args []any) []attribute.KeyValue {
	attrs := make([]attribute.KeyValue, 0, len(args))
	for i := 0; i < len(args); i++ {
		switch a := args[i].(type) {
		case attribute.KeyValue:
			attrs = append(attrs, a)
		case slog.Attr:
			attrs = append(attrs, toAttribute(a.Key, a.Value))
		case string:
			if i+1 == len(args) {
				attrs = append(attrs, attribute.String("!BADKEY", a))
				break
			}
			i++
			attrs = append(attrs, toAttribute(a, slog.AnyValue(args[i])))
		default:
			attrs = append(attrs, attribute.String("!BADKEY", fmt.Sprint(a)))
		}
	}

	return attrs
}

func toAttribute(key string, value slog.Value) attribute.KeyValue {
	switch value.Kind() {
	case slog.KindString:
		return attribute.String(key, value.String())
	case slog.KindBool:
		return attribute.Bool(key, value.Bool())
	case slog.KindInt64:
		return attribute.Int64(key, value.Int64())
	case slog.KindUint64:
		return attribute.Int64(key, int64(value.Uint64()))
	case slog.KindFloat64:
		return attribute.Float64(key, value.Float64())
	}
	switch v := value.Any().(type) {
	case []string:
		return attribute.StringSlice(key, v)
	case []int:
		return attribute.IntSlice(key, v)
	case []int64:
		return attribute.Int64Slice(key, v)
	case []float64:
		return attribute.Float64Slice(key, v)
	case []bool:
		return attribute.BoolSlice(key, v)
	}

	return attribute.String(key, value.String())
}
