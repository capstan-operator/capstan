package operator

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"
	toolscache "k8s.io/client-go/tools/cache"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

const (
	memberKubeconfigKey = "kubeconfig"
	memberTimeout       = 10 * time.Second
	memberWakeBuffer    = 1024
	memberRetryFloor    = 500 * time.Millisecond
	memberRetryCeiling  = 30 * time.Second
)

var errMemberConnecting = errors.New("the connection to the member is being set up")

type memberKeys struct {
	member    string
	uid       string
	group     string
	kind      string
	namespace string
	name      string
	members   string
}

func memberKeysOf(prefix string) memberKeys {
	return memberKeys{
		member:    prefix + "/member",
		uid:       prefix + "/subject-uid",
		group:     prefix + "/subject-group",
		kind:      prefix + "/subject-kind",
		namespace: prefix + "/subject-namespace",
		name:      prefix + "/subject-name",
		members:   prefix + "/members",
	}
}

func (k memberKeys) identify(gvk schema.GroupVersionKind, subject client.Object, member string, obj client.Object) {
	lbls := obj.GetLabels()
	if lbls == nil {
		lbls = map[string]string{}
	}
	lbls[k.uid] = string(subject.GetUID())
	lbls[k.member] = member
	obj.SetLabels(lbls)

	notes := obj.GetAnnotations()
	if notes == nil {
		notes = map[string]string{}
	}
	notes[k.group] = gvk.Group
	notes[k.kind] = gvk.Kind
	notes[k.namespace] = subject.GetNamespace()
	notes[k.name] = subject.GetName()
	obj.SetAnnotations(notes)
}

func (k memberKeys) selector(subject client.Object, member string) client.MatchingLabels {
	return client.MatchingLabels{k.uid: string(subject.GetUID()), k.member: member}
}

type member struct {
	name      string
	secret    string
	version   string
	cluster   cluster.Cluster
	discovery discovery.ServerVersionInterface
	logs      LogReader
	cancel    context.CancelFunc
	ctx       context.Context
	catching  atomic.Bool
	err       error
}

type memberAttempt struct {
	name    string
	secret  string
	version string
}

type memberKind struct {
	typ string
	gvk schema.GroupVersionKind
	new func() client.Object
}

type memberRead struct {
	memberKind
	watch bool
}

type memberSubscription struct {
	group   string
	kind    string
	kinds   []memberKind
	reads   []memberRead
	tracker *readTracker
	events  chan event.TypedGenericEvent[client.Object]
}

type memberRegistry struct {
	namespace string
	keys      memberKeys
	hub       *rest.Config
	scheme    *runtime.Scheme
	secrets   cache.Cache
	watch     []string
	insecure  bool
	subs      []*memberSubscription
	timeout   time.Duration

	mu       sync.RWMutex
	members  map[string]*member
	attempts map[string]*memberAttempt
	settling bool
	initial  sync.WaitGroup
	synced   chan struct{}
	ctx      context.Context
}

func newMemberRegistry(hub *rest.Config, scheme *runtime.Scheme, namespace, prefix string) *memberRegistry {
	return &memberRegistry{
		namespace: namespace,
		keys:      memberKeysOf(prefix),
		hub:       hub,
		scheme:    scheme,
		timeout:   memberTimeout,
		members:   map[string]*member{},
		attempts:  map[string]*memberAttempt{},
		settling:  true,
		synced:    make(chan struct{}),
	}
}

