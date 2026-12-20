package operator

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/recorder"
	"sigs.k8s.io/controller-runtime/pkg/source"

	"github.com/capstan-operator/capstan/date"
	"github.com/capstan-operator/capstan/internal/otel"
	"github.com/capstan-operator/capstan/internal/scope"
)

type reconciler struct {
	binding      *Binding
	tracker      *readTracker
	client       client.Client
	cache        client.Reader
	api          client.Reader
	mapper       meta.RESTMapper
	webhook      bool
	fieldManager string
	finalizer    string
	recorder     recorder.EventRecorder
	backoff      workqueue.TypedRateLimiter[reconcile.Request]
	backoffOnce  sync.Once
	misuseOnce   sync.Once

	members         *memberRegistry
	memberFinalizer string
	gvk             schema.GroupVersionKind
}

func watchOrWarm(mgr manager.Manager, c *builder.Builder, tracker *readTracker, obj client.Object, watch bool) (*builder.Builder, error) {
	if watch {
		return c.Watches(obj, handler.EnqueueRequestsFromMapFunc(readersOf(tracker))), nil
	}

	return c, mgr.Add(warmInformer(mgr, obj))
}

func (b *Binding) register(ctx context.Context, mgr manager.Manager, fieldManager, group string, members *memberRegistry) error {
	subject := b.newSubject()
	gvk, err := apiutil.GVKForObject(subject, mgr.GetScheme())
	if err != nil {
		return fmt.Errorf("%T is not registered, call operator.Register: %w", subject, err)
	}

	finalizer, memberFinalizer, err := b.finalizerNames(gvk, group, fieldManager)
	if err != nil {
		return err
	}
	predicates := []predicate.Predicate{ignoreStatusOnlyUpdates()}
	if b.selector != nil || len(b.annotations) > 0 {
		predicates = append(predicates, b.admitted(finalizer, memberFinalizer))
	}

	tracker := newReadTracker()
	c := builder.ControllerManagedBy(mgr).Named(strings.ToLower(gvk.Kind)).For(subject, builder.WithPredicates(predicates...))
	for _, k := range b.owned {
		c = c.Owns(k.new())
	}
	for _, k := range b.reads {
		if c, err = watchOrWarm(mgr, c, tracker, k.new(), k.watch); err != nil {
			return err
		}
	}
	for _, k := range b.kindReads {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(k.gvk)
		if c, err = watchOrWarm(mgr, c, tracker, u, k.watch); err != nil {
			return err
		}
	}

	if b.concurrency > 0 {
		c = c.WithOptions(controller.Options{MaxConcurrentReconciles: b.concurrency})
	}

	fieldManager = cmp.Or(fieldManager, strings.ToLower(gvk.Kind))
	rec := &reconciler{
		binding:      b,
		tracker:      tracker,
		client:       mgr.GetClient(),
		cache:        mgr.GetCache(),
		api:          mgr.GetAPIReader(),
		mapper:       mgr.GetRESTMapper(),
		fieldManager: fieldManager,
		finalizer:    finalizer,
		recorder:     mgr.GetEventRecorder(fieldManager),
	}
	if err := b.checkMemberReads(gvk.Kind); err != nil {
		return err
	}
	if b.members {
		sub, err := b.subscribeMembers(members, gvk, tracker)
		if err != nil {
			return err
		}
		rec.members, rec.memberFinalizer, rec.gvk = members, memberFinalizer, gvk
		c = c.WatchesRawSource(source.Channel(sub.events, rec.memberHandler()))
	}

	if app, ok := scope.Find[*application](ctx); ok {
		c = c.WatchesRawSource(source.Channel(app.subscribeWake(), rec.memberHandler()))
	}

	return c.Complete(rec)
}

func (b *Binding) finalizerNames(gvk schema.GroupVersionKind, group, name string) (string, string, error) {
	prefix, err := finalizerPrefix(gvk, group, name, b.finalize != nil || b.members)
	if err != nil {
		return "", "", err
	}
	var finalizer string
	if b.finalize != nil {
		finalizer = prefix + "/finalizer"
	}

	return finalizer, prefix + "/members", nil
}

func finalizerPrefix(gvk schema.GroupVersionKind, group, name string, needed bool) (string, error) {
	prefix := cmp.Or(gvk.Group, group, name)
	if prefix == "" && needed {
		return "", fmt.Errorf("%s needs a finalizer name: set Options.Group or Options.Name", gvk.Kind)
	}

	return prefix, nil
}

