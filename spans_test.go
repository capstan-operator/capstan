package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	oteltrace "go.opentelemetry.io/otel/trace"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/otel"
	"github.com/capstan-operator/capstan/internal/telemetry"
	"github.com/capstan-operator/capstan/tracing"
)

func tracedContext(t *testing.T) (context.Context, *tracetest.InMemoryExporter) {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))

	return telemetry.WithTracer(t.Context(), provider.Tracer("test")), exporter
}

func spanNamed(t *testing.T, exporter *tracetest.InMemoryExporter, name string) tracetest.SpanStub {
	t.Helper()
	for _, span := range exporter.GetSpans() {
		if span.Name == name {
			return span
		}
	}
	t.Fatalf("no span named %q in %v", name, exporter.GetSpans().Snapshots())

	return tracetest.SpanStub{}
}

type quota struct{}

func (quota) Name() string        { return "quota" }
func (quota) Description() string { return "Show the quota" }
func (quota) Run(ctx context.Context, c *console.Console) error {
	_, span := tracing.Start(ctx, "ResolveQuota")
	span.End()
	c.Line("10")

	return nil
}

func TestAConsoleCommandIsOneSpanAndTheSpansOfItsOwnCodeNestUnderIt(t *testing.T) {
	ctx, exporter := tracedContext(t)
	var out, errs bytes.Buffer

	code := Execute(ctx, Options{Name: "caches", Commands: []Command{quota{}}}, []string{"quota"}, strings.NewReader(""), &out, &errs)

	command := spanNamed(t, exporter, "command quota")
	inner := spanNamed(t, exporter, "ResolveQuota")
	if code != 0 || inner.Parent.SpanID() != command.SpanContext.SpanID() || command.Parent.IsValid() {
		t.Fatalf("code = %d, stderr = %q, command = %+v, inner = %+v", code, errs.String(), command, inner)
	}
}

func TestABuiltInCommandIsTracedLikeAnyOther(t *testing.T) {
	ctx, exporter := tracedContext(t)

	code := Execute(ctx, Options{Name: "caches"}, []string{"about"}, strings.NewReader(""), io.Discard, io.Discard)

	if span := spanNamed(t, exporter, "command about"); code != 0 || span.Status.Code == codes.Error {
		t.Fatalf("code = %d, status = %v", code, span.Status)
	}
}

func TestACommandThatFailsMarksItsSpanAsFailed(t *testing.T) {
	ctx, exporter := tracedContext(t)

	code := Execute(ctx, Options{Name: "caches"}, []string{"explain"}, strings.NewReader(""), io.Discard, io.Discard)

	if span := spanNamed(t, exporter, "command explain"); code == 0 || span.Status.Code != codes.Error {
		t.Fatalf("code = %d, status = %v", code, span.Status)
	}
}

type runForever struct{}

func (runForever) Name() string                                { return "run" }
func (runForever) Description() string                         { return "Run the operator" }
func (runForever) Run(context.Context, *console.Console) error { return nil }

func TestTheRunCommandIsTheOperatorItselfAndStartsNoSpan(t *testing.T) {
	ctx, exporter := tracedContext(t)

	runCtx, end := startCommandSpan(ctx, []Command{runForever{}}, []string{"run", "--local"})
	end(nil)

	if oteltrace.SpanFromContext(runCtx).SpanContext().IsValid() || len(exporter.GetSpans()) != 0 {
		t.Fatalf("run started a span: %v", exporter.GetSpans())
	}
}

func TestAReconcileStartsItsOwnTraceEvenUnderAnotherSpan(t *testing.T) {
	ctx, exporter := tracedContext(t)
	parentCtx, parent := telemetry.Tracer(ctx).Start(ctx, "outer")

	_, span := startReconcileSpan(parentCtx, schema.GroupVersionKind{Kind: "Cache"}, reconcile.Request{Namespace: "ns", Name: "sessions"})
	span.End()
	parent.End()

	got := spanNamed(t, exporter, "reconcile Cache")
	if got.Parent.IsValid() || got.SpanContext.TraceID() == parent.SpanContext().TraceID() {
		t.Fatalf("reconcile joined the outer trace: parent=%v trace=%v", got.Parent, got.SpanContext.TraceID())
	}
}

func TestAnUnknownCommandStartsNoSpan(t *testing.T) {
	ctx, exporter := tracedContext(t)

	Execute(ctx, Options{Name: "caches"}, []string{"nope"}, strings.NewReader(""), io.Discard, io.Discard)

	if spans := exporter.GetSpans(); len(spans) != 0 {
		t.Fatalf("spans = %v", spans)
	}
}