func (r *memberRegistry) subscribe(group, kind string, kinds []memberKind, reads []memberRead, tracker *readTracker) (*memberSubscription, error) {
	sub := &memberSubscription{
		group:   group,
		kind:    kind,
		kinds:   slices.Clone(kinds),
		reads:   slices.Clone(reads),
		tracker: tracker,
		events:  make(chan event.TypedGenericEvent[client.Object], memberWakeBuffer),
	}
	for i := range sub.kinds {
		gvk, err := apiutil.GVKForObject(sub.kinds[i].new(), r.scheme)
		if err != nil {
			return nil, fmt.Errorf("member kind %s: %w", sub.kinds[i].typ, err)
		}
		sub.kinds[i].gvk = gvk
	}
	for i := range sub.reads {
		gvk, err := apiutil.GVKForObject(sub.reads[i].new(), r.scheme)
		if err != nil {
			return nil, fmt.Errorf("member read %s: %w", sub.reads[i].typ, err)
		}
		sub.reads[i].gvk = gvk
	}
	r.subs = append(r.subs, sub)

	return sub, nil
}

func (r *memberRegistry) Start(ctx context.Context) error {
	r.ctx = ctx
	secrets, err := cache.New(r.hub, cache.Options{
		Scheme:            r.scheme,
		DefaultNamespaces: map[string]cache.Config{r.namespace: {}},
		ByObject: map[client.Object]cache.ByObject{
			&corev1.Secret{}: {Label: labels.NewSelector().Add(mustRequirement(r.keys.member, selection.Exists))},
		},
	})
	if err != nil {
		return err
	}
	r.secrets = secrets
	go func() { _ = secrets.Start(ctx) }()

	informer, err := secrets.GetInformer(ctx, &corev1.Secret{})
	if err != nil {
		return fmt.Errorf("watch the member secrets in %s: %w", r.namespace, err)
	}
	registration, err := informer.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
		AddFunc:    func(obj any) { r.upsert(obj) },
		UpdateFunc: func(_, obj any) { r.upsert(obj) },
		DeleteFunc: func(obj any) { r.remove(obj) },
	})
	if err != nil {
		return err
	}
	if !toolscache.WaitForCacheSync(ctx.Done(), registration.HasSynced) {
		return ctx.Err()
	}
	r.mu.Lock()
	r.settling = false
	r.mu.Unlock()
	r.initial.Wait()
	close(r.synced)
	go r.watchHealth(ctx)

	<-ctx.Done()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range r.members {
		m.stop()
	}

	return nil
}

func (r *memberRegistry) NeedLeaderElection() bool { return true }

func mustRequirement(key string, op selection.Operator, values ...string) labels.Requirement {
	req, err := labels.NewRequirement(key, op, values)
	if err != nil {
		panic(err)
	}

	return *req
}

func (r *memberRegistry) waitSynced(ctx context.Context) error {
	select {
	case <-r.synced:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *memberRegistry) names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Sorted(maps.Keys(r.members))
}

func (r *memberRegistry) get(name string) (*member, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	m, ok := r.members[name]

	return m, ok
}

func memberNameOf(secret *corev1.Secret, key string) string {
	if v := secret.Labels[key]; v != "" {
		return v
	}

	return secret.Name
}

func memberSecretOf(obj any) (*corev1.Secret, bool) {
	if tomb, ok := obj.(toolscache.DeletedFinalStateUnknown); ok {
		obj = tomb.Obj
	}
	secret, ok := obj.(*corev1.Secret)

	return secret, ok
}

