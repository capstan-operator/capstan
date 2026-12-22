package operator

import (
	"context"
	"errors"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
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

func TestAFinalizerThatFailsWithMemberUnreachableIsRequeued(t *testing.T) {
	rec, req := finalizingReconciler(t, func(*Request, *corev1.ConfigMap) *Result {
		return NotReady(memberUnreachable, "member gone")
	}, deletingSubject())

	res, err := rec.run(t.Context(), req, nil)

	if err != nil || res.RequeueAfter <= 0 {
		t.Fatalf("result = %+v, err = %v, want a backoff requeue", res, err)
	}
}

func TestAddingTheFinalizerKeepsOneAnotherControllerAddedAfterTheReadAndRequeues(t *testing.T) {
	rec, req := finalizingReconciler(t, func(*Request, *corev1.ConfigMap) *Result { return nil },
		&corev1.ConfigMap{Name: "x", Namespace: "default"})
	inner := rec.client
	rec.client = interceptor.NewClient(inner.(client.WithWatch), interceptor.Funcs{
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			other := &corev1.ConfigMap{}
			if err := c.Get(ctx, req.NamespacedName, other); err != nil {
				return err
			}
			other.Finalizers = append(other.Finalizers, "other/finalizer")
			if err := c.Update(ctx, other); err != nil {
				return err
			}

			return c.Patch(ctx, obj, patch, opts...)
		},
	})

	res, err := rec.run(t.Context(), req, nil)

	stored := &corev1.ConfigMap{}
	if getErr := inner.Get(t.Context(), req.NamespacedName, stored); getErr != nil {
		t.Fatal(getErr)
	}
	if err != nil || res.RequeueAfter <= 0 || !slices.Equal(stored.Finalizers, []string{"other/finalizer"}) {
		t.Fatalf("result = %+v, err = %v, finalizers = %v", res, err, stored.Finalizers)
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

func TestRecordingMembersKeepsAFinalizerAnotherControllerAddedAfterTheReadAndFailsWithAConflict(t *testing.T) {
	stored := &corev1.ConfigMap{Name: "x", Namespace: "default"}
	rec, req := finalizingReconciler(t, func(*Request, *corev1.ConfigMap) *Result { return nil }, stored)
	inner := rec.client
	rec.members = &memberRegistry{keys: memberKeysOf("caches")}
	rec.memberFinalizer = "caches/members"
	rec.client = interceptor.NewClient(inner.(client.WithWatch), interceptor.Funcs{
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			other := &corev1.ConfigMap{}
			if err := c.Get(ctx, req.NamespacedName, other); err != nil {
				return err
			}
			other.Finalizers = append(other.Finalizers, "other/finalizer")
			if err := c.Update(ctx, other); err != nil {
				return err
			}

			return c.Patch(ctx, obj, patch, opts...)
		},
	})
	subject := &corev1.ConfigMap{}
	if err := inner.Get(t.Context(), req.NamespacedName, subject); err != nil {
		t.Fatal(err)
	}

	err := rec.setMemberState(t.Context(), subject, subject.DeepCopy(), []string{"eu-1"}, 0)

	got := &corev1.ConfigMap{}
	if getErr := inner.Get(t.Context(), req.NamespacedName, got); getErr != nil {
		t.Fatal(getErr)
	}
	if !apierrors.IsConflict(err) || !slices.Equal(got.Finalizers, []string{"other/finalizer"}) {
		t.Fatalf("err = %v, finalizers = %v", err, got.Finalizers)
	}
}

func TestRecordingMembersHandsTheNewResourceVersionToLaterWrites(t *testing.T) {
	rec, req := finalizingReconciler(t, func(*Request, *corev1.ConfigMap) *Result { return nil },
		&corev1.ConfigMap{Name: "x", Namespace: "default"})
	rec.members = &memberRegistry{keys: memberKeysOf("caches")}
	rec.memberFinalizer = "caches/members"
	subject := &corev1.ConfigMap{}
	if err := rec.client.Get(t.Context(), req.NamespacedName, subject); err != nil {
		t.Fatal(err)
	}
	before := subject.DeepCopy()
	read := subject.ResourceVersion

	if err := rec.setMemberState(t.Context(), subject, before, []string{"eu-1"}, 0); err != nil {
		t.Fatal(err)
	}

	got := &corev1.ConfigMap{}
	if err := rec.client.Get(t.Context(), req.NamespacedName, got); err != nil {
		t.Fatal(err)
	}
	if subject.ResourceVersion == read || subject.ResourceVersion != got.ResourceVersion || before.ResourceVersion != got.ResourceVersion {
		t.Fatalf("read %s, subject %s, before %s, stored %s", read, subject.ResourceVersion, before.ResourceVersion, got.ResourceVersion)
	}
}

func TestReleasingTheFinalizerKeepsOneAnotherControllerRemovedAfterTheReadAndRequeuesQuietly(t *testing.T) {
	subject := deletingSubject()
	subject.Finalizers = append(subject.Finalizers, "other/finalizer")
	rec, req := finalizingReconciler(t, func(*Request, *corev1.ConfigMap) *Result { return Release() }, subject)
	inner := rec.client
	rec.client = interceptor.NewClient(inner.(client.WithWatch), interceptor.Funcs{
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			other := &corev1.ConfigMap{}
			if err := c.Get(ctx, req.NamespacedName, other); err != nil {
				return err
			}
			other.Finalizers = []string{testFinalizer}
			if err := c.Update(ctx, other); err != nil {
				return err
			}

			return c.Patch(ctx, obj, patch, opts...)
		},
	})

	res, err := rec.run(t.Context(), req, nil)

	stored := &corev1.ConfigMap{}
	if getErr := inner.Get(t.Context(), req.NamespacedName, stored); getErr != nil {
		t.Fatal(getErr)
	}
	if err != nil || res.RequeueAfter <= 0 || !slices.Equal(stored.Finalizers, []string{testFinalizer}) {
		t.Fatalf("result = %+v, err = %v, finalizers = %v", res, err, stored.Finalizers)
	}
}