func (b *Binding) kinds() (client.Object, []client.Object, []client.Object, []client.Object) {
	owned := make([]client.Object, len(b.owned))
	for i, k := range b.owned {
		owned[i] = k.new()
	}
	reads := make([]client.Object, len(b.reads))
	var patches []client.Object
	for i, k := range b.reads {
		reads[i] = k.new()
		if k.patch {
			patches = append(patches, k.new())
		}
	}

	return b.newSubject(), owned, reads, patches
}

func (b *Binding) subscribeMembers(members *memberRegistry, gvk schema.GroupVersionKind, tracker *readTracker) (*memberSubscription, error) {
	if members == nil {
		return nil, fmt.Errorf("%s declares Members, but the operator has no member registry", gvk.Kind)
	}
	kinds := make([]memberKind, len(b.memberKinds))
	for i, k := range b.memberKinds {
		kinds[i] = memberKind{typ: k.typ.String(), new: k.new}
	}

	return members.subscribe(gvk.Group, gvk.Kind, kinds, b.memberReadKinds(), tracker)
}

func warmInformer(mgr manager.Manager, obj client.Object) manager.Runnable {
	return manager.RunnableFunc(func(ctx context.Context) error {
		_, err := mgr.GetCache().GetInformer(ctx, obj)

		return err
	})
}

func readersOf(tracker *readTracker) handler.MapFunc {
	return func(_ context.Context, changed client.Object) []reconcile.Request {
		return tracker.readersOf(changed)
	}
}