func (r *memberRegistry) upsert(obj any) {
	secret, ok := memberSecretOf(obj)
	if !ok {
		return
	}
	name := memberNameOf(secret, r.keys.member)

	r.mu.Lock()
	displaced := map[string]bool{}
	for other, m := range r.members {
		if other != name && m.secret == secret.Name {
			m.stop()
			delete(r.members, other)
			delete(r.attempts, other)
			displaced[other] = true
		}
	}
	r.dropAttempts(secret.Name, name)
	old := r.members[name]
	pending := r.attempts[name]
	if holder := heldBy(old, pending, secret.Name); holder != "" {
		r.mu.Unlock()
		r.relinquish(displaced, secret.Name)
		slog.ErrorContext(r.ctx, "a second Secret carries the label of a member that another Secret serves, it is ignored", "member", name, "secret", secret.Name, "serving", holder)

		return
	}
	if (old != nil && old.secret == secret.Name && old.version == secret.ResourceVersion) || (pending != nil && pending.secret == secret.Name && pending.version == secret.ResourceVersion) {
		r.mu.Unlock()
		r.relinquish(displaced, secret.Name)

		return
	}
	keep := old != nil && old.err == nil
	if old != nil && !keep {
		old.stop()
	}
	if !keep {
		r.members[name] = &member{name: name, secret: secret.Name, version: secret.ResourceVersion, err: errMemberConnecting}
	}
	att := &memberAttempt{name: name, secret: secret.Name, version: secret.ResourceVersion}
	r.attempts[name] = att
	tracked := r.settling
	if tracked {
		r.initial.Add(1)
	}
	r.mu.Unlock()

	r.relinquish(displaced, secret.Name)
	go r.establish(secret, att, keep, tracked)
}

func heldBy(old *member, pending *memberAttempt, secret string) string {
	if old != nil && old.secret != secret {
		return old.secret
	}
	if pending != nil && pending.secret != secret {
		return pending.secret
	}

	return ""
}

func (r *memberRegistry) dropAttempts(secret, except string) {
	for name, att := range r.attempts {
		if att.secret == secret && name != except {
			delete(r.attempts, name)
		}
	}
}

func (r *memberRegistry) relinquish(displaced map[string]bool, gone string) {
	if len(displaced) == 0 {
		return
	}
	r.fallBack(displaced, gone)
	r.resyncAll()
}

func (r *memberRegistry) establish(secret *corev1.Secret, att *memberAttempt, keep, tracked bool) {
	settle := sync.OnceFunc(func() {
		if tracked {
			r.initial.Done()
		}
	})
	defer settle()

	delay := memberRetryFloor
	for r.attemptOnce(secret, att, &keep, settle) {
		select {
		case <-time.After(delay):
		case <-r.ctx.Done():
			return
		}
		delay = min(delay*2, memberRetryCeiling)
	}
}

func (r *memberRegistry) attemptOnce(secret *corev1.Secret, att *memberAttempt, keep *bool, settle func()) bool {
	defer settle()
	built, retry := r.connect(att.name, secret)
	if built.err != nil && *keep && (retry || r.servedBy(att.name) != secret.Name) {
		slog.ErrorContext(r.ctx, "connect to an edited member, the previous connection keeps serving", "member", att.name, "error", built.err)

		return r.current(att) && retry
	}
	if !r.publish(att, built) {
		return false
	}
	*keep = false
	if built.err == nil {
		r.noteConnected(built)
	}
	r.resyncAll()

	return built.err != nil && retry
}

func (r *memberRegistry) servedBy(name string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if m := r.members[name]; m != nil {
		return m.secret
	}

	return ""
}

func (r *memberRegistry) current(att *memberAttempt) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.attempts[att.name] == att
}

func (r *memberRegistry) publish(att *memberAttempt, built *member) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.attempts[att.name] != att {
		built.stop()

		return false
	}
	if old := r.members[att.name]; old != nil {
		old.stop()
	}
	r.members[att.name] = built

	return true
}

func (r *memberRegistry) remove(obj any) {
	secret, ok := memberSecretOf(obj)
	if !ok {
		return
	}

	removed := map[string]bool{}
	r.mu.Lock()
	for name, m := range r.members {
		if m.secret == secret.Name {
			m.stop()
			delete(r.members, name)
			delete(r.attempts, name)
			removed[name] = true
		}
	}
	r.dropAttempts(secret.Name, "")
	r.mu.Unlock()

	r.fallBack(removed, secret.Name)
	r.resyncAll()
}

