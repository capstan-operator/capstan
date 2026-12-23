package operator

import (
	"context"
	"errors"
	"reflect"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"slices"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func TestApplyReturnsOwnershipConflictWithoutModifyingUnownedObject(t *testing.T) {
	subject := &corev1.ConfigMap{
		Name: "owner", Namespace: "default", UID: "uid-owner",
	}
	existing := &corev1.Secret{
		Name: "creds", Namespace: "default",
		StringData: map[string]string{"key": "original"},
		Data:       map[string][]byte{"key": []byte("original")},
	}
	c := fake.NewClientBuilder().WithScheme(Options{}.Scheme()).WithObjects(subject, existing).Build()
	rec := &reconciler{client: c, fieldManager: "test"}

	_, err := rec.apply(t.Context(), subject, []client.Object{
		&corev1.Secret{
			Name: "creds", Namespace: "default",
			Data: map[string][]byte{"key": []byte("hijacked")},
		},
	}, true, nil)
	if !errors.Is(err, ErrOwnershipConflict) {
		t.Fatalf("apply err = %v, want ErrOwnershipConflict", err)
	}

	got := &corev1.Secret{}
	if err := c.Get(t.Context(), client.ObjectKey{Namespace: "default", Name: "creds"}, got); err != nil {
		t.Fatal(err)
	}
	if string(got.Data["key"]) != "original" || len(got.OwnerReferences) != 0 {
		t.Fatalf("existing secret was modified: data=%v owners=%v", got.Data, got.OwnerReferences)
	}
}

func TestApplyRefusesAnUnownedObjectThatTheCacheHasNotSeenYet(t *testing.T) {
	subject := &corev1.ConfigMap{Name: "owner", Namespace: "default", UID: "uid-owner"}
	unowned := &corev1.Secret{Name: "creds", Namespace: "default", Data: map[string][]byte{"key": []byte("original")}}
	scheme := Options{}.Scheme()
	cache := fake.NewClientBuilder().WithScheme(scheme).WithObjects(subject).Build()
	api := fake.NewClientBuilder().WithScheme(scheme).WithObjects(subject, unowned).Build()
	rec := &reconciler{client: cache, api: api, fieldManager: "test"}

	_, err := rec.apply(t.Context(), subject, []client.Object{
		&corev1.Secret{Name: "creds", Namespace: "default", Data: map[string][]byte{"key": []byte("hijacked")}},
	}, true, nil)

	if !errors.Is(err, ErrOwnershipConflict) {
		t.Fatalf("apply err = %v, want ErrOwnershipConflict", err)
	}
}

type observedObj struct {
	metav1.TypeMeta
	metav1.ObjectMeta
	Status struct {
		ObservedGeneration int64
	}
}

func (o *observedObj) DeepCopyObject() runtime.Object { return o }

type wrongKindObservedObj struct {
	metav1.TypeMeta
	metav1.ObjectMeta
	Status struct {
		ObservedGeneration string
	}
}

func (o *wrongKindObservedObj) DeepCopyObject() runtime.Object { return o }

type unexportedObservedObj struct {
	metav1.TypeMeta
	metav1.ObjectMeta
	Status struct {
		observedGeneration int64
	}
}

func (o *unexportedObservedObj) DeepCopyObject() runtime.Object { return o }

func TestSetObservedGenerationSyncsExportedInt64FieldOnly(t *testing.T) {
	valid := &observedObj{Generation: 7}
	setObservedGeneration(valid)
	if valid.Status.ObservedGeneration != 7 {
		t.Fatalf("ObservedGeneration = %d, want 7", valid.Status.ObservedGeneration)
	}

	wrongKind := &wrongKindObservedObj{Generation: 3}
	wrongKind.Status.ObservedGeneration = "keep"
	setObservedGeneration(wrongKind)
	if wrongKind.Status.ObservedGeneration != "keep" {
		t.Fatalf("wrong kind changed to %q", wrongKind.Status.ObservedGeneration)
	}

	unexported := &unexportedObservedObj{Generation: 4}
	setObservedGeneration(unexported)
	if unexported.Status.observedGeneration != 0 {
		t.Fatalf("unexported field changed to %d", unexported.Status.observedGeneration)
	}

	setObservedGeneration(&corev1.ConfigMap{Generation: 2})
	setObservedGeneration((*observedObj)(nil))
}

type laggingReader struct {
	client.Reader
	calls   int
	catchUp int
	stale   string
	fresh   string
}

func (l *laggingReader) Get(_ context.Context, _ client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
	l.calls++
	if l.calls < l.catchUp {
		obj.SetResourceVersion(l.stale)
	} else {
		obj.SetResourceVersion(l.fresh)
	}

	return nil
}

func TestAfterAStatusWriteTheRunWaitsUntilTheCacheShowsTheWrittenVersion(t *testing.T) {
	reader := &laggingReader{catchUp: 4, stale: "9", fresh: "10"}
	written := &corev1.ConfigMap{Name: "x", ResourceVersion: "10"}

	awaitResourceVersion(t.Context(), reader, written, time.Second, time.Millisecond)

	if reader.calls != 4 {
		t.Fatalf("Get was called %d times, want 4: the wait must end on the first read of version 10", reader.calls)
	}
}

func TestTheWaitForTheCacheEndsAtTheTimeoutWhenTheCacheNeverCatchesUp(t *testing.T) {
	reader := &laggingReader{catchUp: 1 << 30, stale: "9", fresh: "10"}
	written := &corev1.ConfigMap{Name: "x", ResourceVersion: "10"}
	start := time.Now()

	awaitResourceVersion(t.Context(), reader, written, 50*time.Millisecond, time.Millisecond)

	if elapsed := time.Since(start); elapsed < 50*time.Millisecond || elapsed > time.Second {
		t.Fatalf("waited %v, want about 50ms", elapsed)
	}
}

func TestANewerCachedVersionEndsTheWait(t *testing.T) {
	reader := &laggingReader{catchUp: 1, stale: "9", fresh: "12"}
	written := &corev1.ConfigMap{Name: "x", ResourceVersion: "10"}

	awaitResourceVersion(t.Context(), reader, written, time.Second, time.Millisecond)

	if reader.calls != 1 {
		t.Fatalf("Get was called %d times, want 1", reader.calls)
	}
}

func TestTheSubjectWatchKeepsADataEditOfAKindWithoutGeneration(t *testing.T) {
	base := &corev1.ConfigMap{Name: "x", ResourceVersion: "1", Data: map[string]string{"k": "a"}}
	next := base.DeepCopy()
	next.ResourceVersion = "2"
	next.Data["k"] = "b"

	if !ignoreStatusOnlyUpdates().Update(event.UpdateEvent{ObjectOld: base, ObjectNew: next}) {
		t.Fatal("a data edit on an object whose generation stays 0 was dropped")
	}
}

func TestTheSubjectWatchIgnoresAnUpdateThatOnlyChangedTheStatus(t *testing.T) {
	base := &corev1.ConfigMap{Name: "x", Generation: 1, ResourceVersion: "1", Labels: map[string]string{"a": "b"}}
	predicate := ignoreStatusOnlyUpdates()
	change := func(modify func(*corev1.ConfigMap)) bool {
		next := base.DeepCopy()
		next.ResourceVersion = "2"
		modify(next)

		return predicate.Update(event.UpdateEvent{ObjectOld: base, ObjectNew: next})
	}
	now := metav1.Now()

	tests := map[string]struct {
		modify func(*corev1.ConfigMap)
		want   bool
	}{
		"only the resource version": {func(*corev1.ConfigMap) {}, false},
		"generation":                {func(c *corev1.ConfigMap) { c.Generation = 2 }, true},
		"labels":                    {func(c *corev1.ConfigMap) { c.Labels["a"] = "c" }, true},
		"annotations":               {func(c *corev1.ConfigMap) { c.Annotations = map[string]string{"n": "1"} }, true},
		"finalizers":                {func(c *corev1.ConfigMap) { c.Finalizers = []string{"f"} }, true},
		"deletion timestamp":        {func(c *corev1.ConfigMap) { c.DeletionTimestamp = &now }, true},
	}
	for name, tt := range tests {
		if got := change(tt.modify); got != tt.want {
			t.Errorf("%s: update passes = %v, want %v", name, got, tt.want)
		}
	}
}

func TestAnErrorFromApplyingObjectsHidesTheSecretsOfTheSubject(t *testing.T) {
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

	_, err := rec.Reconcile(t.Context(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(subject)})

	if err == nil || strings.Contains(err.Error(), "s3cret-token") || !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("err = %v", err)
	}
}