func newList(scheme *runtime.Scheme, obj client.Object) (client.ObjectList, error) {
	gvk, err := apiutil.GVKForObject(obj, scheme)
	if err != nil {
		return nil, err
	}
	list, err := scheme.New(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
	if err != nil {
		return nil, err
	}
	objs, ok := list.(client.ObjectList)
	if !ok {
		return nil, fmt.Errorf("%T is not a client.ObjectList", list)
	}

	return objs, nil
}

func (r *reconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	ctx = withApplication(ctx)
	gvk := r.gvkOf()
	ctx, span := startReconcileSpan(ctx, gvk, req)
	tr := newTraceRun(ctx, req, gvk)
	var res reconcile.Result
	err := errReconcilePanicked
	defer func() {
		tr.finish(res, err)
		endReconcileSpan(span, res, err)
	}()
	res, err = r.run(ctx, req, tr)

	return res, err
}

func (r *reconciler) gvkOf() schema.GroupVersionKind {
	if r.gvk.Kind != "" {
		return r.gvk
	}
	gvk, err := apiutil.GVKForObject(r.binding.newSubject(), r.client.Scheme())
	if err != nil {
		return schema.GroupVersionKind{Kind: r.binding.subject.Elem().Name()}
	}

	return gvk
}

func (r *reconciler) run(ctx context.Context, req reconcile.Request, tr *traceRun) (reconcile.Result, error) {
	obj := r.binding.newSubject()
	if err := r.client.Get(ctx, req.NamespacedName, obj); err != nil {
		if apierrors.IsNotFound(err) {
			r.tracker.drop(req.NamespacedName)
			r.limiter().Forget(req)
			tr.forget()
		}

		return reconcile.Result{}, client.IgnoreNotFound(err)
	}
	if !r.binding.admits(obj, r.finalizer, r.memberFinalizer) {
		r.tracker.drop(req.NamespacedName)
		r.limiter().Forget(req)
		tr.forget()

		return reconcile.Result{}, nil
	}
	tr.observe(obj)
	noteGeneration(ctx, obj)
	if !obj.GetDeletionTimestamp().IsZero() {
		return r.runDeletion(ctx, req, obj, tr)
	}
	if r.binding.finalize != nil && !controllerutil.ContainsFinalizer(obj, r.finalizer) {
		return reconcile.Result{}, r.addFinalizer(ctx, obj)
	}

	before := obj.DeepCopyObject().(client.Object)

	owned, err := r.listOwned(ctx, obj)
	if err != nil {
		return reconcile.Result{}, err
	}

	if err := r.awaitMembers(ctx); err != nil {
		return reconcile.Result{}, err
	}
	request, reads := r.request(ctx, obj, owned, tr)
	defer reads.finish()
	result := r.binding.reconcile(request, obj)
	if result == nil {
		result = &Result{}
	}
	r.reportMisuse(ctx, result)
	request.redactor.noteObjects(slices.Concat(result.applied, result.detached, result.patched, result.memberObjects())...)
	defer func() { r.recordEvents(ctx, request.redactor, obj, slices.Concat(request.Events(), result.events)) }()
	if err := r.validateResult(request, obj, result); err != nil {
		return reconcile.Result{}, err
	}

	applied, err := r.applyResult(ctx, obj, owned, result, tr)
	if err != nil {
		return reconcile.Result{}, request.redactor.error(err)
	}
	memberState, err := r.reconcileMembers(ctx, obj, before, result, tr)
	if err != nil {
		return reconcile.Result{}, request.redactor.error(err)
	}

	if err := r.writeOutcome(ctx, request, before, obj, result, applied, memberState, tr); err != nil {
		return reconcile.Result{}, request.redactor.error(err)
	}

	result.noteMemberDown(memberState)

	return r.next(req, result, tr), nil
}

func (r *reconciler) awaitMembers(ctx context.Context) error {
	if !r.binding.members {
		return nil
	}

	return r.members.waitSynced(ctx)
}

func (r *reconciler) validateResult(request *Request, obj client.Object, result *Result) error {
	if result.err == nil {
		result.err = request.firstErr()
	}
	if result.err != nil {
		return request.redactor.error(result.err)
	}
	if err := result.Complete(obj, r.client.IsObjectNamespaced); err != nil {
		return err
	}

	return r.checkMembers(result)
}

func (r *reconciler) runDeletion(ctx context.Context, req reconcile.Request, obj client.Object, tr *traceRun) (reconcile.Result, error) {
	if r.holdsMembers(obj) {
		tr.phase(PhaseRelease)

		return r.releaseMembers(ctx, req, obj, tr)
	}
	if r.binding.finalize == nil {
		r.tracker.drop(req.NamespacedName)
		r.limiter().Forget(req)
		tr.forget()

		return reconcile.Result{}, nil
	}
	tr.phase(PhaseFinalize)

	return r.runFinalizer(ctx, req, obj, tr)
}

func (r *reconciler) addFinalizer(ctx context.Context, obj client.Object) error {
	before := obj.DeepCopyObject().(client.Object)
	controllerutil.AddFinalizer(obj, r.finalizer)
	spanCtx, end := startFinalizerSpan(ctx, obj, "add")
	err := r.client.Patch(spanCtx, obj, client.MergeFrom(before))
	end(err)
	if err != nil {
		return fmt.Errorf("add finalizer %s: %w", r.finalizer, err)
	}

	return nil
}

type appliedObjects struct {
	applied  []client.Object
	detached []client.Object
}

func (a appliedObjects) all() []client.Object {
	return slices.Concat(a.applied, a.detached)
}

func (r *reconciler) applyResult(ctx context.Context, obj client.Object, owned []client.Object, result *Result, tr *traceRun) (appliedObjects, error) {
	applied, err := r.apply(ctx, obj, result.applied, true, tr)
	if err != nil {
		return appliedObjects{}, err
	}
	detached, err := r.apply(ctx, obj, result.detached, false, tr)
	if err != nil {
		return appliedObjects{}, err
	}
	patched, err := r.patch(ctx, obj, result.patched, tr)
	if err != nil {
		return appliedObjects{}, err
	}
	if err := r.remove(ctx, result.deleted, tr); err != nil {
		return appliedObjects{}, err
	}
	if result.Pruning() {
		if err := r.prune(ctx, owned, slices.Concat(applied, detached, patched), tr); err != nil {
			return appliedObjects{}, err
		}
	}

	return appliedObjects{applied: applied, detached: detached}, nil
}

func (r *reconciler) writeOutcome(ctx context.Context, request *Request, before, obj client.Object, result *Result, objects appliedObjects, memberState *memberState, tr *traceRun) error {
	if result.changesReady() {
		state, details, err := computeReadyDetail(objects.all())
		if err != nil {
			return err
		}
		tr.statuses("", details)
		state = memberState.combine(state, len(objects.all()))
		final := state.withOverride(result.readiness)
		tr.ready(state, final, result.readiness != nil)
		if err := r.writeStatus(ctx, request.redactor, before, obj, final); err != nil {
			return err
		}
	} else if err := r.patchStatus(ctx, request.redactor, before, obj); err != nil {
		return err
	}

	if memberState != nil {
		return errors.Join(memberState.errs...)
	}

	return nil
}

func (r *reconciler) request(ctx context.Context, subject client.Object, owned []client.Object, tr *traceRun) (*Request, *readRun) {
	reads := r.tracker.begin(client.ObjectKeyFromObject(subject))
	request := newRequest(ctx, subject, owned...)
	request.trace = tr
	tr.attach(request.redactor, r.binding)
	request.execDenied = !r.binding.execs
	request.logsDenied = !r.binding.logs
	if r.members != nil {
		request.members = r.members.names
		request.openMember = func(name string) *MemberReader { return r.openMember(request, reads, name) }
	}
	request.read = r.reader(reads)
	request.listBy = r.indexReader(reads)
	request.get = r.getter(reads)
	request.getKind = r.kindGetter(reads)
	request.listKind = r.kindLister(reads)

	return request, reads
}

func (r *reconciler) next(req reconcile.Request, result *Result, tr *traceRun) reconcile.Result {
	notReady := result.memberDown || (result.readiness != nil && result.readiness.Status != metav1.ConditionTrue)
	switch {
	case result.requeueAfter > 0:
		tr.cause(result.requeueAfter, NextRequeueAfter)

		return reconcile.Result{RequeueAfter: result.requeueAfter}
	case notReady && (result.retry || r.binding.every > 0):
		after := r.limiter().When(req)
		tr.cause(after, NextBackoff)

		return reconcile.Result{RequeueAfter: after}
	}

	r.limiter().Forget(req)
	if r.binding.every == 0 {
		return reconcile.Result{}
	}
	tr.cause(r.binding.every, NextEvery)

	return reconcile.Result{RequeueAfter: r.binding.every}
}

func (r *reconciler) limiter() workqueue.TypedRateLimiter[reconcile.Request] {
	r.backoffOnce.Do(func() {
		r.backoff = workqueue.DefaultTypedControllerRateLimiter[reconcile.Request]()
	})

	return r.backoff
}

func (r *reconciler) runFinalizer(ctx context.Context, req reconcile.Request, obj client.Object, tr *traceRun) (reconcile.Result, error) {
	if !controllerutil.ContainsFinalizer(obj, r.finalizer) {
		r.limiter().Forget(req)

		return reconcile.Result{}, nil
	}

	before := obj.DeepCopyObject().(client.Object)
	owned, err := r.listOwned(ctx, obj)
	if err != nil {
		return reconcile.Result{}, err
	}

	if err := r.awaitMembers(ctx); err != nil {
		return reconcile.Result{}, err
	}
	request, reads := r.request(ctx, obj, owned, tr)
	defer reads.finish()
	result := r.binding.finalize(request, obj)
	if result == nil {
		result = &Result{}
	}
	if result.misuse == "" && len(slices.Concat(result.applied, result.detached, result.patched, result.memberObjects())) > 0 {
		result.misuse = "Finalize ignores Apply, Patch and To: return Delete and Release"
	}
	r.reportMisuse(ctx, result)
	request.redactor.noteObjects(slices.Concat(result.applied, result.detached, result.patched)...)
	r.recordEvents(ctx, request.redactor, obj, slices.Concat(request.Events(), result.events))
	if result.err == nil {
		result.err = request.firstErr()
	}
	if result.err != nil {
		return reconcile.Result{}, request.redactor.error(result.err)
	}
	if err := result.Complete(obj, r.client.IsObjectNamespaced); err != nil {
		return reconcile.Result{}, err
	}
	if err := r.remove(ctx, result.deleted, tr); err != nil {
		return reconcile.Result{}, err
	}

	if result.released {
		patchBase := obj.DeepCopyObject().(client.Object)
		controllerutil.RemoveFinalizer(obj, r.finalizer)
		spanCtx, end := startFinalizerSpan(ctx, obj, "remove")
		err := r.client.Patch(spanCtx, obj, client.MergeFrom(patchBase))
		end(err)
		if err != nil {
			return reconcile.Result{}, fmt.Errorf("remove finalizer %s: %w", r.finalizer, err)
		}
		r.limiter().Forget(req)

		return reconcile.Result{}, nil
	}

	if result.readiness != nil {
		final := verdict{}.withOverride(result.readiness)
		tr.ready(verdict{}, final, false)
		if err := r.writeStatus(ctx, request.redactor, before, obj, final); err != nil {
			return reconcile.Result{}, err
		}
	} else if err := r.patchStatus(ctx, request.redactor, before, obj); err != nil {
		return reconcile.Result{}, err
	}

	return r.next(req, result, tr), nil
}

func (r *reconciler) recordEvents(ctx context.Context, red *redactor, obj client.Object, evs []Event) {
	if r.recorder == nil {
		return
	}
	for _, ev := range evs {
		_, end := otel.Start(ctx, "event "+ev.Reason, attribute.String("reason", ev.Reason), attribute.String("type", string(ev.Type)))
		r.recorder.Eventf(obj, nil, string(ev.Type), ev.Reason, ev.Reason, "%s", red.apply(ev.Message))
		end(nil)
	}
}

func (r *reconciler) listOwned(ctx context.Context, subject client.Object) ([]client.Object, error) {
	scheme := r.client.Scheme()
	var out []client.Object
	for _, kind := range r.binding.owned {
		objs, err := newList(scheme, kind.new())
		if err != nil {
			return nil, err
		}
		if err := r.listTraced(ctx, kind.new(), objs, client.InNamespace(subject.GetNamespace())); err != nil {
			return nil, err
		}
		items, err := meta.ExtractList(objs)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if o, ok := item.(client.Object); ok && metav1.IsControlledBy(o, subject) {
				out = append(out, o)
			}
		}
	}

	return out, nil
}