func (r *memberRegistry) fallBack(names map[string]bool, gone string) {
	if len(names) == 0 {
		return
	}
	var list corev1.SecretList
	if err := r.secrets.List(r.ctx, &list, client.InNamespace(r.namespace), client.HasLabels{r.keys.member}); err != nil {
		slog.ErrorContext(r.ctx, "list the member secrets", "error", err)

		return
	}
	for i := range list.Items {
		other := &list.Items[i]
		if other.Name != gone && names[memberNameOf(other, r.keys.member)] {
			r.upsert(other)
		}
	}
}

func (r *memberRegistry) resyncAll() {
	for _, sub := range r.subs {
		select {
		case sub.events <- event.TypedGenericEvent[client.Object]{Object: &metav1.PartialObjectMetadata{}}:
		case <-r.ctx.Done():
		}
	}
}

func (r *memberRegistry) connect(name string, secret *corev1.Secret) (*member, bool) {
	m := &member{name: name, secret: secret.Name, version: secret.ResourceVersion}
	raw, err := clientcmd.Load(secret.Data[memberKubeconfigKey])
	if err != nil {
		m.err = fmt.Errorf("read the %s key of Secret %s: %w", memberKubeconfigKey, secret.Name, err)

		return m, false
	}
	if err := rejectUnsafeMemberConfig(raw, r.insecure); err != nil {
		m.err = fmt.Errorf("the %s key of Secret %s: %w", memberKubeconfigKey, secret.Name, err)

		return m, false
	}
	cfg, err := clientcmd.NewDefaultClientConfig(*raw, nil).ClientConfig()
	if err != nil {
		m.err = fmt.Errorf("read the %s key of Secret %s: %w", memberKubeconfigKey, secret.Name, err)

		return m, false
	}
	bounded := rest.CopyConfig(cfg)
	bounded.Timeout = r.timeout
	probe, err := discovery.NewDiscoveryClientForConfig(bounded)
	if err != nil {
		m.err = err

		return m, false
	}
	logs, err := NewPodLogReader(bounded)
	if err != nil {
		m.err = err

		return m, false
	}
	if _, err := probe.ServerVersion(); err != nil {
		m.err = err

		return m, true
	}
	cl, err := cluster.New(cfg, func(o *cluster.Options) {
		o.Scheme = r.scheme
		o.MapperProvider = func(_ *rest.Config, _ *http.Client) (meta.RESTMapper, error) {
			httpClient, err := rest.HTTPClientFor(bounded)
			if err != nil {
				return nil, err
			}

			return apiutil.NewDynamicRESTMapper(bounded, httpClient)
		}
		o.Cache = cache.Options{ByObject: r.byObject()}
		if len(r.watch) > 0 {
			o.Cache.DefaultNamespaces = map[string]cache.Config{}
			for _, ns := range r.watch {
				o.Cache.DefaultNamespaces[ns] = cache.Config{}
			}
		}
	})
	if err != nil {
		m.err = err

		return m, true
	}
	ctx, cancel := context.WithCancel(r.ctx)
	m.cluster, m.discovery, m.logs, m.cancel, m.ctx = cl, probe, logs, cancel, ctx
	go func() { _ = cl.Start(ctx) }()
	go r.engage(ctx, m)

	return m, false
}

func (r *memberRegistry) byObject() map[client.Object]cache.ByObject {
	byObject := map[client.Object]cache.ByObject{}
	existing := labels.NewSelector().Add(mustRequirement(r.keys.uid, selection.Exists))
	for _, p := range r.plans() {
		if p.filtered() {
			byObject[p.new()] = cache.ByObject{Label: existing}
		}
	}

	return byObject
}

const insecureField = "insecure-skip-tls-verify (set AllowInsecureMembers on Options to allow it)"

