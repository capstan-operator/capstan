package operator

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const (
	memberUnreachable = "MemberUnreachable"
	memberUnknown     = "MemberUnknown"
	memberApplyFailed = "MemberApplyFailed"
)

type memberVerdict struct {
	member  string
	count   int
	verdict verdict
}

type memberState struct {
	verdicts []memberVerdict
	problems int
	down     bool
	errs     []error
	trace    *traceRun
}

func (s *memberState) has(member string) bool {
	return slices.ContainsFunc(s.verdicts, func(v memberVerdict) bool { return v.member == member })
}

func (s *memberState) add(member string, count int, v verdict) {
	s.verdicts = append(s.verdicts, memberVerdict{member, count, v})
	s.trace.member(member, count, v)
}

func (s *memberState) fail(member, reason string, err error) {
	s.problems++
	s.down = s.down || reason == memberUnreachable
	s.add(member, 0, verdict{metav1.ConditionFalse, reason, err.Error()})
}

func severity(reason string) int {
	switch reason {
	case reasonFailed:
		return 0
	case memberUnreachable, memberUnknown, memberApplyFailed:
		return 1
	case reasonProvisioning:
		return 2
	}

	return 3
}

func (s *memberState) combine(local verdict, localCount int) verdict {
	if s == nil {
		return local
	}
	all := []verdict{local}
	count := localCount
	for _, mv := range s.verdicts {
		count += mv.count
		v := mv.verdict
		v.message = fmt.Sprintf("member %s: %s", mv.member, v.message)
		all = append(all, v)
	}
	notReady := slices.DeleteFunc(all, func(v verdict) bool { return v.status == metav1.ConditionTrue })
	if len(notReady) == 0 {
		return verdict{metav1.ConditionTrue, reasonReady, fmt.Sprintf("%d applied objects are current", count)}
	}
	slices.SortStableFunc(notReady, func(a, b verdict) int { return severity(a.reason) - severity(b.reason) })
	messages := make([]string, len(notReady))
	for i, v := range notReady {
		messages[i] = v.message
	}

	return verdict{metav1.ConditionFalse, notReady[0].reason, strings.Join(messages, "; ")}
}

func (r *reconciler) memberRequests(ctx context.Context, changed client.Object) []reconcile.Request {
	if changed.GetName() != "" {
		return []reconcile.Request{{NamespacedName: client.ObjectKeyFromObject(changed)}}
	}
	list, err := newList(r.client.Scheme(), r.binding.newSubject())
	if err != nil {
		return nil
	}
	if err := r.client.List(ctx, list); err != nil {
		return nil
	}
	items, err := meta.ExtractList(list)
	if err != nil {
		return nil
	}
	requests := make([]reconcile.Request, 0, len(items))
	for _, item := range items {
		if o, ok := item.(client.Object); ok {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(o)})
		}
	}

	return requests
}

func (r *reconciler) memberHandler() handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(r.memberRequests)
}

func (r *reconciler) checkMembers(result *Result) error {
	if len(result.toMembers) == 0 {
		return nil
	}
	if !r.binding.members {
		return errors.New("Result.To needs Members() on the controller")
	}
	for _, to := range result.toMembers {
		for _, obj := range to.objs {
			if !r.binding.declaresInMembers(obj) {
				return fmt.Errorf("member %s: %T is not declared on the controller, add OwnsInMembers", to.member, obj)
			}
		}
	}

	return nil
}

func (r *reconciler) recordedMembers(subject client.Object) []string {
	var names []string
	for name := range strings.SplitSeq(subject.GetAnnotations()[r.members.keys.members], ",") {
		if name != "" {
			names = append(names, name)
		}
	}

	return names
}

type memberReach struct {
	ctx     context.Context
	members *memberRegistry
	reached map[string]reachedMember
}

type reachedMember struct {
	member *member
	err    error
}

func (m *memberReach) resolve(name string) (*member, error) {
	if got, ok := m.reached[name]; ok {
		return got.member, got.err
	}
	found, err := m.members.resolve(m.ctx, name)
	m.reached[name] = reachedMember{found, err}

	return found, err
}