func (r *reconciler) reader(reads *readRun) readFunc {
	return func(ctx context.Context, sample client.Object, selector map[string]string, namespace string) ([]client.Object, error) {
		if !r.binding.declares(sample) {
			if r.webhook {
				return nil, fmt.Errorf("%T is not declared on the webhook, add Reads", sample)
			}

			return nil, fmt.Errorf("%T is not declared on the controller, add Reads or Watches", sample)
		}

		return r.listFromCache(ctx, reads, sample, namespace, client.MatchingLabels(selector))
	}
}

func (r *reconciler) listFromCache(ctx context.Context, reads *readRun, sample client.Object, namespace string, match client.ListOption) ([]client.Object, error) {
	list, err := newList(r.client.Scheme(), sample)
	if err != nil {
		return nil, err
	}
	opts := []client.ListOption{match}
	if namespace != "" {
		namespaced, err := r.client.IsObjectNamespaced(sample)
		if err != nil {
			return nil, err
		}
		if namespaced {
			opts = append(opts, client.InNamespace(namespace))
		}
	}
	if r.binding.watches(sample) {
		reads.list(sample, namespace)
	}
	if err := r.listTraced(ctx, sample, list, opts...); err != nil {
		return nil, err
	}
	items, err := meta.ExtractList(list)
	if err != nil {
		return nil, err
	}

	out := make([]client.Object, 0, len(items))
	for _, item := range items {
		if o, ok := item.(client.Object); ok {
			out = append(out, o)
		}
	}

	return out, nil
}

