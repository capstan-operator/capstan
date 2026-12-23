package operatortest

import (
	"context"
	"slices"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/httpclient"
)

// WithOwned sets the objects that already exist for the subject.
func WithOwned(objs ...client.Object) ReconcileOption {
	return reconcileOption(func(_ testing.TB, s *settings) {
		s.owned = append(s.owned, objs...)
	})
}

// WithObjects sets the objects that the handler can read with List.
func WithObjects(objs ...client.Object) ReconcileOption {
	return reconcileOption(func(_ testing.TB, s *settings) {
		s.objects = append(s.objects, objs...)
	})
}

// WithIndex sets the function that ListBy uses for the index of kind U. Pass the function given to Binding.Index.
func WithIndex[U any, PU interface {
	*U
	client.Object
}](index string, fn func(PU) []string) ReconcileOption {
	return reconcileOption(func(_ testing.TB, s *settings) {
		s.indexes = append(s.indexes, func(r *operator.Request) { r.ReadingIndex[U, PU](index, fn) })
	})
}

// WithMemberObjects sets the objects that the handler can read with Request.Member(member).
func WithMemberObjects(member string, objs ...client.Object) ReconcileOption {
	return reconcileOption(func(_ testing.TB, s *settings) {
		if s.memberObjects == nil {
			s.memberObjects = map[string][]client.Object{}
		}
		s.memberObjects[member] = append(s.memberObjects[member], objs...)
	})
}

// WithServices sets the services that the handler reads with operator.ServicesOf, for example a pointer to the app Services.
func WithServices(services ...any) SharedOption {
	return sharedOption(func(_ testing.TB, s *settings) { s.services = append(s.services, services...) })
}

// WithContext sets the base context for the reconcile request or cluster.
func WithContext(ctx context.Context) SharedOption {
	return sharedOption(func(_ testing.TB, s *settings) { s.ctx = ctx })
}

// WithHTTP sets the application-scoped HTTP client for the reconcile request or cluster.
func WithHTTP(httpClient *httpclient.Client) SharedOption {
	return sharedOption(func(_ testing.TB, s *settings) { s.http = httpClient })
}

// WithNow freezes the application clock at at for the reconcile request or cluster.
func WithNow(at time.Time) SharedOption {
	return sharedOption(func(_ testing.TB, s *settings) { s.now = &at })
}

// Outcome is what a reconcile function asked for.
type Outcome struct {
	t      testing.TB
	Result *operator.Result
	owned  []client.Object
}

// Reconcile runs fn for the subject without a cluster.
// It runs fn on any subject: Matching and MatchingAnnotations belong to the controller, so test them with New.
// The result is completed the way the framework does before it applies: names, namespaces and labels are filled.
func Reconcile[T client.Object](t testing.TB, fn func(*operator.Request, T) *operator.Result, subject T, opts ...ReconcileOption) *Outcome {
	t.Helper()
	s := &settings{}
	for _, apply := range opts {
		apply.applyToReconcile(t, s)
	}

	for _, o := range s.owned {
		if o.GetNamespace() == "" && !operator.IsClusterScoped(o) {
			o.SetNamespace(subject.GetNamespace())
		}
		adopt(subject, o)
	}

	ctx := appContext(t, s)
	request := operator.NewRequestWithContext(ctx, subject, s.owned...).Reading(s.objects...)
	for _, index := range s.indexes {
		index(request)
	}
	for member, objs := range s.memberObjects {
		request.ReadingIn(member, objs...)
	}
	for member := range s.memberLogAnswer {
		if _, ok := s.memberObjects[member]; !ok {
			request.ReadingIn(member)
		}
	}
	result := fn(request, subject)
	if result == nil {
		result = operator.Fail(nil)
	}
	request.ApplyPendingError(result)
	if misuse := result.Misuse(); misuse != "" {
		t.Fatalf("%s", misuse)
	}
	if err := result.Complete(subject, namespaced); err != nil {
		t.Fatalf("complete the result: %v", err)
	}

	subjectNamespaced, err := namespaced(subject)
	if err != nil {
		t.Fatalf("the scope of the subject: %v", err)
	}
	for _, member := range result.Members() {
		if err := result.CompleteTo(member, subject, subjectNamespaced, namespaced); err != nil {
			t.Fatalf("complete the objects for member %s: %v", member, err)
		}
	}

	return &Outcome{t: t, Result: result, owned: s.owned}
}

