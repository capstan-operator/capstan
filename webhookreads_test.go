package operator

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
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