func (r *reconciler) listTraced(ctx context.Context, sample client.Object, list client.ObjectList, opts ...client.ListOption) (err error) {
	ctx, end := startKindSpan(ctx, "list", kindName(sample), listNamespace(opts), "")
	defer func() { end(err) }()

	return r.client.List(ctx, list, opts...)
}

func listNamespace(opts []client.ListOption) string {
	var o client.ListOptions
	o.ApplyOptions(opts)

	return o.Namespace
}

func (r *reconciler) indexReader(reads *readRun) listByFunc {
	return func(ctx context.Context, sample client.Object, index, value, namespace string) ([]client.Object, error) {
		if !r.binding.indexed(sample, index) {
			return nil, undeclaredIndex(sample, index)
		}

		return r.listFromCache(ctx, reads, sample, namespace, client.MatchingFields{index: value})
	}
}

func (r *reconciler) getter(reads *readRun) getFunc {
	return func(ctx context.Context, sample client.Object, name, namespace string) (client.Object, error) {
		if err := r.checkDeclared(sample); err != nil {
			return nil, err
		}
		key, err := r.keyOf(sample, name, namespace)
		if err != nil {
			return nil, err
		}
		if r.binding.watches(sample) {
			reads.get(sample, key.Namespace, name)
		}
		ctx, end := startKindSpan(ctx, "get", kindName(sample), key.Namespace, name)
		err = r.client.Get(ctx, key, sample)
		if r.webhook && r.api != nil && apierrors.IsNotFound(err) {
			err = r.api.Get(ctx, key, sample)
		}
		end(client.IgnoreNotFound(err))
		if err != nil {
			if apierrors.IsNotFound(err) {
				return nil, nil
			}

			return nil, fmt.Errorf("get %T %s: %w", sample, name, err)
		}

		return sample, nil
	}
}

func (r *reconciler) checkDeclared(sample client.Object) error {
	if r.binding.declares(sample) {
		return nil
	}
	if r.webhook {
		return fmt.Errorf("%T is not declared on the webhook, add Reads", sample)
	}

	return fmt.Errorf("%T is not declared on the controller, add Reads, Watches or Owns", sample)
}

func (r *reconciler) keyOf(sample client.Object, name, namespace string) (client.ObjectKey, error) {
	key := client.ObjectKey{Name: name}
	if namespace == "" {
		return key, nil
	}
	namespaced, err := r.client.IsObjectNamespaced(sample)
	if err != nil {
		return key, fmt.Errorf("scope of %T: %w", sample, err)
	}
	if namespaced {
		key.Namespace = namespace
	}

	return key, nil
}

func (b *Binding) patches(obj client.Object) bool {
	typ := reflect.TypeOf(obj).Elem()
	for _, k := range b.reads {
		if k.typ == typ && k.patch {
			return true
		}
	}

	return false
}