// AssertReady fails the test unless the result sets Ready to true with that reason.
func (o *Outcome) AssertReady(reason string) {
	o.t.Helper()
	o.assertReadiness(true, reason)
}

// AssertNotReady fails the test unless the result sets Ready to false with that reason.
func (o *Outcome) AssertNotReady(reason string) {
	o.t.Helper()
	o.assertReadiness(false, reason)
}

func (o *Outcome) assertReadiness(ready bool, reason string) {
	o.t.Helper()
	got := o.Result.Readiness()
	if got == nil {
		o.t.Fatalf("the result sets no Ready override, want ready=%t with reason %q", ready, reason)

		return
	}
	want := metav1.ConditionFalse
	if ready {
		want = metav1.ConditionTrue
	}
	if got.Status != want || got.Reason != reason {
		o.t.Fatalf("the result sets Ready=%s with reason %q and message %q, want Ready=%s with reason %q", got.Status, got.Reason, got.Message, want, reason)
	}
}

// Pruned returns the names of the existing owned objects of kind U that the result deletes.
// It is empty unless the result prunes: it asked for Prune and carries no NotReady override.
func (o *Outcome) Pruned[U any]() []string {
	var names []string
	if !o.Result.Pruning() {
		return names
	}
	applied := map[string]bool{}
	for _, obj := range slices.Concat(o.Result.Applied(), o.Result.Detached(), o.Result.Patched()) {
		if _, ok := any(obj).(*U); ok {
			applied[obj.GetNamespace()+"/"+obj.GetName()] = true
		}
	}
	for _, obj := range o.owned {
		if _, ok := any(obj).(*U); ok && !applied[obj.GetNamespace()+"/"+obj.GetName()] {
			names = append(names, obj.GetNamespace()+"/"+obj.GetName())
		}
	}

	return names
}

// RequeueAfter returns the delay the function asked for, or zero when it asked for none.
func (o *Outcome) RequeueAfter() time.Duration { return o.Result.Requeue() }

// Released tells whether a finalizer asked to remove the finalizer.
func (o *Outcome) Released() bool { return o.Result.Released() }

// Events returns the Kubernetes Events recorded on the result.
func (o *Outcome) Events() []operator.Event { return o.Result.Events() }

// Applied returns the applied object of kind U with that name, and fails the test when there is none.
func (o *Outcome) Applied[U any](name string) *U {
	o.t.Helper()
	var names []string
	for _, obj := range o.Result.Applied() {
		u, ok := any(obj).(*U)
		if !ok {
			continue
		}
		if obj.GetName() == name {
			return u
		}
		names = append(names, obj.GetName())
	}
	o.t.Fatalf("no applied %T named %q, applied of that kind: %v", new(U), name, names)

	return nil
}

// AppliedTo returns the object of kind U with that name that the result applies in the member, and fails the test when there is none.
func (o *Outcome) AppliedTo[U any](member, name string) *U {
	o.t.Helper()
	var names []string
	for _, obj := range o.Result.AppliedTo(member) {
		u, ok := any(obj).(*U)
		if !ok {
			continue
		}
		if obj.GetName() == name {
			return u
		}
		names = append(names, obj.GetName())
	}
	o.t.Fatalf("no %T named %q applied to member %q, applied of that kind: %v", new(U), name, member, names)

	return nil
}

// Patched returns the patched object of kind U with that name, and fails the test when there is none.
func (o *Outcome) Patched[U any](name string) *U {
	o.t.Helper()
	var names []string
	for _, obj := range o.Result.Patched() {
		u, ok := any(obj).(*U)
		if !ok {
			continue
		}
		if obj.GetName() == name {
			return u
		}
		names = append(names, obj.GetName())
	}
	o.t.Fatalf("no patched %T named %q, patched of that kind: %v", new(U), name, names)

	return nil
}

func adopt(owner, owned client.Object) {
	if metav1.GetControllerOf(owned) != nil {
		return
	}
	if owner.GetUID() == "" {
		owner.SetUID(types.UID("operatortest-" + owner.GetName()))
	}
	owned.SetOwnerReferences(append(owned.GetOwnerReferences(), *metav1.NewControllerRef(owner, owner.GetObjectKind().GroupVersionKind())))
}

func namespaced(obj runtime.Object) (bool, error) {
	o, ok := obj.(client.Object)
	if !ok {
		return true, nil
	}

	return !operator.IsClusterScoped(o), nil
}