func (r *reconciler) reconcileMembers(ctx context.Context, subject, before client.Object, result *Result, tr *traceRun) (*memberState, error) {
	if !r.binding.members || (!result.applies && len(result.toMembers) == 0) {
		return nil, nil
	}
	holds := controllerutil.ContainsFinalizer(subject, r.memberFinalizer)
	recorded := r.recordedMembers(subject)
	state := &memberState{trace: tr}
	reach := &memberReach{ctx: ctx, members: r.members, reached: map[string]reachedMember{}}

	targeted := targetedMembers(result, reach)
	if len(targeted) > 0 {
		if err := r.setMemberState(ctx, subject, before, slices.Concat(recorded, targeted), 0); err != nil {
			return nil, err
		}
	}

	failed, keep, err := r.applyToMembers(ctx, subject, result, state, reach, tr)
	if err != nil {
		return nil, err
	}

	if !result.prunesMembers() || !holds {
		return state, nil
	}
	swept := r.sweepMembers(ctx, subject, state, reach, slices.Concat(recorded, targeted), failed, keep, tr)
	remaining := remainingMembers(targeted, recorded, swept, state, reach)

	return state, r.setMemberState(ctx, subject, before, remaining, state.problems)
}

func targetedMembers(result *Result, reach *memberReach) []string {
	var targeted []string
	for _, to := range result.toMembers {
		if _, err := reach.resolve(to.member); err == nil && len(to.objs) > 0 {
			targeted = append(targeted, to.member)
		}
	}

	return targeted
}

func (r *reconciler) applyToMembers(ctx context.Context, subject client.Object, result *Result, state *memberState, reach *memberReach, tr *traceRun) (map[string]bool, map[string]map[string]bool, error) {
	failed := map[string]bool{}
	keep := map[string]map[string]bool{}
	for _, to := range result.toMembers {
		m, err := reach.resolve(to.member)
		if err != nil {
			state.fail(to.member, memberReasonOf(err), err)
			failed[to.member] = true

			continue
		}
		applied, err := r.applyIn(ctx, subject, m, to.objs, tr)
		if err != nil {
			state.fail(to.member, memberApplyFailed, err)
			state.errs = append(state.errs, err)
			failed[to.member] = true

			continue
		}
		v, details, err := computeReadyDetail(applied)
		if err != nil {
			return nil, nil, err
		}
		tr.statuses(to.member, details)
		state.add(to.member, len(applied), v)
		if keep[to.member], err = appliedKeys(r.client.Scheme(), applied); err != nil {
			return nil, nil, err
		}
	}

	return failed, keep, nil
}

func appliedKeys(scheme *runtime.Scheme, applied []client.Object) (map[string]bool, error) {
	keys := map[string]bool{}
	for _, obj := range applied {
		key, err := identity(scheme, obj)
		if err != nil {
			return nil, err
		}
		keys[key] = true
	}

	return keys, nil
}

func (r *reconciler) sweepMembers(ctx context.Context, subject client.Object, state *memberState, reach *memberReach, names []string, failed map[string]bool, keep map[string]map[string]bool, tr *traceRun) map[string]bool {
	swept := map[string]bool{}
	for _, name := range slices.Compact(slices.Sorted(slices.Values(names))) {
		if failed[name] {
			continue
		}
		m, err := reach.resolve(name)
		if err != nil {
			continue
		}
		if err := r.sweep(ctx, subject, m, keep[name], tr); err != nil {
			state.fail(name, memberApplyFailed, err)
			state.errs = append(state.errs, err)

			continue
		}
		swept[name] = true
	}

	return swept
}

func remainingMembers(targeted, recorded []string, swept map[string]bool, state *memberState, reach *memberReach) []string {
	remaining := slices.Clone(targeted)
	for _, name := range recorded {
		if swept[name] {
			continue
		}
		remaining = append(remaining, name)
		if _, err := reach.resolve(name); err != nil && !state.has(name) {
			state.fail(name, memberReasonOf(err), err)
		}
	}

	return remaining
}