func rejectUnsafeMemberConfig(raw *clientcmdapi.Config, insecure bool) error {
	rejected := map[string]bool{}
	for _, user := range raw.AuthInfos {
		rejected["exec"] = rejected["exec"] || user.Exec != nil
		rejected["auth-provider"] = rejected["auth-provider"] || user.AuthProvider != nil
		rejected["tokenFile"] = rejected["tokenFile"] || user.TokenFile != ""
		rejected["client-certificate"] = rejected["client-certificate"] || user.ClientCertificate != ""
		rejected["client-key"] = rejected["client-key"] || user.ClientKey != ""
	}
	for _, cluster := range raw.Clusters {
		rejected["certificate-authority"] = rejected["certificate-authority"] || cluster.CertificateAuthority != ""
		rejected[insecureField] = rejected[insecureField] || (cluster.InsecureSkipTLSVerify && !insecure)
	}
	for _, field := range slices.Sorted(maps.Keys(rejected)) {
		if rejected[field] {
			return fmt.Errorf("%s is not allowed, only inline credentials are accepted", field)
		}
	}

	return nil
}

type memberPlan struct {
	memberKind
	unstructured bool
	read         bool
	owners       []*memberSubscription
	readers      []*memberSubscription
}

func (p *memberPlan) filtered() bool { return len(p.owners) > 0 && !p.read }

func (r *memberRegistry) plans() []*memberPlan {
	var out []*memberPlan
	planOf := func(kind memberKind) *memberPlan {
		_, bare := kind.new().(*unstructured.Unstructured)
		if i := slices.IndexFunc(out, func(p *memberPlan) bool { return p.gvk == kind.gvk && p.unstructured == bare }); i >= 0 {
			return out[i]
		}
		out = append(out, &memberPlan{memberKind: kind, unstructured: bare})

		return out[len(out)-1]
	}
	for _, sub := range r.subs {
		for _, read := range sub.reads {
			p := planOf(read.memberKind)
			p.read = true
			owned := !p.unstructured && slices.ContainsFunc(sub.kinds, func(k memberKind) bool { return k.gvk == read.gvk })
			if read.watch && !owned {
				p.readers = append(p.readers, sub)
			}
		}
		for _, kind := range sub.kinds {
			p := planOf(kind)
			p.owners = append(p.owners, sub)
		}
	}
	for _, p := range out {
		p.read = slices.ContainsFunc(out, func(q *memberPlan) bool { return q.gvk == p.gvk && q.read })
	}

	return out
}

func (r *memberRegistry) engage(ctx context.Context, m *member) {
	for _, p := range r.plans() {
		var wake func(any)
		if len(p.owners)+len(p.readers) > 0 {
			wake = func(obj any) {
				for _, sub := range p.owners {
					r.wake(ctx, sub, obj)
					r.wakeReaders(ctx, m.name, sub, obj)
				}
				for _, sub := range p.readers {
					r.wakeReaders(ctx, m.name, sub, obj)
				}
			}
		}
		go r.engageKind(ctx, m, p.typ, p.new(), wake)
	}
}

func (r *memberRegistry) engageKind(ctx context.Context, m *member, typ string, obj client.Object, wake func(any)) {
	delay := memberRetryFloor
	informer, err := m.cluster.GetCache().GetInformer(ctx, obj, cache.BlockUntilSynced(false))
	for err != nil {
		if ctx.Err() != nil {
			return
		}
		slog.ErrorContext(ctx, "watch a kind in a member", "member", m.name, "kind", typ, "error", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, memberRetryCeiling)
		informer, err = m.cluster.GetCache().GetInformer(ctx, obj, cache.BlockUntilSynced(false))
	}
	go reportUnsynced(ctx, m.name, typ, informer)
	if wake == nil {
		return
	}
	_, err = informer.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
		AddFunc:    wake,
		UpdateFunc: func(_, obj any) { wake(obj) },
		DeleteFunc: wake,
	})
	if err != nil {
		slog.ErrorContext(ctx, "watch a kind in a member", "member", m.name, "kind", typ, "error", err)
	}
}

