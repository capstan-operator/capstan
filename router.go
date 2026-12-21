package operator

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Router lists the controllers of an operator.
type Router struct {
	bindings    *[]*Binding
	webhooks    *[]*Webhook
	concurrency int
}

func newRouter(cfg *Config) *Router {
	return &Router{bindings: new([]*Binding), webhooks: new([]*Webhook), concurrency: cfg.Controllers.Concurrency}
}

func routerOf(opts Options) *Router {
	if opts.built != nil {
		return opts.built.routerOf()
	}
	cfg := newConfig(opts, ReadEnv())
	router := newRouter(cfg)
	if opts.Controllers != nil {
		opts.Controllers(router, cfg)
	}

	return router
}

func bindingsOf(opts Options) []*Binding {
	return *routerOf(opts).bindings
}

// Reconcile adds a controller for the kind that fn takes as its second argument.
func (c *Router) Reconcile[T client.Object](fn func(*Request, T) *Result) *Binding {
	b := &Binding{
		subject:     reflect.TypeFor[T](),
		reconcile:   func(r *Request, subject client.Object) *Result { return fn(r, subject.(T)) },
		concurrency: c.concurrency,
	}
	*c.bindings = append(*c.bindings, b)

	return b
}

// Concurrency returns a router whose controllers reconcile n objects at once unless they say otherwise.
func (c *Router) Concurrency(n int) *Router {
	return &Router{bindings: c.bindings, webhooks: c.webhooks, concurrency: n}
}

// Group runs fn with the router, to share settings among controllers.
func (c *Router) Group(fn func(*Router)) { fn(c) }

type ownedKind struct {
	typ reflect.Type
	new func() client.Object
}

type readKind struct {
	ownedKind
	watch bool
	patch bool
}

// Binding ties a reconcile function to the kind it reconciles.
type Binding struct {
	subject     reflect.Type
	reconcile   func(*Request, client.Object) *Result
	finalize    func(*Request, client.Object) *Result
	owned       []ownedKind
	reads       []readKind
	concurrency int
	every       time.Duration
	execs       bool
	logs        bool
	kindReads   []kindRead
	allKinds    bool
	members     bool
	memberKinds []ownedKind

	selector    labels.Selector
	annotations map[string]string
	indexes     []indexKind

	memberReads     []readKind
	memberKindReads []kindRead
	memberLogs      bool
}

type kindRead struct {
	gvk     schema.GroupVersionKind
	watch   bool
	cluster bool
}

func (b *Binding) newSubject() client.Object {
	return reflect.New(b.subject.Elem()).Interface().(client.Object)
}

// Owns declares that the reconcile applies objects of kind U. A change runs the reconcile again.
func (b *Binding) Owns[U any, PU interface {
	*U
	client.Object
}]() *Binding {
	b.owned = append(b.owned, ownedKind{typ: reflect.TypeFor[U](), new: func() client.Object { return PU(new(U)) }})

	return b
}

// Reads declares that the reconcile reads objects of kind U that it does not own. A change does not run it again.
func (b *Binding) Reads[U any, PU interface {
	*U
	client.Object
}]() *Binding {
	return b.read(reflect.TypeFor[U](), func() client.Object { return PU(new(U)) }, false, false)
}

// Patches is Reads, and the reconcile can patch existing objects of kind U with Result.Patch.
func (b *Binding) Patches[U any, PU interface {
	*U
	client.Object
}]() *Binding {
	return b.read(reflect.TypeFor[U](), func() client.Object { return PU(new(U)) }, false, true)
}

// Watches is Reads, and a change to an object of kind U reconciles again the subjects that read it with Get, Require or Exists last time.
// A subject that listed kind U with List reconciles again on any change of that kind in the namespace it listed.
func (b *Binding) Watches[U any, PU interface {
	*U
	client.Object
}]() *Binding {
	return b.read(reflect.TypeFor[U](), func() client.Object { return PU(new(U)) }, true, false)
}

// Index adds a field index named name on the cache for kind U, with the values fn returns for each object.
// Request.ListBy finds objects by one of these values. It is Reads for U.
// Two controllers can declare the same name for the same kind only with the same function.
func (b *Binding) Index[U any, PU interface {
	*U
	client.Object
}](name string, fn func(PU) []string) *Binding {
	b.indexes = append(b.indexes, indexKind{
		typ:     reflect.TypeFor[U](),
		name:    name,
		fn:      reflect.ValueOf(fn).Pointer(),
		new:     func() client.Object { return PU(new(U)) },
		extract: func(o client.Object) []string { return fn(o.(PU)) },
	})

	return b.read(reflect.TypeFor[U](), func() client.Object { return PU(new(U)) }, false, false)
}