func (b *Binding) watches(obj client.Object) bool {
	typ := reflect.TypeOf(obj).Elem()
	for _, k := range b.reads {
		if k.typ == typ && k.watch {
			return true
		}
	}

	return false
}

func (b *Binding) declares(obj client.Object) bool {
	typ := reflect.TypeOf(obj).Elem()
	for _, k := range b.owned {
		if k.typ == typ {
			return true
		}
	}
	for _, k := range b.reads {
		if k.typ == typ {
			return true
		}
	}

	return false
}

func (r *reconciler) prune(ctx context.Context, owned, applied []client.Object, tr *traceRun) error {
	scheme := r.client.Scheme()
	keep := map[string]bool{}
	for _, obj := range applied {
		key, err := identity(scheme, obj)
		if err != nil {
			return err
		}
		keep[key] = true
	}

	for _, obj := range owned {
		key, err := identity(scheme, obj)
		if err != nil {
			return err
		}
		if keep[key] {
			continue
		}
		if err := r.deleteTraced(ctx, "prune", obj); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("prune %s: %w", key, err)
		}
		tr.pruned(obj, "", "the handler did not list it")
	}

	return nil
}

func (r *reconciler) deleteTraced(ctx context.Context, verb string, obj client.Object) (err error) {
	ctx, end := startObjectSpan(ctx, verb, obj)
	defer func() { end(client.IgnoreNotFound(err)) }()

	return r.client.Delete(ctx, obj)
}

func identity(scheme *runtime.Scheme, obj client.Object) (string, error) {
	gvk, err := apiutil.GVKForObject(obj, scheme)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("%s %s/%s", gvk.GroupKind(), obj.GetNamespace(), obj.GetName()), nil
}

func (r *reconciler) apply(ctx context.Context, subject client.Object, objs []client.Object, owned bool, tr *traceRun) ([]client.Object, error) {
	scheme := r.client.Scheme()
	applied := make([]client.Object, 0, len(objs))
	for _, original := range objs {
		obj := original.DeepCopyObject().(client.Object)
		gvk, err := apiutil.GVKForObject(obj, scheme)
		if err != nil {
			return nil, err
		}
		obj.GetObjectKind().SetGroupVersionKind(gvk)
		obj.SetManagedFields(nil)
		if err := r.applyOne(ctx, subject, obj, gvk, owned, tr); err != nil {
			return nil, err
		}
		applied = append(applied, obj)
	}

	return applied, nil
}

func (r *reconciler) applyOne(ctx context.Context, subject, obj client.Object, gvk schema.GroupVersionKind, owned bool, tr *traceRun) (err error) {
	ctx, end := startObjectSpan(ctx, "apply", obj, attribute.String("mode", applyMode(owned)))
	defer func() { end(err) }()
	if owned {
		existing := reflect.New(reflect.TypeOf(obj).Elem()).Interface().(client.Object)
		existing.GetObjectKind().SetGroupVersionKind(gvk)
		err = r.client.Get(ctx, client.ObjectKeyFromObject(obj), existing)
		if err == nil && !metav1.IsControlledBy(existing, subject) {
			return fmt.Errorf("%s %s/%s: %w", gvk.Kind, obj.GetNamespace(), obj.GetName(), ErrOwnershipConflict)
		}
		if err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("apply %s %s: %w", gvk.Kind, obj.GetName(), err)
		}
		if err := controllerutil.SetControllerReference(subject, obj, r.client.Scheme()); err != nil {
			return err
		}
	}
	if err := r.client.Patch(ctx, obj, serverSideApply, client.FieldOwner(r.fieldManager), client.ForceOwnership); err != nil {
		tr.applyFailed(obj, "", err)

		return fmt.Errorf("apply %s %s: %w", gvk.Kind, obj.GetName(), err)
	}
	obj.GetObjectKind().SetGroupVersionKind(gvk)
	tr.apply(obj, "", applyMode(owned))

	return nil
}

func (r *reconciler) patch(ctx context.Context, subject client.Object, objs []client.Object, tr *traceRun) ([]client.Object, error) {
	scheme := r.client.Scheme()
	patched := make([]client.Object, 0, len(objs))
	for _, original := range objs {
		obj := original.DeepCopyObject().(client.Object)
		gvk, err := apiutil.GVKForObject(obj, scheme)
		if err != nil {
			return nil, err
		}
		if !r.binding.patches(obj) {
			return nil, fmt.Errorf("patch %s %s: %T is not declared on the binding, add Patches", gvk.Kind, obj.GetName(), obj)
		}
		found, err := r.patchOne(ctx, subject, obj, gvk, tr)
		if err != nil {
			return nil, err
		}
		if found {
			patched = append(patched, obj)
		}
	}

	return patched, nil
}