func namespacedCoreMapper() meta.RESTMapper {
	mapper := meta.NewDefaultRESTMapper(nil)
	mapper.Add(corev1.SchemeGroupVersion.WithKind("Secret"), meta.RESTScopeNamespace)
	mapper.Add(corev1.SchemeGroupVersion.WithKind("ConfigMap"), meta.RESTScopeNamespace)

	return mapper
}

func TestASubjectRelabeledOutOfItsFilterStillReachesTheController(t *testing.T) {
	binding := (&Binding{}).Matching("env=prod")
	inside := &corev1.ConfigMap{Name: "web", Labels: map[string]string{"env": "prod"}}
	outside := &corev1.ConfigMap{Name: "web", Labels: map[string]string{"env": "dev"}}
	update := binding.admitted().Update

	if !update(event.UpdateEvent{ObjectOld: inside, ObjectNew: outside}) {
		t.Fatal("the relabel out of the filter was dropped")
	}
	if update(event.UpdateEvent{ObjectOld: outside, ObjectNew: outside}) {
		t.Fatal("an update of a subject that never matched was admitted")
	}
}

func TestAMemberReadErrorBecomesAReadyConditionAndKeepsTheEventsOfTheResult(t *testing.T) {
	subject := &corev1.ConfigMap{Name: "web", Namespace: "caches"}
	request := NewRequest(subject)
	request.noteErr(NotReadyError(memberUnknown, "member eu-1: no Secret holds the kubeconfig of this member"))
	result := Apply().Event(Normal, "Planned", "going on")
	rec := &reconciler{binding: (&Binding{}).Members(), client: fake.NewClientBuilder().WithRESTMapper(namespacedCoreMapper()).Build()}

	err := rec.validateResult(request, subject, result)

	got := result.Readiness()
	if err != nil || got == nil || got.Status != metav1.ConditionFalse || got.Reason != memberUnknown {
		t.Fatalf("err = %v, readiness = %v", err, got)
	}
	if events := result.Events(); len(events) != 1 || events[0].Reason != "Planned" {
		t.Fatalf("events = %v", events)
	}
}

