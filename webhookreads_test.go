package operator

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

type blockingLogs struct{}

func (blockingLogs) Logs(ctx context.Context, _, _ string, _ LogOptions) (string, error) {
	<-ctx.Done()

	return "", ctx.Err()
}

func webhookReading(t *testing.T, reads func(*Request) error, budget time.Duration, logs LogReader) admission.Response {
	t.Helper()
	w := &Webhook{
		phase:   validatingPhase,
		subject: reflect.TypeFor[*corev1.ConfigMap](),
		run:     func(r *Request, _, _ client.Object) error { return reads(r) },
	}
	declared := &Binding{logs: true}
	handler := &admissionHandler{group: &webhookGroup{phase: validatingPhase, handlers: []*Webhook{w}}, reader: &reconciler{binding: declared}, declared: declared, budget: budget}
	raw, err := json.Marshal(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "theme", Namespace: "caches"}})
	if err != nil {
		t.Fatal(err)
	}
	req := admission.Request{}
	req.Object.Raw = raw

	return handler.Handle(WithLogs(t.Context(), logs), req)
}

func TestLogsInAWebhookAreCappedAt1MiBEvenWhenTheHandlerAsksForMore(t *testing.T) {
	logs := &recordedLogs{}

	webhookReading(t, func(r *Request) error {
		_, err := r.Logs("sessions-0", LogLimitBytes(64<<20))

		return err
	}, time.Second, logs)

	if logs.opts.LimitBytes != 1<<20 {
		t.Fatalf("limit = %d", logs.opts.LimitBytes)
	}
}

func TestLogsInAWebhookStopWhenTheAdmissionBudgetEnds(t *testing.T) {
	start := time.Now()

	resp := webhookReading(t, func(r *Request) error {
		_, err := r.Logs("sessions-0")

		return err
	}, 50*time.Millisecond, blockingLogs{})

	if resp.Allowed || !strings.Contains(resp.Result.Message, "deadline exceeded") {
		t.Fatalf("response = %+v", resp.Result)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("took %s", elapsed)
	}
}

func configMapClient(objs ...client.Object) client.Client {
	mapper := meta.NewDefaultRESTMapper(nil)
	mapper.Add(corev1.SchemeGroupVersion.WithKind("ConfigMap"), meta.RESTScopeNamespace)

	return ctrlfake.NewClientBuilder().WithScheme(Scheme()).WithRESTMapper(mapper).WithObjects(objs...).Build()
}

func admissionReaderOver(cache, api client.Client, webhook bool) *reconciler {
	declared := &Binding{reads: []readKind{{ownedKind: ownedKind{typ: reflect.TypeFor[corev1.ConfigMap](), new: func() client.Object { return &corev1.ConfigMap{} }}}}}

	return &reconciler{binding: declared, client: cache, api: api, webhook: webhook}
}

func TestAWebhookReadFindsAnObjectThatTheCacheHasNotSeenYet(t *testing.T) {
	allowed := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "allowed", Namespace: "caches"}}
	r := admissionReaderOver(configMapClient(), configMapClient(allowed), true)

	got, err := r.getter(nil)(t.Context(), &corev1.ConfigMap{}, "allowed", "caches")

	if err != nil || got == nil || got.GetName() != "allowed" {
		t.Fatalf("got=%v err=%v", got, err)
	}
}

func TestAWebhookReadOfAnObjectThatDoesNotExistAnywhereIsMissing(t *testing.T) {
	r := admissionReaderOver(configMapClient(), configMapClient(), true)

	got, err := r.getter(nil)(t.Context(), &corev1.ConfigMap{}, "allowed", "caches")

	if err != nil || got != nil {
		t.Fatalf("got=%v err=%v", got, err)
	}
}

func TestAControllerReadStaysOnTheCacheAndDoesNotAskTheAPIServer(t *testing.T) {
	allowed := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "allowed", Namespace: "caches"}}
	r := admissionReaderOver(configMapClient(), configMapClient(allowed), false)

	got, err := r.getter(nil)(t.Context(), &corev1.ConfigMap{}, "allowed", "caches")

	if err != nil || got != nil {
		t.Fatalf("got=%v err=%v", got, err)
	}
}