func (r *reconciler) patchOne(ctx context.Context, subject, obj client.Object, gvk schema.GroupVersionKind, tr *traceRun) (found bool, err error) {
	ctx, end := startObjectSpan(ctx, "patch", obj)
	defer func() { end(err) }()
	existing := reflect.New(reflect.TypeOf(obj).Elem()).Interface().(client.Object)
	existing.GetObjectKind().SetGroupVersionKind(gvk)
	if err := r.liveReader().Get(ctx, client.ObjectKeyFromObject(obj), existing); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}

		return false, fmt.Errorf("patch %s %s: %w", gvk.Kind, obj.GetName(), err)
	}
	obj.GetObjectKind().SetGroupVersionKind(gvk)
	obj.SetManagedFields(nil)
	obj.SetResourceVersion(existing.GetResourceVersion())
	if err := r.client.Patch(ctx, obj, serverSideApply, client.FieldOwner(subjectFieldManager(r.fieldManager, subject)), client.ForceOwnership); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		tr.applyFailed(obj, "", err)

		return false, fmt.Errorf("patch %s %s: %w", gvk.Kind, obj.GetName(), err)
	}
	tr.apply(obj, "", "patch")

	return true, nil
}

func (r *reconciler) liveReader() client.Reader {
	if r.api != nil {
		return r.api
	}

	return r.client
}

const maxFieldManagerLength = 128

func subjectFieldManager(base string, subject client.Object) string {
	manager := base + "/" + subject.GetNamespace() + "/" + subject.GetName()
	if len(manager) <= maxFieldManagerLength {
		return manager
	}
	sum := sha256.Sum256([]byte(manager))
	suffix := "/" + hex.EncodeToString(sum[:8])

	return manager[:maxFieldManagerLength-len(suffix)] + suffix
}

func applyMode(owned bool) string {
	if owned {
		return "apply"
	}

	return "detached"
}

func (r *reconciler) remove(ctx context.Context, objs []client.Object, tr *traceRun) error {
	for _, obj := range objs {
		if err := r.deleteTraced(ctx, "delete", obj); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("delete %T %s: %w", obj, obj.GetName(), err)
		}
		tr.pruned(obj, "", "the handler asked for the delete")
	}

	return nil
}

func (r *reconciler) patchStatus(ctx context.Context, red *redactor, before, subject client.Object) error {
	setSelector(subject)
	redactConditions(red, subject)
	if equality.Semantic.DeepEqual(statusOf(before), statusOf(subject)) {
		return nil
	}
	if err := r.patchSubjectStatus(ctx, before, subject); err != nil {
		return fmt.Errorf("patch status of %s: %w", subject.GetName(), err)
	}

	return nil
}

func (r *reconciler) patchSubjectStatus(ctx context.Context, before, subject client.Object) (err error) {
	ctx, end := startObjectSpan(ctx, "status", subject)
	defer func() { end(err) }()
	if err := r.client.Status().Patch(ctx, subject, client.MergeFrom(before)); err != nil {
		return err
	}
	awaitResourceVersion(ctx, r.client, subject, cacheWait, cacheWaitStep)

	return nil
}

func (r *reconciler) writeStatus(ctx context.Context, red *redactor, before, subject client.Object, state verdict) error {
	setObservedGeneration(subject)
	setSelector(subject)
	if conditions := ConditionsOf(subject); conditions != nil {
		meta.SetStatusCondition(conditions, metav1.Condition{
			Type:               readyType,
			Status:             state.status,
			Reason:             state.reason,
			Message:            state.message,
			ObservedGeneration: subject.GetGeneration(),
			LastTransitionTime: metav1.NewTime(date.Now(ctx)),
		})
	}
	redactConditions(red, subject)
	if equality.Semantic.DeepEqual(statusOf(before), statusOf(subject)) {
		return nil
	}

	return r.patchSubjectStatus(ctx, before, subject)
}

const (
	cacheWait     = 2 * time.Second
	cacheWaitStep = 5 * time.Millisecond
)

func (b *Binding) admits(obj client.Object, finalizers ...string) bool {
	if b.matches(obj) {
		return true
	}
	if obj.GetDeletionTimestamp().IsZero() {
		return false
	}

	return slices.ContainsFunc(finalizers, func(f string) bool { return f != "" && controllerutil.ContainsFinalizer(obj, f) })
}

func (b *Binding) admitted(finalizers ...string) predicate.Predicate {
	return predicate.Funcs{
		CreateFunc:  func(e event.CreateEvent) bool { return b.admits(e.Object, finalizers...) },
		UpdateFunc:  func(e event.UpdateEvent) bool { return b.admits(e.ObjectNew, finalizers...) },
		GenericFunc: func(e event.GenericEvent) bool { return b.admits(e.Object, finalizers...) },
	}
}

