package operator

import (
	"context"
	"io"
	"log/slog"
	"os"
	"reflect"
	"sync"

	"go.opentelemetry.io/otel/trace"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type logFieldsKey struct{}

type logFields struct{ kind, namespace, name string }

func withLogFields(ctx context.Context, subject client.Object) context.Context {
	return context.WithValue(ctx, logFieldsKey{}, logFields{
		kind:      reflect.Indirect(reflect.ValueOf(subject)).Type().Name(),
		namespace: subject.GetNamespace(),
		name:      subject.GetName(),
	})
}

type contextHandler struct{ inner slog.Handler }

func newContextHandler(inner slog.Handler) slog.Handler { return contextHandler{inner} }

func (h contextHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return contextHandler{h.inner.WithAttrs(attrs)}
}

func (h contextHandler) WithGroup(name string) slog.Handler {
	return contextHandler{h.inner.WithGroup(name)}
}

func (h contextHandler) Handle(ctx context.Context, rec slog.Record) error {
	fields, hasFields := ctx.Value(logFieldsKey{}).(logFields)
	red := redactorOf(ctx)
	span := trace.SpanContextFromContext(ctx)
	if !hasFields && red == nil && !span.HasTraceID() {
		return h.inner.Handle(ctx, rec)
	}

	out := slog.NewRecord(rec.Time, rec.Level, red.apply(rec.Message), rec.PC)
	if hasFields {
		out.AddAttrs(slog.String("kind", fields.kind), slog.String("namespace", fields.namespace), slog.String("name", fields.name))
	}
	if span.HasTraceID() {
		out.AddAttrs(slog.String("trace_id", span.TraceID().String()))
	}
	rec.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(redactAttr(red, a))

		return true
	})

	return h.inner.Handle(ctx, out)
}

func redactAttr(red *redactor, a slog.Attr) slog.Attr {
	if red == nil {
		return a
	}
	a.Value = a.Value.Resolve()
	switch a.Value.Kind() {
	case slog.KindString:
		a.Value = slog.StringValue(red.apply(a.Value.String()))
	case slog.KindGroup:
		group := a.Value.Group()
		redactedGroup := make([]slog.Attr, len(group))
		for i, g := range group {
			redactedGroup[i] = redactAttr(red, g)
		}
		a.Value = slog.GroupValue(redactedGroup...)
	case slog.KindAny:
		switch v := a.Value.Any().(type) {
		case error:
			a.Value = slog.StringValue(red.apply(plain(v)))
		case interface{ String() string }:
			a.Value = slog.StringValue(red.apply(v.String()))
		}
	}

	return a
}

var (
	logLevel   slog.LevelVar
	logInstall sync.Once
)

func installLogging(level slog.Level) {
	logLevel.Set(level)
	logInstall.Do(func() { slog.SetDefault(newLogger(os.Stderr, &logLevel)) })
}

func newLogger(w io.Writer, level slog.Leveler) *slog.Logger {
	return slog.New(newContextHandler(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})))
}