func TestABuiltInSubjectIsNotGrantedItsStatusSubresource(t *testing.T) {
	opts := Options{Name: "caches", Controllers: func(c *Router, _ *Config) {
		c.Reconcile(func(*Request, *appsv1.Deployment) *Result { return nil })
	}}

	rules, err := Rules(opts)
	if err != nil {
		t.Fatal(err)
	}

	for _, rule := range rules {
		if slices.Contains(rule.Resources, "deployments/status") {
			t.Fatalf("rule %+v grants deployments/status", rule)
		}
	}
}

func TestABuiltInSubjectKeepsItsObservedGenerationAfterTheReconcile(t *testing.T) {
	subject := &appsv1.Deployment{Name: "web", Namespace: "default", Generation: 2, Status: appsv1.DeploymentStatus{ObservedGeneration: 1}}
	mapper := namespacedCoreMapper().(*meta.DefaultRESTMapper)
	mapper.Add(appsv1.SchemeGroupVersion.WithKind("Deployment"), meta.RESTScopeNamespace)
	c := fake.NewClientBuilder().WithScheme(Options{}.Scheme()).WithStatusSubresource(subject).WithObjects(subject).WithRESTMapper(mapper).Build()
	binding := (&Router{bindings: &[]*Binding{}}).Reconcile(func(*Request, *appsv1.Deployment) *Result {
		return Apply(&corev1.ConfigMap{Name: "out", Namespace: "default"})
	})
	rec := &reconciler{binding: binding, kinds: Options{}.mustKinds(), client: c, cache: c, api: c, tracker: newReadTracker(), fieldManager: "test"}
	req := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(subject)}

	for range 2 {
		if _, err := rec.Reconcile(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}

	stored := &appsv1.Deployment{}
	if err := c.Get(t.Context(), req.NamespacedName, stored); err != nil {
		t.Fatal(err)
	}
	if stored.Status.ObservedGeneration != 1 {
		t.Fatalf("observedGeneration = %d, want 1", stored.Status.ObservedGeneration)
	}
}

func TestARequiredSubjectIsNotGrantedItsStatusSubresource(t *testing.T) {
	opts := Options{Name: "lights", Requires: []Kind{KindOf(lightGroup, &Lantern{})}, Controllers: func(c *Router, _ *Config) {
		c.Reconcile(func(*Request, *Lantern) *Result { return nil })
	}}

	rules, err := Rules(opts)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.ContainsFunc(rules, func(r rbacv1.PolicyRule) bool { return slices.Contains(r.Resources, "lanterns") }) {
		t.Fatalf("no rule for lanterns in %+v", rules)
	}
	for _, rule := range rules {
		if slices.Contains(rule.Resources, "lanterns/status") {
			t.Fatalf("rule %+v grants lanterns/status", rule)
		}
	}
}

func TestAnOwnedSubjectIsGrantedItsStatusSubresource(t *testing.T) {
	rules, err := Rules(lanternOptions())
	if err != nil {
		t.Fatal(err)
	}

	if !slices.ContainsFunc(rules, func(r rbacv1.PolicyRule) bool { return slices.Contains(r.Resources, "lanterns/status") }) {
		t.Fatalf("no lanterns/status rule in %+v", rules)
	}
}

func TestARequiredSubjectKeepsItsStatusAfterTheReconcile(t *testing.T) {
	subject := &Lantern{Name: "porch", Namespace: "default", Generation: 2, Status: Status{ObservedGeneration: 1}}
	opts := Options{Name: "lights", Requires: []Kind{KindOf(lightGroup, &Lantern{})}}
	mapper := namespacedCoreMapper().(*meta.DefaultRESTMapper)
	mapper.Add(lightGroup.WithKind("Lantern"), meta.RESTScopeNamespace)
	c := fake.NewClientBuilder().WithScheme(opts.Scheme()).WithStatusSubresource(subject).WithObjects(subject).WithRESTMapper(mapper).Build()
	binding := (&Router{bindings: &[]*Binding{}}).Reconcile(func(*Request, *Lantern) *Result {
		return Apply(&corev1.ConfigMap{Name: "out", Namespace: "default"})
	})
	rec := &reconciler{binding: binding, kinds: opts.mustKinds(), client: c, cache: c, api: c, tracker: newReadTracker(), fieldManager: "test"}
	req := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(subject)}

	for range 2 {
		if _, err := rec.Reconcile(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}

	stored := &Lantern{}
	if err := c.Get(t.Context(), req.NamespacedName, stored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored.Status, Status{ObservedGeneration: 1}) {
		t.Fatalf("status = %+v, want it unchanged", stored.Status)
	}
}
