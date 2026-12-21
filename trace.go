package operator

import (
	"container/list"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/capstan-operator/capstan/date"
	"github.com/capstan-operator/capstan/internal/scope"
)

const (
	tracesPerSubject = 5
	traceSubjects    = 2000
	traceListLimit   = 200
)

const (
	PhaseReconcile = "reconcile"
	PhaseFinalize  = "finalize"
	PhaseRelease   = "release"
)

const (
	ReadySourceComputed  = "computed"
	ReadySourceOverride  = "override"
	ReadySourceUnchanged = "unchanged"
)

const (
	NextRequeueAfter = "RequeueAfter"
	NextEvery        = "Every"
	NextBackoff      = "Backoff"
	NextError        = "Error"
)

// Trace is what one reconcile did to one subject. The operator keeps the last few of each subject in memory.
type Trace struct {
	Phase              string        `json:"phase"`
	Started            time.Time     `json:"started"`
	DurationMillis     int64         `json:"durationMs"`
	Generation         int64         `json:"generation"`
	ObservedGeneration int64         `json:"observedGeneration"`
	ObservedBefore     int64         `json:"observedGenerationBefore"`
	Reads              []TraceRead   `json:"reads,omitempty"`
	ReadsTruncated     bool          `json:"readsTruncated,omitempty"`
	Pods               []TracePods   `json:"podsOf,omitempty"`
	Applied            []TraceObject `json:"applied,omitempty"`
	Pruned             []TraceObject `json:"pruned,omitempty"`
	Members            []TraceMember `json:"members,omitempty"`
	Ready              *TraceReady   `json:"ready,omitempty"`
	Error              string        `json:"error,omitempty"`
	Retries            int           `json:"retries"`
	Next               *TraceNext    `json:"next,omitempty"`
}

// TraceRead is one read of a reconcile.
type TraceRead struct {
	Member    string `json:"member,omitempty"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name,omitempty"`
	List      bool   `json:"list,omitempty"`
	Count     int    `json:"count,omitempty"`
	Found     bool   `json:"found"`
	Declared  string `json:"declared"`
	Via       string `json:"via"`
	Error     string `json:"error,omitempty"`
}