func ignoreStatusOnlyUpdates() predicate.Predicate {
	return predicate.Funcs{UpdateFunc: func(e event.UpdateEvent) bool {
		if e.ObjectOld == nil || e.ObjectNew == nil {
			return true
		}
		oldObj, newObj := e.ObjectOld, e.ObjectNew

		return oldObj.GetGeneration() == 0 && newObj.GetGeneration() == 0 ||
			oldObj.GetGeneration() != newObj.GetGeneration() ||
			!equality.Semantic.DeepEqual(oldObj.GetLabels(), newObj.GetLabels()) ||
			!equality.Semantic.DeepEqual(oldObj.GetAnnotations(), newObj.GetAnnotations()) ||
			!slices.Equal(oldObj.GetFinalizers(), newObj.GetFinalizers()) ||
			!equality.Semantic.DeepEqual(oldObj.GetDeletionTimestamp(), newObj.GetDeletionTimestamp())
	}}
}

func awaitResourceVersion(ctx context.Context, reader client.Reader, written client.Object, timeout, step time.Duration) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(step)
	defer ticker.Stop()
	for {
		seen := written.DeepCopyObject().(client.Object)
		if err := reader.Get(ctx, client.ObjectKeyFromObject(written), seen); err == nil && resourceVersionAtLeast(seen.GetResourceVersion(), written.GetResourceVersion()) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			return
		case <-ticker.C:
		}
	}
}

func resourceVersionAtLeast(got, want string) bool {
	g, gerr := strconv.ParseUint(got, 10, 64)
	w, werr := strconv.ParseUint(want, 10, 64)
	if gerr != nil || werr != nil {
		return got == want
	}

	return g >= w
}

func setObservedGeneration(obj client.Object) {
	v := reflect.ValueOf(obj)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return
	}
	status := v.Elem().FieldByName("Status")
	if status.Kind() != reflect.Struct {
		return
	}
	field := status.FieldByName("ObservedGeneration")
	if !field.IsValid() || !field.CanSet() || field.Kind() != reflect.Int64 {
		return
	}
	field.SetInt(obj.GetGeneration())
}

func setSelector(obj client.Object) {
	v := reflect.ValueOf(obj)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return
	}
	spec, status := v.Elem().FieldByName("Spec"), v.Elem().FieldByName("Status")
	if spec.Kind() != reflect.Struct || status.Kind() != reflect.Struct {
		return
	}
	selector := status.FieldByName("Selector")
	if !spec.FieldByName("Replicas").IsValid() || !status.FieldByName("Replicas").IsValid() ||
		!selector.IsValid() || !selector.CanSet() || selector.Kind() != reflect.String {
		return
	}
	selector.SetString(labels.SelectorFromSet(Labels(obj)).String())
}

func observedGenerationOf(obj client.Object) int64 {
	v := reflect.ValueOf(obj)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return 0
	}
	status := v.Elem().FieldByName("Status")
	if status.Kind() != reflect.Struct {
		return 0
	}
	field := status.FieldByName("ObservedGeneration")
	if !field.IsValid() || field.Kind() != reflect.Int64 {
		return 0
	}

	return field.Int()
}

func statusOf(obj client.Object) any {
	v := reflect.ValueOf(obj)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return nil
	}
	status := v.Elem().FieldByName("Status")
	if !status.IsValid() {
		return nil
	}

	return status.Interface()
}

// ConditionsOf returns a pointer to Status.Conditions of obj, or nil when obj has no such field.
func ConditionsOf(obj client.Object) *[]metav1.Condition {
	return conditionsOf(obj)
}

func conditionsOf(obj any) *[]metav1.Condition {
	v := reflect.ValueOf(obj)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return nil
	}
	status := v.Elem().FieldByName("Status")
	if status.Kind() != reflect.Struct {
		return nil
	}
	field := status.FieldByName("Conditions")
	if !field.IsValid() || !field.CanAddr() {
		return nil
	}
	conditions, _ := field.Addr().Interface().(*[]metav1.Condition)

	return conditions
}

func redactConditions(red *redactor, subject client.Object) {
	conditions := conditionsOf(subject)
	if conditions == nil {
		return
	}
	for i := range *conditions {
		(*conditions)[i].Message = red.apply((*conditions)[i].Message)
	}
}

func (r *reconciler) holdsMembers(obj client.Object) bool {
	if !r.binding.members || !controllerutil.ContainsFinalizer(obj, r.memberFinalizer) {
		return false
	}

	return r.binding.finalize == nil || !controllerutil.ContainsFinalizer(obj, r.finalizer)
}
