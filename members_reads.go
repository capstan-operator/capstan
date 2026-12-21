package operator

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"slices"
	"sync"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// MemberReader reads from one member cluster with the reads of Request.
// The controller must declare what it reads with ReadsInMembers, WatchesInMembers, OwnsInMembers, ReadsKindInMembers, WatchesKindInMembers and ReadsLogsInMembers.
type MemberReader struct {
	name       string
	parent     *Request
	sub        *Request
	logsDenied bool
	logSource  logSource
	owned      ownedFunc
}

type ownedFunc func(ctx context.Context, sample client.Object) ([]client.Object, error)

// Member returns the reader of the member cluster with that name.
// A member with no Secret, or one that does not answer, makes each read fail with an error that writes Ready=False with the reason MemberUnknown or MemberUnreachable.
func (r *Request) Member(name string) *MemberReader {
	r.memberMu.Lock()
	defer r.memberMu.Unlock()
	if m, ok := r.memberReaders[name]; ok {
		return m
	}
	cause := errors.New("Member needs Members() on the controller")
	if r.webhook {
		cause = errors.New("Member is not available in a webhook")
	}
	m := failedMemberReader(r, name, cause)
	if r.openMember != nil {
		m = r.openMember(name)
	}
	r.keepMember(name, m)

	return m
}

func (r *Request) keepMember(name string, m *MemberReader) {
	if r.memberReaders == nil {
		r.memberReaders = map[string]*MemberReader{}
	}
	r.memberReaders[name] = m
}

// ReadingIn sets the objects that Request.Member(member) can see, for a request built by hand.
func (r *Request) ReadingIn(member string, objs ...client.Object) *Request {
	sub := &Request{ctx: r.ctx, subject: r.subject, redactor: r.redactor}
	sub.Reading(objs...)
	m := &MemberReader{name: member, parent: r, sub: sub, logSource: fakeMemberLogs(member), owned: fakeMemberOwned(sub)}
	r.memberMu.Lock()
	defer r.memberMu.Unlock()
	r.keepMember(member, m)

	return r
}

func fakeMemberOwned(sub *Request) ownedFunc {
	return func(ctx context.Context, sample client.Object) ([]client.Object, error) {
		return sub.read(ctx, sample, nil, "")
	}
}

func fakeMemberLogs(member string) logSource {
	return func(app *application) (LogReader, error) {
		if fake := app.memberLogReader(member); fake != nil {
			return fake, nil
		}

		return nil, fmt.Errorf("member %s: Logs has no cluster connection, run the request in a cluster or fake it with WithMemberLogs", member)
	}
}

func failedMemberReader(parent *Request, name string, cause error) *MemberReader {
	err := fmt.Errorf("member %s: %w", name, cause)
	sub := &Request{ctx: parent.ctx, subject: parent.subject, redactor: parent.redactor}
	sub.read = func(context.Context, client.Object, map[string]string, string) ([]client.Object, error) {
		return nil, err
	}
	sub.get = func(context.Context, client.Object, string, string) (client.Object, error) { return nil, err }
	sub.getKind = func(context.Context, schema.GroupVersionKind, string, string) (*unstructured.Unstructured, error) {
		return nil, err
	}
	sub.listKind = func(context.Context, schema.GroupVersionKind, map[string]string, string) ([]unstructured.Unstructured, error) {
		return nil, err
	}

	return &MemberReader{
		name:      name,
		parent:    parent,
		sub:       sub,
		logSource: func(*application) (LogReader, error) { return nil, err },
		owned:     func(context.Context, client.Object) ([]client.Object, error) { return nil, err },
	}
}

// Name returns the name of the member.
func (m *MemberReader) Name() string { return m.name }

// List is Request.List in the member.
func (m *MemberReader) List[U any, PU interface {
	*U
	client.Object
}](selector map[string]string, opts ...ReadOption) ([]*U, error) {
	return m.sub.List[U, PU](selector, opts...)
}

