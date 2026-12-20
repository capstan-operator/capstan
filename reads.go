package operator

import (
	"reflect"
	"sync"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

type readRef struct {
	member    string
	typ       reflect.Type
	gvk       schema.GroupVersionKind
	namespace string
	name      string
	list      bool
}

type readTracker struct {
	mu        sync.Mutex
	bySubject map[types.NamespacedName]map[readRef]struct{}
	byRef     map[readRef]map[types.NamespacedName]struct{}
}

func newReadTracker() *readTracker {
	return &readTracker{
		bySubject: map[types.NamespacedName]map[readRef]struct{}{},
		byRef:     map[readRef]map[types.NamespacedName]struct{}{},
	}
}

type readRun struct {
	tracker *readTracker
	subject types.NamespacedName
	seen    map[readRef]struct{}
	mu      *sync.Mutex
	member  string
}

func (run *readRun) in(member string) *readRun {
	if run == nil {
		return nil
	}
	scoped := *run
	scoped.member = member

	return &scoped
}

func (t *readTracker) begin(subject types.NamespacedName) *readRun {
	return &readRun{tracker: t, subject: subject, seen: map[readRef]struct{}{}, mu: &sync.Mutex{}}
}

func (run *readRun) get(sample client.Object, namespace, name string) {
	run.note(readRef{typ: kindOf(sample), namespace: namespace, name: name})
}

func (run *readRun) list(sample client.Object, namespace string) {
	run.note(readRef{typ: kindOf(sample), namespace: namespace, list: true})
}

func (run *readRun) getKind(gvk schema.GroupVersionKind, namespace, name string) {
	run.note(readRef{typ: reflect.TypeFor[unstructured.Unstructured](), gvk: gvk, namespace: namespace, name: name})
}

func (run *readRun) listKind(gvk schema.GroupVersionKind, namespace string) {
	run.note(readRef{typ: reflect.TypeFor[unstructured.Unstructured](), gvk: gvk, namespace: namespace, list: true})
}

func (run *readRun) note(ref readRef) {
	if run == nil {
		return
	}
	ref.member = run.member
	run.mu.Lock()
	defer run.mu.Unlock()
	if _, ok := run.seen[ref]; ok {
		return
	}
	run.seen[ref] = struct{}{}
	run.tracker.add(run.subject, ref)
}

func (run *readRun) finish() {
	run.mu.Lock()
	defer run.mu.Unlock()
	run.tracker.replace(run.subject, run.seen)
}

func (t *readTracker) add(subject types.NamespacedName, ref readRef) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.byRef[ref] == nil {
		t.byRef[ref] = map[types.NamespacedName]struct{}{}
	}
	t.byRef[ref][subject] = struct{}{}
}

func (t *readTracker) replace(subject types.NamespacedName, seen map[readRef]struct{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.unlink(subject, seen)
	t.bySubject[subject] = seen
}

func (t *readTracker) drop(subject types.NamespacedName) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.unlink(subject, nil)
	delete(t.bySubject, subject)
}

func (t *readTracker) unlink(subject types.NamespacedName, keep map[readRef]struct{}) {
	for ref := range t.bySubject[subject] {
		if _, ok := keep[ref]; ok {
			continue
		}
		delete(t.byRef[ref], subject)
		if len(t.byRef[ref]) == 0 {
			delete(t.byRef, ref)
		}
	}
}

func (t *readTracker) readersOf(changed client.Object) []reconcile.Request {
	return t.readersIn("", changed)
}

func (t *readTracker) readersIn(member string, changed client.Object) []reconcile.Request {
	t.mu.Lock()
	defer t.mu.Unlock()

	typ, namespace := kindOf(changed), changed.GetNamespace()
	var gvk schema.GroupVersionKind
	if u, ok := changed.(*unstructured.Unstructured); ok {
		gvk = u.GroupVersionKind()
	}
	found := map[types.NamespacedName]struct{}{}
	collect := func(ref readRef) {
		for subject := range t.byRef[ref] {
			found[subject] = struct{}{}
		}
	}
	collect(readRef{member: member, typ: typ, gvk: gvk, namespace: namespace, name: changed.GetName()})
	if namespace == "" {
		for ref := range t.byRef {
			if ref.list && ref.member == member && ref.typ == typ && ref.gvk == gvk {
				collect(ref)
			}
		}
	} else {
		collect(readRef{member: member, typ: typ, gvk: gvk, namespace: namespace, list: true})
		collect(readRef{member: member, typ: typ, gvk: gvk, list: true})
	}

	requests := make([]reconcile.Request, 0, len(found))
	for subject := range found {
		requests = append(requests, reconcile.Request{NamespacedName: subject})
	}

	return requests
}

func kindOf(obj client.Object) reflect.Type { return reflect.TypeOf(obj).Elem() }