func reportUnsynced(ctx context.Context, member, kind string, informer cache.Informer) {
	waitCtx, cancel := context.WithTimeout(ctx, memberTimeout)
	defer cancel()
	if toolscache.WaitForCacheSync(waitCtx.Done(), informer.HasSynced) || ctx.Err() != nil {
		return
	}
	slog.ErrorContext(ctx, "a kind did not sync in a member, check the member role", "member", member, "kind", kind)
}

func (r *memberRegistry) wake(ctx context.Context, sub *memberSubscription, obj any) {
	if tomb, ok := obj.(toolscache.DeletedFinalStateUnknown); ok {
		obj = tomb.Obj
	}
	o, ok := obj.(metav1.Object)
	if !ok {
		return
	}
	notes := o.GetAnnotations()
	if notes[r.keys.group] != sub.group || notes[r.keys.kind] != sub.kind || notes[r.keys.name] == "" {
		return
	}
	subject := &metav1.PartialObjectMetadata{Namespace: notes[r.keys.namespace], Name: notes[r.keys.name]}
	select {
	case sub.events <- event.TypedGenericEvent[client.Object]{Object: subject}:
	case <-ctx.Done():
	}
}

func (r *memberRegistry) wakeReaders(ctx context.Context, member string, sub *memberSubscription, obj any) {
	if tomb, ok := obj.(toolscache.DeletedFinalStateUnknown); ok {
		obj = tomb.Obj
	}
	o, ok := obj.(client.Object)
	if !ok {
		return
	}
	for _, req := range sub.tracker.readersIn(member, o) {
		subject := &metav1.PartialObjectMetadata{Namespace: req.Namespace, Name: req.Name}
		select {
		case sub.events <- event.TypedGenericEvent[client.Object]{Object: subject}:
		case <-ctx.Done():
			return
		}
	}
}

func (m *member) stop() {
	if m.cancel != nil {
		m.cancel()
	}
}

func (m *member) reachable(ctx context.Context) error {
	if err := m.answers(ctx); err != nil {
		return err
	}
	if m.catching.Load() {
		return errMemberCatchingUp
	}

	return nil
}

func (m *member) answers(ctx context.Context) error {
	if m.err != nil {
		return m.err
	}

	return withinMember(ctx, func() error {
		_, err := m.discovery.ServerVersion()

		return err
	})
}

var errMemberCatchingUp = errors.New("the member cache is catching up with its API server")

var errMemberUnknown = errors.New("no Secret holds the kubeconfig of this member")

func (r *memberRegistry) resolve(ctx context.Context, name string) (*member, error) {
	m, ok := r.get(name)
	if !ok {
		return nil, errMemberUnknown
	}
	if err := m.reachable(ctx); err != nil {
		return nil, err
	}

	return m, nil
}

func memberPrefixOf(opts Options) string { return cmp.Or(opts.Group, opts.Name) }

func usesMembers(router *Router) bool {
	return slices.ContainsFunc(*router.bindings, func(b *Binding) bool { return b.members })
}

func memberRegistryOf(mgr manager.Manager, opts Options, router *Router) (*memberRegistry, error) {
	if !usesMembers(router) {
		return nil, nil
	}
	registry := newMemberRegistry(mgr.GetConfig(), mgr.GetScheme(), identityOf(opts).namespace, memberPrefixOf(opts))
	registry.insecure = opts.AllowInsecureMembers
	if !hasClusterScopedSubject(opts) {
		registry.watch = watchNamespaces(opts)
	}

	return registry, mgr.Add(registry)
}

// NewMemberSecret returns the Secret that registers a member cluster with the operator.
// Create it in the namespace of the operator. The kubeconfig must authenticate with credentials that carry the member role that build writes.
func NewMemberSecret(opts Options, namespace, name string, kubeconfig []byte) *corev1.Secret {
	return &corev1.Secret{
		Name:      "member-" + name,
		Namespace: namespace,
		Labels:    map[string]string{memberKeysOf(memberPrefixOf(opts)).member: name},
		Data:      map[string][]byte{memberKubeconfigKey: kubeconfig},
	}
}