// Get is Request.Get in the member.
func (m *MemberReader) Get[U any, PU interface {
	*U
	client.Object
}](name string, opts ...ReadOption) (*U, error) {
	return m.sub.Get[U, PU](name, opts...)
}

// Require is Request.Require in the member. The message of a missing object names the member.
func (m *MemberReader) Require[U any, PU interface {
	*U
	client.Object
}](name string, opts ...ReadOption) (*U, error) {
	obj, err := m.sub.getVia[U, PU](name, "Require", opts...)
	if err != nil {
		return nil, err
	}
	if obj == nil {
		kind := reflect.TypeFor[U]().Name()

		return nil, NotReadyError(kind+"Missing", "member %s: %s %s does not exist", m.name, kind, name)
	}

	return obj, nil
}

// Exists is Request.Exists in the member.
func (m *MemberReader) Exists[U any, PU interface {
	*U
	client.Object
}](name string, opts ...ReadOption) bool {
	obj, err := m.sub.getVia[U, PU](name, "Exists", opts...)
	if err != nil {
		m.parent.noteErr(err)
	}

	return obj != nil
}

// GetKind is Request.GetKind in the member.
func (m *MemberReader) GetKind(gvk schema.GroupVersionKind, name string, opts ...ReadOption) (*unstructured.Unstructured, error) {
	return m.sub.GetKind(gvk, name, opts...)
}

// ListKind is Request.ListKind in the member.
func (m *MemberReader) ListKind(gvk schema.GroupVersionKind, selector map[string]string, opts ...ReadOption) ([]unstructured.Unstructured, error) {
	return m.sub.ListKind(gvk, selector, opts...)
}

// Owned is Request.Owned in the member: the first object of kind U that the subject applied into the member, or nil when there is none.
// U must be declared on the controller with OwnsInMembers.
func (m *MemberReader) Owned[U any, PU interface {
	*U
	client.Object
}]() (*U, error) {
	objs, err := m.owned(m.parent.ctx, PU(new(U)))
	if err != nil {
		return nil, err
	}
	for _, o := range objs {
		if u, ok := any(o).(*U); ok {
			m.parent.redactor.noteObjects(o)

			return u, nil
		}
	}

	return nil, nil
}

// Logs is Request.Logs in the member.
func (m *MemberReader) Logs(pod string, opts ...LogOption) (string, error) {
	if m.logsDenied {
		return "", fmt.Errorf("member %s: Logs needs ReadsLogsInMembers() on the controller", m.name)
	}

	return m.sub.readLogs(pod, opts, m.logSource)
}

func (b *Binding) checkMemberReads(kind string) error {
	if !b.members && (len(b.memberReads) > 0 || len(b.memberKindReads) > 0 || b.memberLogs) {
		return fmt.Errorf("%s declares reads in members, add Members", kind)
	}

	return nil
}

func (b *Binding) memberReadKinds() []memberRead {
	out := make([]memberRead, 0, len(b.memberReads)+len(b.memberKindReads))
	for _, k := range b.memberReads {
		out = append(out, memberRead{memberKind{typ: k.typ.String(), new: k.new}, k.watch})
	}
	for _, k := range b.memberKindReads {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(k.gvk)
		out = append(out, memberRead{memberKind{typ: k.gvk.String(), new: func() client.Object { return u.DeepCopy() }}, k.watch})
	}

	return out
}

func (b *Binding) readsInMembers(obj client.Object) bool {
	typ := kindOf(obj)

	return slices.ContainsFunc(b.memberReads, func(k readKind) bool { return k.typ == typ })
}

func (b *Binding) watchesInMembers(obj client.Object) bool {
	typ := kindOf(obj)

	return slices.ContainsFunc(b.memberReads, func(k readKind) bool { return k.typ == typ && k.watch })
}

func (b *Binding) memberKindRead(gvk schema.GroupVersionKind) (kindRead, bool) {
	for _, k := range b.memberKindReads {
		if k.gvk == gvk {
			return k, true
		}
	}

	return kindRead{}, false
}