func (r *reconciler) setMemberState(ctx context.Context, subject, before client.Object, names []string, problems int) error {
	names = slices.Compact(slices.Sorted(slices.Values(names)))
	value := strings.Join(names, ",")
	finalizer := len(names) > 0 || problems > 0
	key := r.members.keys.members
	_, hasNote := subject.GetAnnotations()[key]
	if controllerutil.ContainsFinalizer(subject, r.memberFinalizer) == finalizer && subject.GetAnnotations()[key] == value && hasNote == (value != "") {
		return nil
	}
	patched := subject.DeepCopyObject().(client.Object)
	base := patched.DeepCopyObject().(client.Object)
	apply := func(obj client.Object) {
		if finalizer {
			controllerutil.AddFinalizer(obj, r.memberFinalizer)
		} else {
			controllerutil.RemoveFinalizer(obj, r.memberFinalizer)
		}
		notes := maps.Clone(obj.GetAnnotations())
		if notes == nil {
			notes = map[string]string{}
		}
		if value == "" {
			delete(notes, key)
		} else {
			notes[key] = value
		}
		obj.SetAnnotations(notes)
	}
	apply(patched)
	action := "remove"
	if finalizer {
		action = "add"
	}
	spanCtx, end := startFinalizerSpan(ctx, patched, action)
	err := r.client.Patch(spanCtx, patched, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
	end(err)
	if err != nil {
		return fmt.Errorf("set finalizer %s: %w", r.memberFinalizer, err)
	}
	apply(subject)
	apply(before)
	subject.SetResourceVersion(patched.GetResourceVersion())
	before.SetResourceVersion(patched.GetResourceVersion())

	return nil
}

func (r *reconciler) applyIn(ctx context.Context, subject client.Object, m *member, objs []client.Object, tr *traceRun) ([]client.Object, error) {
	applied := make([]client.Object, 0, len(objs))
	for _, original := range objs {
		obj, err := r.applyToMember(ctx, subject, m, original, tr)
		if err != nil {
			return nil, err
		}
		applied = append(applied, obj)
	}

	return applied, nil
}

func (r *reconciler) applyToMember(ctx context.Context, subject client.Object, m *member, original client.Object, tr *traceRun) (client.Object, error) {
	ctx, cancel := context.WithTimeout(ctx, r.members.timeout)
	defer cancel()
	cl, reader := m.cluster.GetClient(), m.cluster.GetAPIReader()
	obj := original.DeepCopyObject().(client.Object)
	gvk, err := apiutil.GVKForObject(obj, r.client.Scheme())
	if err != nil {
		return nil, err
	}
	if err := r.prepareMemberObject(ctx, subject, m, obj); err != nil {
		return nil, err
	}

	existing := reflect.New(reflect.TypeOf(obj).Elem()).Interface().(client.Object)
	err = reader.Get(ctx, client.ObjectKeyFromObject(obj), existing)
	switch {
	case err == nil && existing.GetLabels()[r.members.keys.uid] != string(subject.GetUID()):
		return nil, fmt.Errorf("member %s: %s %s/%s: %w", m.name, gvk.Kind, obj.GetNamespace(), obj.GetName(), ErrOwnershipConflict)
	case err != nil && !apierrors.IsNotFound(err):
		return nil, fmt.Errorf("member %s: apply %s %s: %w", m.name, gvk.Kind, obj.GetName(), err)
	}

	obj.GetObjectKind().SetGroupVersionKind(gvk)
	obj.SetManagedFields(nil)
	_, end := startObjectSpan(ctx, "apply", obj, attribute.String("member", m.name))
	err = cl.Patch(ctx, obj, serverSideApply, client.FieldOwner(r.fieldManager), client.ForceOwnership)
	end(err)
	if err != nil {
		tr.applyFailed(obj, m.name, err)

		return nil, fmt.Errorf("member %s: apply %s %s: %w", m.name, gvk.Kind, obj.GetName(), err)
	}
	obj.GetObjectKind().SetGroupVersionKind(gvk)
	tr.apply(obj, m.name, "apply")

	return obj, nil
}

func (r *reconciler) prepareMemberObject(ctx context.Context, subject client.Object, m *member, obj client.Object) error {
	var scopeErr error
	scope := func(runtime.Object) (bool, error) {
		namespaced, err := memberNamespaced(ctx, m, m.name, obj)
		scopeErr = err

		return namespaced, err
	}
	subjectNamespaced, err := r.client.IsObjectNamespaced(subject)
	if err != nil {
		return err
	}
	if err := completeMemberObject(obj, subject, subjectNamespaced, scope); err != nil {
		if scopeErr != nil {
			return scopeErr
		}

		return fmt.Errorf("member %s: %w", m.name, err)
	}
	r.members.keys.identify(r.gvk, subject, m.name, obj)

	return nil
}

func (r *reconciler) sweep(ctx context.Context, subject client.Object, m *member, keep map[string]bool, tr *traceRun) error {
	ctx, cancel := context.WithTimeout(ctx, r.members.timeout)
	defer cancel()
	for _, kind := range r.binding.memberKinds {
		if err := r.sweepKind(ctx, subject, m, kind, keep, tr); err != nil {
			return err
		}
	}

	return nil
}

func (r *reconciler) sweepKind(ctx context.Context, subject client.Object, m *member, kind ownedKind, keep map[string]bool, tr *traceRun) error {
	scheme := r.client.Scheme()
	cl, reader := m.cluster.GetClient(), m.cluster.GetAPIReader()
	scopes, err := r.sweepScopes(ctx, m, kind)
	if err != nil {
		return err
	}
	var items []runtime.Object
	for _, scope := range scopes {
		list, err := newList(scheme, kind.new())
		if err != nil {
			return err
		}
		if err := reader.List(ctx, list, r.members.keys.selector(subject, m.name), scope); err != nil {
			return fmt.Errorf("member %s: list %s: %w", m.name, kind.typ.Name(), err)
		}
		listed, err := meta.ExtractList(list)
		if err != nil {
			return err
		}
		items = append(items, listed...)
	}
	for _, item := range items {
		obj, ok := item.(client.Object)
		if !ok {
			continue
		}
		key, err := identity(scheme, obj)
		if err != nil {
			return err
		}
		if keep[key] {
			continue
		}
		_, end := startObjectSpan(ctx, "prune", obj, attribute.String("member", m.name))
		err = client.IgnoreNotFound(cl.Delete(ctx, obj))
		end(err)
		if err != nil {
			return fmt.Errorf("member %s: prune %s: %w", m.name, key, err)
		}
		tr.pruned(obj, m.name, "the handler did not list it")
	}

	return nil
}

func (r *reconciler) sweepScopes(ctx context.Context, m *member, kind ownedKind) ([]client.ListOption, error) {
	if len(r.members.watch) == 0 {
		return []client.ListOption{client.InNamespace("")}, nil
	}
	namespaced, err := memberNamespaced(ctx, m, m.name, kind.new())
	if err != nil {
		return nil, err
	}
	if !namespaced {
		return []client.ListOption{client.InNamespace("")}, nil
	}
	scopes := make([]client.ListOption, len(r.members.watch))
	for i, ns := range r.members.watch {
		scopes[i] = client.InNamespace(ns)
	}

	return scopes, nil
}

func (b *Binding) declaresInMembers(obj client.Object) bool {
	typ := reflect.TypeOf(obj).Elem()

	return slices.ContainsFunc(b.memberKinds, func(k ownedKind) bool { return k.typ == typ })
}

func (r *reconciler) releaseMembers(ctx context.Context, req reconcile.Request, obj client.Object, tr *traceRun) (reconcile.Result, error) {
	if err := r.members.waitSynced(ctx); err != nil {
		return reconcile.Result{}, err
	}
	ctx = withRedactor(ctx)
	redactorOf(ctx).noteObjects(obj)
	var stuck, left []string
	reason := memberUnknown
	for _, name := range r.recordedMembers(obj) {
		m, ok := r.members.get(name)
		if !ok {
			stuck, left = append(stuck, fmt.Sprintf("member %s: %v", name, errMemberUnknown)), append(left, name)

			continue
		}
		if err := m.reachable(ctx); err != nil {
			stuck, left = append(stuck, fmt.Sprintf("member %s: %v", m.name, err)), append(left, name)
			reason = memberUnreachable

			continue
		}
		if err := r.sweep(ctx, obj, m, nil, tr); err != nil {
			return reconcile.Result{}, redactorOf(ctx).error(err)
		}
	}
	if len(stuck) > 0 {
		if err := r.setMemberState(ctx, obj, obj.DeepCopyObject().(client.Object), left, len(stuck)); err != nil {
			return reconcile.Result{}, redactorOf(ctx).error(err)
		}
		before := obj.DeepCopyObject().(client.Object)
		red := redactorOf(ctx)
		state := verdict{metav1.ConditionFalse, reason, strings.Join(stuck, "; ")}
		tr.ready(state, state, false)
		if err := r.writeStatus(ctx, red, before, obj, state); err != nil {
			return reconcile.Result{}, redactorOf(ctx).error(err)
		}

		return reconcile.Result{RequeueAfter: r.limiter().When(req)}, nil
	}
	before := obj.DeepCopyObject().(client.Object)
	if err := r.setMemberState(ctx, obj, before, nil, 0); err != nil {
		return reconcile.Result{}, redactorOf(ctx).error(err)
	}
	r.limiter().Forget(req)
	r.tracker.drop(req.NamespacedName)

	return reconcile.Result{}, nil
}

func (r *Result) memberObjects() []client.Object {
	var out []client.Object
	for _, m := range r.toMembers {
		out = append(out, m.objs...)
	}

	return out
}

func (r *Result) noteMemberDown(state *memberState) {
	down := (state != nil && state.down) || (r.readiness != nil && r.readiness.Reason == memberUnreachable)
	if down {
		r.memberDown, r.retry = true, true
	}
}
