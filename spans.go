package operator

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/capstan-operator/capstan/internal/otel"
	"github.com/capstan-operator/capstan/internal/telemetry"
)

const (
	resultOK      = "ok"
	resultRequeue = "requeue"
	resultError   = "error"
)

func objectAttrs(kind, namespace, name string) []attribute.KeyValue {
	return []attribute.KeyValue{attribute.String("kind", kind), attribute.String("namespace", namespace), attribute.String("name", name)}
}

func startObjectSpan(ctx context.Context, verb string, obj client.Object, extra ...attribute.KeyValue) (context.Context, func(error)) {
	kind := kindName(obj)

	spanCtx, end := otel.Start(ctx, verb+" "+kind, append(objectAttrs(kind, obj.GetNamespace(), obj.GetName()), extra...)...)

	return spanCtx, redactedEnd(ctx, end)
}

func redactedEnd(ctx context.Context, end func(error)) func(error) {
	red := redactorOf(ctx)

	return func(err error) { end(red.error(err)) }
}

func startKindSpan(ctx context.Context, verb string, kind string, namespace, name string) (context.Context, func(error)) {
	attrs := []attribute.KeyValue{attribute.String("kind", kind)}
	if namespace != "" {
		attrs = append(attrs, attribute.String("namespace", namespace))
	}
	if name != "" {
		attrs = append(attrs, attribute.String("name", name))
	}

	spanCtx, end := otel.Start(ctx, verb+" "+kind, attrs...)

	return spanCtx, redactedEnd(ctx, end)
}

func startReconcileSpan(ctx context.Context, gvk schema.GroupVersionKind, req reconcile.Request) (context.Context, trace.Span) {
	ctx = otel.Ensure(ctx)
	tracer := telemetry.Tracer(ctx)
	if tracer == nil {
		return ctx, nil
	}

	return tracer.Start(ctx, "reconcile "+gvk.Kind, trace.WithNewRoot(), trace.WithAttributes(objectAttrs(gvk.Kind, req.Namespace, req.Name)...))
}

func endReconcileSpan(span trace.Span, res reconcile.Result, err error) {
	if span == nil {
		return
	}
	outcome := resultOK
	switch {
	case err != nil:
		outcome = resultError
	case res.RequeueAfter > 0:
		outcome = resultRequeue
	}
	span.SetAttributes(attribute.String("result", outcome))
	if res.RequeueAfter > 0 {
		span.SetAttributes(attribute.String("requeue_after", res.RequeueAfter.String()))
	}
	telemetry.End(span, err)
}

func noteGeneration(ctx context.Context, obj client.Object) {
	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.SetAttributes(attribute.Int64("generation", obj.GetGeneration()))
	}
}

func noteAdmission(ctx context.Context, resp admission.Response, mutating bool) {
	span := trace.SpanFromContext(ctx)
	if !span.IsRecording() {
		return
	}
	span.SetAttributes(attribute.Bool("webhook.allowed", resp.Allowed))
	if !resp.Allowed && resp.Result != nil {
		span.SetAttributes(attribute.String("webhook.reason", resp.Result.Message))
	}
	if mutating {
		span.SetAttributes(attribute.Bool("webhook.patched", len(resp.Patches) > 0))
	}
}

func startCommandSpan(ctx context.Context, commands []Command, args []string) (context.Context, func(error)) {
	name := "list"
	if len(args) > 0 {
		name = args[0]
	}
	if _, known := find(commands, name); (!known && name != "list") || name == "run" {
		return ctx, func(error) {}
	}

	return otel.Start(ctx, "command "+name, attribute.String("command", name))
}

var (
	errWebhookPanicked   = errors.New("the webhook panicked")
	errReconcilePanicked = errors.New("the reconcile panicked")
)

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func tracedWebhook(path string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, end := otel.Start(telemetry.Continue(r.Context(), propagation.HeaderCarrier(r.Header)), "webhook "+path, attribute.String("path", path))
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		failed := errWebhookPanicked
		defer func() { end(failed) }()
		next.ServeHTTP(sw, r.WithContext(ctx))
		trace.SpanFromContext(ctx).SetAttributes(attribute.Int("http.response.status_code", sw.status))
		failed = nil
		if sw.status >= http.StatusInternalServerError {
			failed = fmt.Errorf("the webhook answered %d", sw.status)
		}
	})
}

func startMemberSpan(ctx context.Context, verb, kind, namespace, name, member string) (context.Context, func(error)) {
	ctx, end := startKindSpan(ctx, verb, kind, namespace, name)
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("member", member))

	return ctx, end
}

func startFinalizerSpan(ctx context.Context, obj client.Object, action string) (context.Context, func(error)) {
	return startObjectSpan(ctx, "finalizer", obj, attribute.String("action", action))
}