func TestAWebhookCallIsOneSpanThatContinuesTheTraceOfItsCaller(t *testing.T) {
	ctx, exporter := tracedContext(t)
	var inside oteltrace.SpanContext
	handler := tracedWebhook("/validate-cache", http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		inside = oteltrace.SpanContextFromContext(r.Context())
	}))
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/validate-cache", nil)
	req.Header.Set("traceparent", "00-0102030405060708090a0b0c0d0e0f10-0102030405060708-01")

	handler.ServeHTTP(httptest.NewRecorder(), req)

	span := spanNamed(t, exporter, "webhook /validate-cache")
	if span.SpanContext.TraceID().String() != "0102030405060708090a0b0c0d0e0f10" || span.Parent.SpanID().String() != "0102030405060708" || inside.SpanID() != span.SpanContext.SpanID() {
		t.Fatalf("span = %+v, inside = %v", span, inside)
	}
}

func TestAWebhookThatAnswersWithAServerErrorFailsItsSpan(t *testing.T) {
	ctx, exporter := tracedContext(t)
	handler := tracedWebhook("/convert", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "broken", http.StatusInternalServerError)
	}))

	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, http.MethodPost, "/convert", nil))

	if span := spanNamed(t, exporter, "webhook /convert"); span.Status.Code != codes.Error {
		t.Fatalf("status = %v", span.Status)
	}
}

func aboutRow(t *testing.T, key string) string {
	t.Helper()
	var out bytes.Buffer
	if err := (about{Options{Name: "caches"}}).execute(t.Context(), console.New(strings.NewReader(""), &out, &out)); err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(out.String(), "\n") {
		cells := strings.FieldsFunc(line, func(r rune) bool { return r == '│' || r == '┆' })
		if len(cells) == 2 && strings.TrimSpace(cells[0]) == key {
			return strings.TrimSpace(cells[1])
		}
	}
	t.Fatalf("no %q row in\n%s", key, out.String())

	return ""
}

func TestAboutShowsTracingOffWhenNoEndpointIsSet(t *testing.T) {
	t.Setenv(otel.EndpointEnv, "")

	if got := aboutRow(t, "Tracing"); got != "off" {
		t.Fatalf("Tracing = %q", got)
	}
}

func TestAboutShowsTracingOnWithTheEndpointAndTheProtocol(t *testing.T) {
	t.Setenv(otel.EndpointEnv, "http://otel-collector:4317")

	if got := aboutRow(t, "Tracing"); got != "on, http://otel-collector:4317 (grpc)" {
		t.Fatalf("Tracing = %q", got)
	}
}

func TestSpansOfACommandAreFlushedToTheCollectorWhenTheCommandEnds(t *testing.T) {
	paths := make(chan string, 8)
	collector := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		paths <- r.URL.Path
	}))
	t.Cleanup(collector.Close)
	t.Setenv(otel.EndpointEnv, collector.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")

	code := Execute(t.Context(), Options{Name: "caches"}, []string{"about"}, strings.NewReader(""), io.Discard, io.Discard)

	if got := <-paths; code != 0 || got != "/v1/traces" {
		t.Fatalf("code = %d, collector path = %q", code, got)
	}
	if otel.Tracer(t.Context()) != nil {
		t.Fatal("the tracer is still installed after the command ended")
	}
}

func admissionSpan(t *testing.T, phase webhookPhase, run func(*Request, client.Object, client.Object) error) tracetest.SpanStub {
	t.Helper()
	ctx, exporter := tracedContext(t)
	w := &Webhook{phase: phase, subject: reflect.TypeFor[*corev1.ConfigMap](), run: run}
	handler := &admissionHandler{
		group:  &webhookGroup{phase: phase, handlers: []*Webhook{w}},
		reader: &reconciler{binding: &Binding{}},
		budget: time.Second,
	}
	raw, err := json.Marshal(&corev1.ConfigMap{Name: "theme", Namespace: "caches"})
	if err != nil {
		t.Fatal(err)
	}
	req := admission.Request{}
	req.Object.Raw = raw
	ctx, end := otel.Start(ctx, "webhook /admit")
	handler.Handle(ctx, req)
	end(nil)

	return spanNamed(t, exporter, "webhook /admit")
}

func spanAttr(span tracetest.SpanStub, key string) (attribute.Value, bool) {
	for _, kv := range span.Attributes {
		if string(kv.Key) == key {
			return kv.Value, true
		}
	}

	return attribute.Value{}, false
}