// TracePods is one PodsOf call of a reconcile.
type TracePods struct {
	Member    string `json:"member,omitempty"`
	Workload  string `json:"workload"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Count     int    `json:"count"`
	Error     string `json:"error,omitempty"`
}

// TraceObject is an object that a reconcile applied, patched or deleted. Member is empty for the cluster of the operator.
type TraceObject struct {
	Member    string `json:"member,omitempty"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Mode      string `json:"mode,omitempty"`
	Status    string `json:"status,omitempty"`
	Message   string `json:"message,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Error     string `json:"error,omitempty"`
}

// TraceMember is what a reconcile found out about one member cluster.
type TraceMember struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Message string `json:"message,omitempty"`
	Applied int    `json:"applied"`
}

// TraceReady is the Ready condition a reconcile ended with.
type TraceReady struct {
	Status   string       `json:"status"`
	Reason   string       `json:"reason"`
	Message  string       `json:"message,omitempty"`
	Source   string       `json:"source"`
	Computed *TraceReady  `json:"computed,omitempty"`
	Since    *metav1.Time `json:"since,omitempty"`
}

// TraceNext tells when the subject reconciles again and why.
type TraceNext struct {
	AfterMillis int64  `json:"afterMs"`
	Cause       string `json:"cause"`
}

// TraceSubject names a subject and its last known Ready condition.
type TraceSubject struct {
	Group         string    `json:"group"`
	Kind          string    `json:"kind"`
	Namespace     string    `json:"namespace,omitempty"`
	Name          string    `json:"name"`
	ReadyStatus   string    `json:"readyStatus,omitempty"`
	ReadyReason   string    `json:"readyReason,omitempty"`
	LastReconcile time.Time `json:"lastReconcile"`
}

// Explanation is what the explain endpoint returns for one subject. Traces run from the newest to the oldest.
type Explanation struct {
	Subject TraceSubject `json:"subject"`
	Now     time.Time    `json:"now"`
	Traces  []Trace      `json:"traces"`
}

type subjectKey struct {
	group, kind, namespace, name string
}

type subjectTraces struct {
	key      subjectKey
	traces   []Trace
	failures int
}

type traceStore struct {
	mu       sync.Mutex
	limit    int
	order    *list.List
	subjects map[subjectKey]*list.Element
}

func newTraceStore(limit int) *traceStore {
	return &traceStore{limit: limit, order: list.New(), subjects: map[subjectKey]*list.Element{}}
}

func (s *traceStore) entry(key subjectKey) *subjectTraces {
	if el, ok := s.subjects[key]; ok {
		s.order.MoveToFront(el)

		return el.Value.(*subjectTraces)
	}
	entry := &subjectTraces{key: key}
	s.subjects[key] = s.order.PushFront(entry)
	for s.order.Len() > s.limit {
		oldest := s.order.Back()
		delete(s.subjects, oldest.Value.(*subjectTraces).key)
		s.order.Remove(oldest)
	}

	return entry
}

func (s *traceStore) failures(key subjectKey) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if el, ok := s.subjects[key]; ok {
		return el.Value.(*subjectTraces).failures
	}

	return 0
}

func (s *traceStore) add(key subjectKey, t Trace) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.entry(key)
	if t.Error != "" {
		entry.failures++
	} else {
		entry.failures = 0
	}
	entry.traces = append(entry.traces, t)
	if len(entry.traces) > tracesPerSubject {
		entry.traces = slices.Delete(entry.traces, 0, len(entry.traces)-tracesPerSubject)
	}
}

func (s *traceStore) forget(key subjectKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if el, ok := s.subjects[key]; ok {
		delete(s.subjects, key)
		s.order.Remove(el)
	}
}

func (s *traceStore) get(key subjectKey) (Explanation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	el, ok := s.subjects[key]
	if !ok {
		return Explanation{}, false
	}
	entry := el.Value.(*subjectTraces)
	traces := slices.Clone(entry.traces)
	slices.Reverse(traces)

	return Explanation{Subject: subjectOf(entry), Traces: traces}, true
}

func (s *traceStore) find(kind, group, namespace, name string) (Explanation, bool, error) {
	s.mu.Lock()
	var matches []subjectKey
	for key := range s.subjects {
		if strings.EqualFold(key.kind, kind) && (group == "" || key.group == group) && key.namespace == namespace && key.name == name {
			matches = append(matches, key)
		}
	}
	s.mu.Unlock()
	switch len(matches) {
	case 0:
		return Explanation{}, false, nil
	case 1:
		found, ok := s.get(matches[0])

		return found, ok, nil
	}
	groups := make([]string, len(matches))
	for i, key := range matches {
		groups[i] = key.group
	}
	slices.Sort(groups)

	return Explanation{}, false, fmt.Errorf("%s %q matches several groups (%s): pass the group", kind, name, strings.Join(groups, ", "))
}

func (s *traceStore) subjectsOf(kind, group string) []TraceSubject {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []TraceSubject
	for el := s.order.Front(); el != nil; el = el.Next() {
		entry := el.Value.(*subjectTraces)
		if (kind == "" || strings.EqualFold(entry.key.kind, kind)) && (group == "" || entry.key.group == group) {
			out = append(out, subjectOf(entry))
		}
	}
	slices.SortFunc(out, func(a, b TraceSubject) int {
		return compareStrings(a.Kind+"/"+a.Namespace+"/"+a.Name, b.Kind+"/"+b.Namespace+"/"+b.Name)
	})

	return out
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}

	return 0
}

func subjectOf(entry *subjectTraces) TraceSubject {
	subject := TraceSubject{Group: entry.key.group, Kind: entry.key.kind, Namespace: entry.key.namespace, Name: entry.key.name}
	for _, t := range slices.Backward(entry.traces) {

		if subject.LastReconcile.IsZero() {
			subject.LastReconcile = t.Started
		}
		if t.Ready != nil {
			subject.ReadyStatus, subject.ReadyReason = t.Ready.Status, t.Ready.Reason

			break
		}
	}

	return subject
}

type traceRun struct {
	mu           sync.Mutex
	store        *traceStore
	key          subjectKey
	started      time.Time
	began        time.Time
	subject      client.Object
	redactor     *redactor
	trace        Trace
	skip         bool
	declared     func(member string, obj client.Object) string
	declaredKind func(member string, gvk schema.GroupVersionKind) string
	next         *TraceNext
	memberOf     *traceRun
	memberName   string
}

func newTraceRun(ctx context.Context, req reconcile.Request, gvk schema.GroupVersionKind) *traceRun {
	app, ok := scope.Find[*application](ctx)
	if !ok || app.traces == nil {
		return nil
	}

	return &traceRun{
		store:   app.traces,
		key:     subjectKey{gvk.Group, gvk.Kind, req.Namespace, req.Name},
		started: date.Now(ctx),
		began:   time.Now(),
		trace:   Trace{Phase: PhaseReconcile},
	}
}

func (t *traceRun) in(member string) *traceRun {
	if t == nil {
		return nil
	}

	return &traceRun{memberOf: t.root(), memberName: member, declared: t.declared, declaredKind: t.declaredKind}
}

func (t *traceRun) root() *traceRun {
	if t.memberOf != nil {
		return t.memberOf
	}

	return t
}

func (t *traceRun) phase(phase string) {
	if t == nil {
		return
	}
	root := t.root()
	root.mu.Lock()
	defer root.mu.Unlock()
	root.trace.Phase = phase
}

func (t *traceRun) observe(obj client.Object) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.subject = obj
	t.trace.Generation = obj.GetGeneration()
	t.trace.ObservedBefore = observedGenerationOf(obj)
}

func (t *traceRun) attach(red *redactor, b *Binding) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.redactor = red
	t.declared, t.declaredKind = b.declaredAs, b.declaredKindAs
}

func (t *traceRun) forget() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.skip = true
	t.store.forget(t.key)
}

func (t *traceRun) cause(after time.Duration, cause string) {
	if t == nil {
		return
	}
	root := t.root()
	root.mu.Lock()
	defer root.mu.Unlock()
	root.next = &TraceNext{AfterMillis: after.Milliseconds(), Cause: cause}
}

func (t *traceRun) read(r TraceRead) {
	if t == nil {
		return
	}
	root := t.root()
	r.Member = t.memberName
	root.mu.Lock()
	defer root.mu.Unlock()
	for i, seen := range root.trace.Reads {
		if seen.Member == r.Member && seen.Kind == r.Kind && seen.Namespace == r.Namespace && seen.Name == r.Name && seen.List == r.List {
			if r.Via == "Require" || r.Via == "Exists" {
				root.trace.Reads[i].Via = r.Via
			}
			root.trace.Reads[i].Found, root.trace.Reads[i].Count, root.trace.Reads[i].Error = r.Found, r.Count, r.Error

			return
		}
	}
	if len(root.trace.Reads) >= traceListLimit {
		root.trace.ReadsTruncated = true

		return
	}
	root.trace.Reads = append(root.trace.Reads, r)
}

func (t *traceRun) got(sample client.Object, namespace, name, via string, found bool, err error) {
	if t == nil {
		return
	}
	t.finishRead(TraceRead{Kind: kindName(sample), Namespace: namespace, Name: name, Via: via, Found: found, Declared: t.declared(t.memberName, sample)}, err)
}

func (t *traceRun) listed(sample client.Object, namespace string, count int, err error) {
	if t == nil {
		return
	}
	t.finishRead(TraceRead{Kind: kindName(sample), Namespace: namespace, List: true, Count: count, Via: "List", Found: count > 0, Declared: t.declared(t.memberName, sample)}, err)
}

func (t *traceRun) listedBy(sample client.Object, namespace, index, value string, count int, err error) {
	if t == nil {
		return
	}
	t.finishRead(TraceRead{Kind: kindName(sample), Namespace: namespace, Name: index + "=" + value, List: true, Count: count, Via: "ListBy", Found: count > 0, Declared: t.declared(t.memberName, sample)}, err)
}

func (t *traceRun) gotKind(gvk schema.GroupVersionKind, namespace, name string, found bool, err error) {
	if t == nil {
		return
	}
	t.finishRead(TraceRead{Kind: gvk.Kind, Namespace: namespace, Name: name, Via: "GetKind", Found: found, Declared: t.declaredKind(t.memberName, gvk)}, err)
}

func (t *traceRun) listedKind(gvk schema.GroupVersionKind, namespace string, count int, err error) {
	if t == nil {
		return
	}
	t.finishRead(TraceRead{Kind: gvk.Kind, Namespace: namespace, List: true, Count: count, Via: "ListKind", Found: count > 0, Declared: t.declaredKind(t.memberName, gvk)}, err)
}

func (t *traceRun) finishRead(entry TraceRead, err error) {
	if err != nil {
		entry.Error, entry.Found = err.Error(), false
	}
	t.read(entry)
}

func isNilWorkload(workload client.Object) bool {
	if workload == nil {
		return true
	}
	v := reflect.ValueOf(workload)

	return v.Kind() == reflect.Pointer && v.IsNil()
}

func (t *traceRun) pods(workload client.Object, count int, err error) {
	if t == nil || isNilWorkload(workload) {
		return
	}
	entry := TracePods{Member: t.memberName, Workload: kindName(workload), Namespace: workload.GetNamespace(), Name: workload.GetName(), Count: count}
	if err != nil {
		entry.Error = err.Error()
	}
	root := t.root()
	root.mu.Lock()
	defer root.mu.Unlock()
	root.trace.Pods = append(root.trace.Pods, entry)
}

func (t *traceRun) apply(obj client.Object, member, mode string) {
	if t == nil {
		return
	}
	root := t.root()
	root.mu.Lock()
	defer root.mu.Unlock()
	root.trace.Applied = append(root.trace.Applied, TraceObject{
		Member: member, Kind: kindName(obj), Namespace: obj.GetNamespace(), Name: obj.GetName(), Mode: mode,
	})
}

func (t *traceRun) applyFailed(obj client.Object, member string, err error) {
	if t == nil {
		return
	}
	root := t.root()
	root.mu.Lock()
	defer root.mu.Unlock()
	root.trace.Applied = append(root.trace.Applied, TraceObject{
		Member: member, Kind: kindName(obj), Namespace: obj.GetNamespace(), Name: obj.GetName(), Error: err.Error(),
	})
}

func (t *traceRun) statuses(member string, details []objectStatus) {
	if t == nil {
		return
	}
	root := t.root()
	root.mu.Lock()
	defer root.mu.Unlock()
	for _, d := range details {
		for i, o := range root.trace.Applied {
			if o.Member == member && o.Status == "" && o.Kind == d.kind && o.Namespace == d.namespace && o.Name == d.name {
				root.trace.Applied[i].Status, root.trace.Applied[i].Message = d.status, d.message

				break
			}
		}
	}
}

func (t *traceRun) pruned(obj client.Object, member, reason string) {
	if t == nil {
		return
	}
	root := t.root()
	root.mu.Lock()
	defer root.mu.Unlock()
	root.trace.Pruned = append(root.trace.Pruned, TraceObject{
		Member: member, Kind: kindName(obj), Namespace: obj.GetNamespace(), Name: obj.GetName(), Mode: "deleted", Reason: reason,
	})
}

func (t *traceRun) member(name string, count int, v verdict) {
	if t == nil {
		return
	}
	root := t.root()
	root.mu.Lock()
	defer root.mu.Unlock()
	root.trace.Members = append(root.trace.Members, TraceMember{Name: name, Status: string(v.status), Reason: v.reason, Message: v.message, Applied: count})
}

func (t *traceRun) ready(computed, final verdict, overridden bool) {
	if t == nil {
		return
	}
	root := t.root()
	root.mu.Lock()
	defer root.mu.Unlock()
	root.trace.Ready = &TraceReady{Status: string(final.status), Reason: final.reason, Message: final.message, Source: ReadySourceComputed}
	if overridden {
		root.trace.Ready.Source = ReadySourceOverride
		root.trace.Ready.Computed = &TraceReady{Status: string(computed.status), Reason: computed.reason, Message: computed.message, Source: ReadySourceComputed}
	}
}

func (t *traceRun) finish(res reconcile.Result, err error) {
	if t == nil || t.skip {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	tr := t.trace
	tr.Started = t.started
	tr.DurationMillis = time.Since(t.began).Milliseconds()
	if t.subject != nil {
		tr.Generation = t.subject.GetGeneration()
		tr.ObservedGeneration = observedGenerationOf(t.subject)
		if tr.Ready == nil {
			tr.Ready = readyOf(t.subject)
		} else if cond := readyCondition(t.subject); cond != nil && cond.Reason == tr.Ready.Reason {
			since := cond.LastTransitionTime
			tr.Ready.Since = &since
		}
	}
	if err != nil {
		tr.Error = err.Error()
		tr.Retries = t.store.failures(t.key) + 1
		tr.Next = &TraceNext{Cause: NextError}
	} else if t.next != nil {
		tr.Next = t.next
	} else if res.RequeueAfter > 0 {
		tr.Next = &TraceNext{AfterMillis: res.RequeueAfter.Milliseconds(), Cause: NextRequeueAfter}
	}
	scrub(&tr, t.redactor.apply)
	t.store.add(t.key, tr)
}

func readyCondition(obj client.Object) *metav1.Condition {
	conditions := conditionsOf(obj)
	if conditions == nil {
		return nil
	}

	return meta.FindStatusCondition(*conditions, readyType)
}

func readyOf(obj client.Object) *TraceReady {
	cond := readyCondition(obj)
	if cond == nil {
		return nil
	}
	since := cond.LastTransitionTime

	return &TraceReady{Status: string(cond.Status), Reason: cond.Reason, Message: cond.Message, Source: ReadySourceUnchanged, Since: &since}
}

func scrub(t *Trace, clean func(string) string) {
	t.Error = clean(t.Error)
	for i := range t.Reads {
		t.Reads[i].Error = clean(t.Reads[i].Error)
	}
	for i := range t.Pods {
		t.Pods[i].Error = clean(t.Pods[i].Error)
	}
	for _, group := range [][]TraceObject{t.Applied, t.Pruned} {
		for i := range group {
			group[i].Message, group[i].Error = clean(group[i].Message), clean(group[i].Error)
		}
	}
	for i := range t.Members {
		t.Members[i].Message = clean(t.Members[i].Message)
	}
	if t.Ready != nil {
		t.Ready.Message = clean(t.Ready.Message)
		if t.Ready.Computed != nil {
			t.Ready.Computed.Message = clean(t.Ready.Computed.Message)
		}
	}
}

func kindName(obj client.Object) string {
	if u, ok := obj.(*unstructured.Unstructured); ok {
		return u.GetKind()
	}

	return kindOf(obj).Name()
}

func (b *Binding) declaredAs(member string, obj client.Object) string {
	typ := kindOf(obj)
	if member != "" {
		return b.declaredInMembersAs(typ)
	}
	for _, k := range b.owned {
		if k.typ == typ {
			return "Owns"
		}
	}
	for _, k := range b.reads {
		if k.typ != typ {
			continue
		}
		switch {
		case k.patch:
			return "Patches"
		case k.watch:
			return "Watches"
		}

		return "Reads"
	}

	return ""
}

func (b *Binding) declaredInMembersAs(typ reflect.Type) string {
	for _, k := range b.memberKinds {
		if k.typ == typ {
			return "OwnsInMembers"
		}
	}
	for _, k := range b.memberReads {
		if k.typ == typ {
			if k.watch {
				return "WatchesInMembers"
			}

			return "ReadsInMembers"
		}
	}

	return ""
}

func (b *Binding) declaredKindAs(member string, gvk schema.GroupVersionKind) string {
	if member != "" {
		if k, ok := b.memberKindRead(gvk); ok {
			if k.watch {
				return "WatchesKindInMembers"
			}

			return "ReadsKindInMembers"
		}

		return ""
	}
	if k, ok := b.kindRead(gvk); ok {
		if k.watch {
			return "WatchesKind"
		}

		return "ReadsKind"
	}
	if b.allKinds {
		return "ReadsAllKinds"
	}

	return ""
}

type objectStatus struct {
	kind, namespace, name string
	status, message       string
}

// Traces returns the last traces of the subject that the operator of ctx reconciled, newest first.
func Traces(ctx context.Context, subject client.Object) []Trace {
	app, ok := scope.Find[*application](ctx)
	if !ok || app.traces == nil {
		return nil
	}
	gvk, err := apiutil.GVKForObject(subject, app.scheme())
	if err != nil {
		return nil
	}
	found, ok := app.traces.get(subjectKey{gvk.Group, gvk.Kind, subject.GetNamespace(), subject.GetName()})
	if !ok {
		return nil
	}

	return found.Traces
}