func memberReasonOf(err error) string {
	if errors.Is(err, errMemberUnknown) {
		return memberUnknown
	}

	return memberUnreachable
}

func (r *reconciler) openMember(request *Request, reads *readRun, name string) *MemberReader {
	resolve := sync.OnceValues(func() (*member, error) {
		if r.members == nil {
			return nil, NotReadyError(memberUnknown, "member %s: %v", name, errors.New("the controller does not declare Members"))
		}
		ctx, cancel := context.WithTimeout(request.ctx, memberTimeout)
		defer cancel()
		m, err := r.members.resolve(ctx, name)
		if err != nil {
			return nil, NotReadyError(memberReasonOf(err), "member %s: %v", name, err).Wrap(err)
		}

		return m, nil
	})
	scoped := reads.in(name)
	sub := &Request{ctx: request.ctx, subject: request.subject, redactor: request.redactor, trace: request.trace.in(name)}
	sub.read = r.memberReader(name, scoped, resolve)
	sub.get = r.memberGetter(name, scoped, resolve)
	sub.getKind = r.memberKindGetter(name, scoped, resolve)
	sub.listKind = r.memberKindLister(name, scoped, resolve)

	return &MemberReader{
		name:       name,
		parent:     request,
		sub:        sub,
		logsDenied: !r.binding.memberLogs,
		owned:      r.memberOwned(request.subject, name, resolve),
		logSource: func(app *application) (LogReader, error) {
			m, err := resolve()
			if err != nil {
				return nil, err
			}
			if fake := app.memberLogReader(name); fake != nil {
				return fake, nil
			}

			return boundedLogs{m.logs}, nil
		},
	}
}

type boundedLogs struct{ LogReader }

func (b boundedLogs) Logs(ctx context.Context, namespace, pod string, opts LogOptions) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, memberTimeout)
	defer cancel()

	return b.LogReader.Logs(ctx, namespace, pod, opts)
}

func inMember(ctx context.Context, resolve func() (*member, error), fn func(ctx context.Context, m *member) error) error {
	m, err := resolve()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, memberTimeout)
	defer cancel()

	return fn(ctx, m)
}

type memberOp struct {
	verb, kind, namespace, object, what string
}

func (op memberOp) run(ctx context.Context, member string, call func(ctx context.Context) error) error {
	spanCtx, end := startMemberSpan(ctx, op.verb, op.kind, op.namespace, op.object, member)
	err := call(spanCtx)
	if op.verb == "get" && apierrors.IsNotFound(err) {
		end(nil)

		return err
	}
	end(err)
	if err != nil {
		return memberFailure(member, op.what, err)
	}

	return nil
}

func memberUndeclared(name string, sample client.Object) error {
	return fmt.Errorf("member %s: %T is not declared on the controller, add ReadsInMembers or WatchesInMembers", name, sample)
}

func memberFailure(name, what string, err error) error {
	var network net.Error
	if errors.Is(err, context.DeadlineExceeded) || apierrors.IsTimeout(err) || apierrors.IsServerTimeout(err) || (errors.As(err, &network) && network.Timeout()) {
		return NotReadyError(memberUnreachable, "member %s: %s: %v", name, what, err).Wrap(err)
	}

	return fmt.Errorf("member %s: %s: %w", name, what, err)
}

func withinMember(ctx context.Context, fn func() error) error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func memberNamespaced(ctx context.Context, m *member, name string, obj client.Object) (bool, error) {
	var namespaced bool
	err := withinMember(ctx, func() (err error) {
		namespaced, err = m.cluster.GetClient().IsObjectNamespaced(obj)

		return err
	})
	if err != nil {
		return false, memberFailure(name, fmt.Sprintf("scope of %T", obj), err)
	}

	return namespaced, nil
}

