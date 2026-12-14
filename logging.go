package operator

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"sync"
	"time"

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

const certStartupWindow = 30 * time.Second

type contextHandler struct {
	inner      slog.Handler
	quietUntil time.Time
}

func newContextHandler(inner slog.Handler) slog.Handler {
	return contextHandler{inner: inner, quietUntil: time.Now().Add(certStartupWindow)}
}

func (h contextHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.inner = h.inner.WithAttrs(attrs)

	return h
}

func (h contextHandler) WithGroup(name string) slog.Handler {
	h.inner = h.inner.WithGroup(name)

	return h
}

func (h contextHandler) Handle(ctx context.Context, rec slog.Record) error {
	if quiet, changed := quietStartupRace(rec, h.quietUntil); changed {
		if !h.inner.Enabled(ctx, slog.LevelInfo) {
			return nil
		}
		rec = quiet
	}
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
		if span.HasSpanID() {
			out.AddAttrs(slog.String("span_id", span.SpanID().String()))
		}
	}
	rec.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(redactAttr(red, a))

		return true
	})

	return h.inner.Handle(ctx, out)
}

const (
	certRefreshFailed = "could not refresh CA and server certs"
	certNotWellFormed = "secret is not well-formed, cannot update webhook configurations"
	certConflict      = "the object has been modified"
	leaseRaceMessage  = "Error initially creating lease lock"
	leaseRaceDetail   = "already exists"
)

func quietStartupRace(rec slog.Record, until time.Time) (slog.Record, bool) {
	if rec.Level != slog.LevelError || !rec.Time.Before(until) {
		return rec, false
	}
	transient := rec.Message == certNotWellFormed
	if rec.Message == certRefreshFailed {
		rec.Attrs(func(a slog.Attr) bool {
			transient = transient || (a.Key == "err" && strings.Contains(fmt.Sprint(a.Value.Any()), certConflict))

			return !transient
		})
	}
	if rec.Message == leaseRaceMessage {
		rec.Attrs(func(a slog.Attr) bool {
			transient = transient || (a.Key == "err" && strings.Contains(fmt.Sprint(a.Value.Any()), leaseRaceDetail))

			return !transient
		})
	}
	if !transient {
		return rec, false
	}
	out := slog.NewRecord(rec.Time, slog.LevelInfo, rec.Message, rec.PC)
	rec.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(a)

		return true
	})

	return out, true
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