func (b *Binding) read(typ reflect.Type, newObject func() client.Object, watch, patch bool) *Binding {
	b.reads = withRead(b.reads, typ, newObject, watch, patch)

	return b
}

func withRead(reads []readKind, typ reflect.Type, newObject func() client.Object, watch, patch bool) []readKind {
	for i, k := range reads {
		if k.typ == typ {
			reads[i].watch = k.watch || watch
			reads[i].patch = k.patch || patch

			return reads
		}
	}

	return append(reads, readKind{ownedKind{typ: typ, new: newObject}, watch, patch})
}

// Matching limits the controller to subjects whose labels match the selector, in Kubernetes label selector syntax such as "env=prod,tier!=db".
// A subject that stops matching is no longer reconciled. One that carries the finalizer of the controller is still finalized when it is deleted.
// A selector that does not parse panics with the selector in the message.
func (b *Binding) Matching(selector string) *Binding {
	parsed, err := labels.Parse(selector)
	if err != nil {
		panic(fmt.Sprintf("operator: Matching selector %q is not valid: %v", selector, err))
	}
	b.selector = parsed

	return b
}

// MatchingAnnotations limits the controller to subjects that carry every annotation of want.
// An empty value matches any value of the key. It combines with Matching: a subject must match both.
func (b *Binding) MatchingAnnotations(want map[string]string) *Binding {
	b.annotations = maps.Clone(want)

	return b
}

func (b *Binding) matches(obj client.Object) bool {
	if b.selector != nil && !b.selector.Matches(labels.Set(obj.GetLabels())) {
		return false
	}
	annotations := obj.GetAnnotations()
	for key, value := range b.annotations {
		got, ok := annotations[key]
		if !ok || value != "" && got != value {
			return false
		}
	}

	return true
}

// Finalize sets the handler that runs while the subject is being deleted. It takes the kind of the controller.
func (b *Binding) Finalize[T client.Object](fn func(*Request, T) *Result) *Binding {
	if typ := reflect.TypeFor[T](); typ != b.subject {
		panic(fmt.Sprintf("operator: Finalize takes %s, the controller reconciles %s", typ, b.subject))
	}
	b.finalize = func(r *Request, subject client.Object) *Result { return fn(r, subject.(T)) }

	return b
}

// Execs declares that the reconcile runs commands in pods with Request.Exec. Build gives the operator the pods/exec permission.
func (b *Binding) Execs() *Binding {
	b.execs = true

	return b
}

// ReadsLogs declares that the reconcile reads pod logs with Request.Logs. Build gives the operator the pods/log permission.
func (b *Binding) ReadsLogs() *Binding {
	b.logs = true

	return b
}

// ReadsKind declares that the reconcile reads objects of these kinds with Request.GetKind and Request.ListKind, without a Go type.
// The kinds are cached as unstructured objects. A change does not run the reconcile again.
func (b *Binding) ReadsKind(gvks ...schema.GroupVersionKind) *Binding {
	return b.readKinds(gvks, false)
}

// WatchesKind is ReadsKind, and a change to an object of these kinds reconciles again the subjects that read it last time.
func (b *Binding) WatchesKind(gvks ...schema.GroupVersionKind) *Binding {
	return b.readKinds(gvks, true)
}

// ReadsAllKinds declares that the reconcile reads objects of any kind with Request.GetKind and Request.ListKind.
// Build gives the operator read access to every resource in every group.
// The reads go to the API server without a cache, and a change never runs the reconcile again.
func (b *Binding) ReadsAllKinds() *Binding {
	b.allKinds = true

	return b
}

// ReadsClusterKind is ReadsKind for cluster-scoped kinds the scheme does not know. Build puts the read permission in the ClusterRole.
func (b *Binding) ReadsClusterKind(gvks ...schema.GroupVersionKind) *Binding {
	b.kindReads = withKindReads(b.kindReads, gvks, false, true)

	return b
}

// WatchesClusterKind is WatchesKind for cluster-scoped kinds the scheme does not know.
func (b *Binding) WatchesClusterKind(gvks ...schema.GroupVersionKind) *Binding {
	b.kindReads = withKindReads(b.kindReads, gvks, true, true)

	return b
}