func TestAWebhookSpanSaysAnAcceptedObjectWasAllowed(t *testing.T) {
	span := admissionSpan(t, validatingPhase, func(*Request, client.Object, client.Object) error { return nil })

	allowed, _ := spanAttr(span, "webhook.allowed")
	_, hasReason := spanAttr(span, "webhook.reason")
	if !allowed.AsBool() || hasReason || span.Status.Code == codes.Error {
		t.Fatalf("attributes = %v, status = %v", span.Attributes, span.Status)
	}
}

func TestAWebhookSpanSaysARefusedObjectWasDeniedWithTheReasonAndIsNotAFailure(t *testing.T) {
	span := admissionSpan(t, validatingPhase, func(*Request, client.Object, client.Object) error {
		return Invalid("data.theme", "dark is not allowed")
	})

	allowed, _ := spanAttr(span, "webhook.allowed")
	reason, _ := spanAttr(span, "webhook.reason")
	if allowed.AsBool() || !strings.Contains(reason.AsString(), "dark is not allowed") || span.Status.Code == codes.Error {
		t.Fatalf("attributes = %v, status = %v", span.Attributes, span.Status)
	}
}

func TestAMutatingWebhookSpanSaysWhetherItReturnedAPatch(t *testing.T) {
	changed := admissionSpan(t, mutatingPhase, func(_ *Request, obj, _ client.Object) error {
		obj.SetLabels(map[string]string{"tier": "standard"})

		return nil
	})
	unchanged := admissionSpan(t, mutatingPhase, func(*Request, client.Object, client.Object) error { return nil })

	patched, _ := spanAttr(changed, "webhook.patched")
	notPatched, ok := spanAttr(unchanged, "webhook.patched")
	if !patched.AsBool() || !ok || notPatched.AsBool() {
		t.Fatalf("changed = %v, unchanged = %v", changed.Attributes, unchanged.Attributes)
	}
}

func TestAPanickingWebhookStillEndsItsSpanAsFailed(t *testing.T) {
	ctx, exporter := tracedContext(t)
	handler := tracedWebhook("/convert", http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }))

	func() {
		defer func() { _ = recover() }()
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, http.MethodPost, "/convert", nil))
	}()

	if span := spanNamed(t, exporter, "webhook /convert"); span.Status.Code != codes.Error {
		t.Fatalf("status = %v", span.Status)
	}
}

func TestAReconcileThatPanicsStillEndsItsSpanAsFailed(t *testing.T) {
	ctx, exporter := tracedContext(t)
	r := &reconciler{gvk: schema.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "Cache"}}

	func() {
		defer func() { _ = recover() }()
		_, _ = r.Reconcile(ctx, reconcile.Request{Name: "a"})
	}()

	spans := exporter.GetSpans()
	if len(spans) != 1 || spans[0].Status.Code != codes.Error {
		t.Fatalf("spans = %v", spans)
	}
}

type failingExecutor struct{ err error }

func (f failingExecutor) Exec(context.Context, string, string, string, []string) (string, error) {
	return "", f.err
}

func TestAnExecSpanDoesNotExportAValueTheRequestRedacts(t *testing.T) {
	ctx, exporter := tracedContext(t)
	ctx = WithExec(ctx, failingExecutor{errors.New("exec failed: s3cret-token")})
	request := NewRequestWithContext(ctx, &corev1.ConfigMap{Name: "web", Namespace: "caches"})
	Redact(request.Context(), "s3cret-token")

	if _, err := request.Exec("web-0", "app", "env"); err == nil {
		t.Fatal("Exec did not fail")
	}

	description := spanNamed(t, exporter, "exec").Status.Description
	if strings.Contains(description, "s3cret-token") || !strings.Contains(description, "[redacted]") {
		t.Fatalf("description = %q", description)
	}
}

func TestAnApplySpanOfTheReconcileDoesNotExportAValueTheRequestRedacts(t *testing.T) {
	ctx, exporter := tracedContext(t)
	subject := &corev1.Secret{Name: "creds", Namespace: "default", UID: "uid-creds", Data: map[string][]byte{"token": []byte("s3cret-token")}}
	c := fake.NewClientBuilder().WithScheme(Options{}.Scheme()).WithObjects(subject).WithRESTMapper(namespacedCoreMapper()).WithInterceptorFuncs(interceptor.Funcs{
		Patch: func(context.Context, client.WithWatch, client.Object, client.Patch, ...client.PatchOption) error {
			return errors.New("the server rejected s3cret-token")
		},
	}).Build()
	binding := (&Router{bindings: &[]*Binding{}}).Reconcile(func(_ *Request, _ *corev1.Secret) *Result {
		return Apply(&corev1.ConfigMap{Name: "out", Namespace: "default"})
	})
	rec := &reconciler{binding: binding, client: c, cache: c, api: c, tracker: newReadTracker(), fieldManager: "test"}

	_, _ = rec.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(subject)})

	description := spanNamed(t, exporter, "apply ConfigMap").Status.Description
	if strings.Contains(description, "s3cret-token") || !strings.Contains(description, "[redacted]") {
		t.Fatalf("description = %q", description)
	}
}