func memberListOptions(ctx context.Context, m *member, name string, sample client.Object, selector map[string]string, namespace string) ([]client.ListOption, error) {
	opts := []client.ListOption{client.MatchingLabels(selector)}
	if namespace == "" {
		return opts, nil
	}
	namespaced, err := memberNamespaced(ctx, m, name, sample)
	if err != nil {
		return nil, err
	}
	if namespaced {
		opts = append(opts, client.InNamespace(namespace))
	}

	return opts, nil
}

func memberKey(ctx context.Context, m *member, name string, sample client.Object, objName, namespace string) (client.ObjectKey, error) {
	key := client.ObjectKey{Name: objName}
	if namespace == "" {
		return key, nil
	}
	namespaced, err := memberNamespaced(ctx, m, name, sample)
	if err != nil {
		return key, err
	}
	if namespaced {
		key.Namespace = namespace
	}

	return key, nil
}

func listedObjects(list client.ObjectList) ([]client.Object, error) {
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

func (r *reconciler) memberReader(name string, reads *readRun, resolve func() (*member, error)) readFunc {
	return func(ctx context.Context, sample client.Object, selector map[string]string, namespace string) (out []client.Object, err error) {
		if !r.binding.readsInMembers(sample) {
			return nil, memberUndeclared(name, sample)
		}
		err = inMember(ctx, resolve, func(ctx context.Context, m *member) error {
			list, err := newList(r.client.Scheme(), sample)
			if err != nil {
				return err
			}
			opts, err := memberListOptions(ctx, m, name, sample, selector, namespace)
			if err != nil {
				return err
			}
			if r.binding.watchesInMembers(sample) {
				reads.list(sample, namespace)
			}
			op := memberOp{verb: "list", kind: kindName(sample), namespace: namespace, what: fmt.Sprintf("list %T", sample)}
			if err := op.run(ctx, name, func(ctx context.Context) error { return m.cluster.GetCache().List(ctx, list, opts...) }); err != nil {
				return err
			}
			out, err = listedObjects(list)

			return err
		})

		return out, err
	}
}

func (r *reconciler) memberOwned(subject client.Object, name string, resolve func() (*member, error)) ownedFunc {
	return func(ctx context.Context, sample client.Object) (out []client.Object, err error) {
		if !r.binding.declaresInMembers(sample) {
			return nil, fmt.Errorf("member %s: %T is not declared on the controller, add OwnsInMembers", name, sample)
		}
		err = inMember(ctx, resolve, func(ctx context.Context, m *member) error {
			list, err := newList(r.client.Scheme(), sample)
			if err != nil {
				return err
			}
			op := memberOp{verb: "list", kind: kindName(sample), what: fmt.Sprintf("list %T", sample)}
			if err := op.run(ctx, name, func(ctx context.Context) error {
				return m.cluster.GetCache().List(ctx, list, r.members.keys.selector(subject, name))
			}); err != nil {
				return err
			}
			out, err = listedObjects(list)
			if err != nil {
				return err
			}
			slices.SortFunc(out, func(a, b client.Object) int {
				return cmp.Or(cmp.Compare(a.GetNamespace(), b.GetNamespace()), cmp.Compare(a.GetName(), b.GetName()))
			})

			return nil
		})

		return out, err
	}
}

func (r *reconciler) memberGetter(name string, reads *readRun, resolve func() (*member, error)) getFunc {
	return func(ctx context.Context, sample client.Object, objName, namespace string) (found client.Object, err error) {
		if !r.binding.readsInMembers(sample) {
			return nil, memberUndeclared(name, sample)
		}
		err = inMember(ctx, resolve, func(ctx context.Context, m *member) error {
			key, err := memberKey(ctx, m, name, sample, objName, namespace)
			if err != nil {
				return err
			}
			if r.binding.watchesInMembers(sample) {
				reads.get(sample, key.Namespace, objName)
			}
			op := memberOp{verb: "get", kind: kindName(sample), namespace: key.Namespace, object: objName, what: fmt.Sprintf("get %T %s", sample, objName)}
			if err := op.run(ctx, name, func(ctx context.Context) error { return m.cluster.GetCache().Get(ctx, key, sample) }); err != nil {
				return err
			}
			found = sample

			return nil
		})
		if apierrors.IsNotFound(err) {
			return nil, nil
		}

		return found, err
	}
}

type memberKindSource struct {
	namespaced bool
	watched    bool
}

func (r *reconciler) memberKindSource(ctx context.Context, m *member, name string, gvk schema.GroupVersionKind) (memberKindSource, error) {
	var mapping *meta.RESTMapping
	err := withinMember(ctx, func() (err error) {
		mapping, err = m.cluster.GetRESTMapper().RESTMapping(gvk.GroupKind(), gvk.Version)

		return err
	})
	if err != nil {
		if meta.IsNoMatchError(err) {
			return memberKindSource{}, fmt.Errorf("member %s: kind %s is unknown to the member: no resource serves it", name, gvk)
		}

		return memberKindSource{}, memberFailure(name, "resolve kind "+gvk.String(), err)
	}
	declared, _ := r.binding.memberKindRead(gvk)

	return memberKindSource{namespaced: mapping.Scope.Name() == meta.RESTScopeNameNamespace, watched: declared.watch}, nil
}

func (r *reconciler) undeclaredKind(name string, gvk schema.GroupVersionKind) error {
	if _, ok := r.binding.memberKindRead(gvk); ok {
		return nil
	}

	return fmt.Errorf("member %s: kind %s is not declared on the controller, add ReadsKindInMembers or WatchesKindInMembers", name, gvk)
}

func (r *reconciler) memberKindGetter(name string, reads *readRun, resolve func() (*member, error)) getKindFunc {
	return func(ctx context.Context, gvk schema.GroupVersionKind, objName, namespace string) (found *unstructured.Unstructured, err error) {
		if err := r.undeclaredKind(name, gvk); err != nil {
			return nil, err
		}
		err = inMember(ctx, resolve, func(ctx context.Context, m *member) error {
			source, err := r.memberKindSource(ctx, m, name, gvk)
			if err != nil {
				return err
			}
			key := client.ObjectKey{Name: objName}
			if source.namespaced {
				key.Namespace = namespace
			}
			if source.watched {
				reads.getKind(gvk, key.Namespace, objName)
			}
			obj := &unstructured.Unstructured{}
			obj.SetGroupVersionKind(gvk)
			op := memberOp{verb: "get", kind: gvk.Kind, namespace: key.Namespace, object: objName, what: fmt.Sprintf("get %s %s", gvk, objName)}
			if err := op.run(ctx, name, func(ctx context.Context) error { return m.cluster.GetCache().Get(ctx, key, obj) }); err != nil {
				return err
			}
			found = obj

			return nil
		})
		if apierrors.IsNotFound(err) {
			return nil, nil
		}

		return found, err
	}
}

func (r *reconciler) memberKindLister(name string, reads *readRun, resolve func() (*member, error)) listKindFunc {
	return func(ctx context.Context, gvk schema.GroupVersionKind, selector map[string]string, namespace string) (items []unstructured.Unstructured, err error) {
		if err := r.undeclaredKind(name, gvk); err != nil {
			return nil, err
		}
		err = inMember(ctx, resolve, func(ctx context.Context, m *member) error {
			source, err := r.memberKindSource(ctx, m, name, gvk)
			if err != nil {
				return err
			}
			opts := []client.ListOption{client.MatchingLabels(selector)}
			if source.namespaced && namespace != "" {
				opts = append(opts, client.InNamespace(namespace))
			}
			if source.watched {
				reads.listKind(gvk, namespace)
			}
			list := &unstructured.UnstructuredList{}
			list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
			op := memberOp{verb: "list", kind: gvk.Kind, namespace: namespace, what: fmt.Sprintf("list %s", gvk)}
			if err := op.run(ctx, name, func(ctx context.Context) error { return m.cluster.GetCache().List(ctx, list, opts...) }); err != nil {
				return err
			}
			items = list.Items

			return nil
		})

		return items, err
	}
}