func (b *Binding) readKinds(gvks []schema.GroupVersionKind, watch bool) *Binding {
	b.kindReads = withKindReads(b.kindReads, gvks, watch, false)

	return b
}

func withKindReads(reads []kindRead, gvks []schema.GroupVersionKind, watch, cluster bool) []kindRead {
	for _, gvk := range gvks {
		if i := slices.IndexFunc(reads, func(k kindRead) bool { return k.gvk == gvk }); i >= 0 {
			reads[i].watch = reads[i].watch || watch
			reads[i].cluster = reads[i].cluster || cluster

			continue
		}
		reads = append(reads, kindRead{gvk: gvk, watch: watch, cluster: cluster})
	}

	return reads
}

func (b *Binding) kindRead(gvk schema.GroupVersionKind) (kindRead, bool) {
	for _, k := range b.kindReads {
		if k.gvk == gvk {
			return k, true
		}
	}

	return kindRead{}, false
}

// Members declares that the reconcile applies objects into member clusters with Result.To.
// The operator reads the kubeconfig of each member from a Secret in its own namespace.
// Build gives the operator read access to Secrets in that namespace and writes the role a member needs.
func (b *Binding) Members() *Binding {
	b.members = true

	return b
}

// OwnsInMembers declares that the reconcile applies objects of kind U into members with Result.To.
// A change to such an object in a member runs the reconcile again.
func (b *Binding) OwnsInMembers[U any, PU interface {
	*U
	client.Object
}]() *Binding {
	b.memberKinds = append(b.memberKinds, ownedKind{typ: reflect.TypeFor[U](), new: func() client.Object { return PU(new(U)) }})

	return b
}

// ReadsInMembers declares that the reconcile reads objects of kind U in members with Request.Member. A change does not run it again.
// Each member caches every object of kind U, whoever made it. Build adds get, list and watch on U to the member role.
func (b *Binding) ReadsInMembers[U any, PU interface {
	*U
	client.Object
}]() *Binding {
	b.memberReads = withRead(b.memberReads, reflect.TypeFor[U](), func() client.Object { return PU(new(U)) }, false, false)

	return b
}

// WatchesInMembers is ReadsInMembers, and a change to an object of kind U in a member reconciles again the subjects that read it last time.
func (b *Binding) WatchesInMembers[U any, PU interface {
	*U
	client.Object
}]() *Binding {
	b.memberReads = withRead(b.memberReads, reflect.TypeFor[U](), func() client.Object { return PU(new(U)) }, true, false)

	return b
}

// ReadsKindInMembers declares that the reconcile reads objects of these kinds in members with GetKind and ListKind of Request.Member, without a Go type.
// A change does not run the reconcile again.
func (b *Binding) ReadsKindInMembers(gvks ...schema.GroupVersionKind) *Binding {
	b.memberKindReads = withKindReads(b.memberKindReads, gvks, false, false)

	return b
}

// WatchesKindInMembers is ReadsKindInMembers, and a change to an object of these kinds in a member reconciles again the subjects that read it last time.
func (b *Binding) WatchesKindInMembers(gvks ...schema.GroupVersionKind) *Binding {
	b.memberKindReads = withKindReads(b.memberKindReads, gvks, true, false)

	return b
}

// ReadsLogsInMembers declares that the reconcile reads pod logs in members with Logs of Request.Member. Build adds get on pods/log to the member role.
func (b *Binding) ReadsLogsInMembers() *Binding {
	b.memberLogs = true

	return b
}

// Concurrency sets how many objects the controller reconciles at once.
func (b *Binding) Concurrency(n int) *Binding {
	b.concurrency = n

	return b
}

// Every runs the reconcile again d after each run, for kinds whose truth lives outside the cluster.
// A result with RequeueAfter wins for its object, and a NotReady result retries with backoff instead.
func (b *Binding) Every(d time.Duration) *Binding {
	b.every = d

	return b
}

// Subject is the kind the controller reconciles.
func (b *Binding) Subject() reflect.Type { return b.subject.Elem() }

// OwnedKinds lists the kinds declared with Owns.
func (b *Binding) OwnedKinds() []reflect.Type {
	kinds := make([]reflect.Type, len(b.owned))
	for i, k := range b.owned {
		kinds[i] = k.typ
	}

	return kinds
}

// ReadKinds lists the kinds declared with Reads, Patches or Watches.
func (b *Binding) ReadKinds() []reflect.Type {
	kinds := make([]reflect.Type, len(b.reads))
	for i, k := range b.reads {
		kinds[i] = k.typ
	}

	return kinds
}