func TestAFinalizerDeleteSpanDoesNotExportAValueTheRequestRedacts(t *testing.T) {
	ctx, exporter := tracedContext(t)
	now := metav1.Now()
	subject := &corev1.Secret{Name: "creds", Namespace: "default", Finalizers: []string{testFinalizer}, DeletionTimestamp: &now, Data: map[string][]byte{"token": []byte("s3cret-token")}}
	child := &corev1.ConfigMap{Name: "out", Namespace: "default"}
	c := fake.NewClientBuilder().WithScheme(Options{}.Scheme()).WithObjects(subject, child).WithRESTMapper(namespacedCoreMapper()).WithInterceptorFuncs(interceptor.Funcs{
		Delete: func(context.Context, client.WithWatch, client.Object, ...client.DeleteOption) error {
			return errors.New("the server rejected s3cret-token")
		},
	}).Build()
	binding := (&Router{bindings: &[]*Binding{}}).Reconcile(func(*Request, *corev1.Secret) *Result { return nil }).
		Finalize(func(*Request, *corev1.Secret) *Result { return Delete(child) })
	rec := &reconciler{binding: binding, client: c, cache: c, api: c, tracker: newReadTracker(), fieldManager: "test", finalizer: testFinalizer}

	_, _ = rec.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(subject)})

	description := spanNamed(t, exporter, "delete ConfigMap").Status.Description
	if strings.Contains(description, "s3cret-token") || !strings.Contains(description, "[redacted]") {
		t.Fatalf("description = %q", description)
	}
}

type memberClusterOf struct {
	cluster.Cluster
	c client.Client
}

func (m memberClusterOf) GetClient() client.Client    { return m.c }
func (m memberClusterOf) GetAPIReader() client.Reader { return m.c }

func TestAMemberReleaseSpanDoesNotExportAValueTheSubjectRedacts(t *testing.T) {
	ctx, exporter := tracedContext(t)
	keys := memberKeysOf("caches")
	now := metav1.Now()
	subject := &corev1.Secret{
		Name: "creds", Namespace: "default", UID: "uid-creds", DeletionTimestamp: &now,
		Finalizers:  []string{"caches/members"},
		Annotations: map[string]string{keys.members: "eu-1"},
		Data:        map[string][]byte{"token": []byte("s3cret-token")},
	}
	stray := &corev1.ConfigMap{Name: "out", Namespace: "default", Labels: map[string]string{keys.uid: "uid-creds", keys.member: "eu-1"}}
	local := fake.NewClientBuilder().WithScheme(Options{}.Scheme()).WithObjects(subject).WithRESTMapper(namespacedCoreMapper()).Build()
	remote := fake.NewClientBuilder().WithScheme(Options{}.Scheme()).WithObjects(stray).WithRESTMapper(namespacedCoreMapper()).WithInterceptorFuncs(interceptor.Funcs{
		Delete: func(context.Context, client.WithWatch, client.Object, ...client.DeleteOption) error {
			return errors.New("the member rejected s3cret-token")
		},
	}).Build()
	registry := &memberRegistry{keys: keys, synced: make(chan struct{}), timeout: time.Second, members: map[string]*member{
		"eu-1": {name: "eu-1", discovery: &switchableDiscovery{}, cluster: memberClusterOf{c: remote}},
	}}
	close(registry.synced)
	binding := (&Router{bindings: &[]*Binding{}}).Reconcile(func(*Request, *corev1.Secret) *Result { return nil }).Members().OwnsInMembers[corev1.ConfigMap]()
	rec := &reconciler{binding: binding, client: local, cache: local, api: local, tracker: newReadTracker(), fieldManager: "test", members: registry, memberFinalizer: "caches/members"}

	_, _ = rec.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(subject)})

	description := spanNamed(t, exporter, "prune ConfigMap").Status.Description
	if strings.Contains(description, "s3cret-token") || !strings.Contains(description, "[redacted]") {
		t.Fatalf("description = %q", description)
	}
}
