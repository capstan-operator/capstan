package operator

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const testFinalizer = "caches/finalizer"

func finalizingReconciler(t *testing.T, finalize func(*Request, *corev1.ConfigMap) *Result, objs ...client.Object) (*reconciler, reconcile.Request) {
	t.Helper()
	mapper := meta.NewDefaultRESTMapper(nil)
	mapper.Add(corev1.SchemeGroupVersion.WithKind("ConfigMap"), meta.RESTScopeNamespace)
	c := fake.NewClientBuilder().WithScheme(Options{}.Scheme()).WithRESTMapper(mapper).WithObjects(objs...).Build()
	binding := newRouter(&Config{}).Reconcile(configMaps).Finalize(finalize)
	rec := &reconciler{binding: binding, client: c, tracker: newReadTracker(), finalizer: testFinalizer}

	return rec, reconcile.Request{Namespace: "default", Name: "x"}
}

func deletingSubject() *corev1.ConfigMap {
	now := metav1.Now()

	return &corev1.ConfigMap{Name: "x", Namespace: "default", Finalizers: []string{testFinalizer}, DeletionTimestamp: &now}
}

func TestAFinalizerThatReturnsNotReadyWithAnErrorIsRetriedWithBackoff(t *testing.T) {
	rec, req := finalizingReconciler(t, func(*Request, *corev1.ConfigMap) *Result {
		return NotReady("Cleanup", errors.New("still draining"))
	}, deletingSubject())

	res, err := rec.run(t.Context(), req, nil)

	if err != nil || res.RequeueAfter <= 0 {
		t.Fatalf("result = %+v, err = %v, want a backoff requeue", res, err)
	}
}

func TestAFinalizerThatReturnsApplyIsReportedAsMisuse(t *testing.T) {
	rec, req := finalizingReconciler(t, func(*Request, *corev1.ConfigMap) *Result {
		return Apply(&corev1.ConfigMap{Name: "extra", Namespace: "default"})
	}, deletingSubject())
	var got string
	ctx := WithMisuseReporter(t.Context(), func(m string) { got = m })

	if _, err := rec.run(ctx, req, nil); err != nil {
		t.Fatal(err)
	}

	if got == "" {
		t.Fatal("an Apply returned from a finalizer was ignored without a report")
	}
}

func TestAFinalizerWaitsForTheMembersToSyncBeforeItRuns(t *testing.T) {
	ran := false
	rec, req := finalizingReconciler(t, func(*Request, *corev1.ConfigMap) *Result {
		ran = true

		return Release()
	}, deletingSubject())
	rec.binding.members = true
	rec.members = &memberRegistry{synced: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := rec.run(ctx, req, nil)

	if err == nil || ran {
		t.Fatalf("err = %v, ran = %v, want the run to stop on the unsynced members", err, ran)
	}
}

func TestReleasingTheFinalizerClearsTheBackoffOfTheSubject(t *testing.T) {
	rec, req := finalizingReconciler(t, func(*Request, *corev1.ConfigMap) *Result { return Release() }, deletingSubject())
	rec.limiter().When(req)

	if _, err := rec.run(t.Context(), req, nil); err != nil {
		t.Fatal(err)
	}

	if n := rec.limiter().NumRequeues(req); n != 0 {
		t.Fatalf("requeues = %d, want 0 after the release", n)
	}
}

func TestASubjectThatIsGoneClearsItsBackoff(t *testing.T) {
	rec, req := finalizingReconciler(t, func(*Request, *corev1.ConfigMap) *Result { return Release() })
	rec.limiter().When(req)

	if _, err := rec.run(t.Context(), req, nil); err != nil {
		t.Fatal(err)
	}

	if n := rec.limiter().NumRequeues(req); n != 0 {
		t.Fatalf("requeues = %d, want 0 for a deleted subject", n)
	}
}

func TestADeletedSubjectWithoutFinalizerClearsItsBackoff(t *testing.T) {
	subject := deletingSubject()
	rec, req := finalizingReconciler(t, func(*Request, *corev1.ConfigMap) *Result { return Release() }, subject)
	rec.binding.finalize = nil
	rec.limiter().When(req)

	if _, err := rec.run(t.Context(), req, nil); err != nil {
		t.Fatal(err)
	}

	if n := rec.limiter().NumRequeues(req); n != 0 {
		t.Fatalf("requeues = %d, want 0", n)
	}
}

func TestACoreKindGetsAFinalizerNameFromTheGroupOrTheOperatorName(t *testing.T) {
	core := schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}
	custom := schema.GroupVersionKind{Group: "db.example.com", Version: "v1", Kind: "Postgres"}
	tests := map[string]struct {
		gvk         schema.GroupVersionKind
		group, name string
		want        string
	}{
		"the kind group wins":        {custom, "other.io", "op", "db.example.com"},
		"the options group for core": {core, "ops.example.com", "op", "ops.example.com"},
		"the operator name for core": {core, "", "op", "op"},
	}
	for label, tt := range tests {
		got, err := finalizerPrefix(tt.gvk, tt.group, tt.name, true)
		if err != nil || got != tt.want {
			t.Errorf("%s: prefix = %q, err = %v, want %q", label, got, err, tt.want)
		}
	}
}

func TestACoreKindWithoutAnyNameRefusesToRegisterAFinalizer(t *testing.T) {
	core := schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}

	if _, err := finalizerPrefix(core, "", "", true); err == nil {
		t.Fatal("want an error when no candidate prefix is set")
	}
	if _, err := finalizerPrefix(core, "", "", false); err != nil {
		t.Fatalf("err = %v, want none when no finalizer is needed", err)
	}
}
