package operator

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	admissionv1 "k8s.io/api/admission/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan/date"
)

// Request carries the subject being reconciled and reads the objects around it. It is a context.Context.
type Request struct {
	ctx        context.Context
	subject    client.Object
	owned      []client.Object
	read       readFunc
	listBy     listByFunc
	indexFns   map[indexID]func(client.Object) []string
	get        getFunc
	getKind    getKindFunc
	listKind   listKindFunc
	err        error
	members    func() []string
	openMember func(name string) *MemberReader
	execDenied bool
	logsDenied bool
	webhook    bool
	user       authenticationv1.UserInfo
	dryRun     bool
	operation  admissionv1.Operation
	trace      *traceRun

	redactor *redactor

	errMu         sync.Mutex
	eventMu       sync.Mutex
	events        []Event
	memberMu      sync.Mutex
	memberReaders map[string]*MemberReader
}

type readFunc func(ctx context.Context, sample client.Object, selector map[string]string, namespace string) ([]client.Object, error)

type getFunc func(ctx context.Context, sample client.Object, name, namespace string) (client.Object, error)

type listByFunc func(ctx context.Context, sample client.Object, index, value, namespace string) ([]client.Object, error)

func undeclaredIndex(sample client.Object, index string) error {
	kind := kindOf(sample).Name()

	return fmt.Errorf("index %q on %s is not declared on the controller, add Index[%s](%q, fn)", index, kind, kind, index)
}

// ReadOption changes where a read looks.
type ReadOption func(*readOptions)

type readOptions struct {
	namespace     string
	allNamespaces bool
	logs          LogOptions
}

// In reads from the namespace instead of the namespace of the subject. The last of In and InAllNamespaces wins.
func In(namespace string) ReadOption {
	return func(o *readOptions) { o.namespace, o.allNamespaces = namespace, false }
}

// InAllNamespaces makes List, ListBy and ListKind read every namespace the cache watches. Get and GetKind refuse it.
func InAllNamespaces() ReadOption {
	return func(o *readOptions) { o.namespace, o.allNamespaces = "", true }
}

func (r *Request) namespaceOf(opts []ReadOption) string {
	o := applyReadOptions(opts)
	if o.allNamespaces {
		return ""
	}

	return cmp.Or(o.namespace, r.subject.GetNamespace())
}

func refuseAllNamespaces(read string, opts []ReadOption) error {
	if applyReadOptions(opts).allNamespaces {
		return fmt.Errorf("%s reads one object and needs one namespace, InAllNamespaces works with List, ListBy and ListKind", read)
	}

	return nil
}

func applyReadOptions(opts []ReadOption) readOptions {
	var o readOptions
	for _, apply := range opts {
		apply(&o)
	}

	return o
}

// NewRequest builds a Request for the subject and the objects it owns.
// Objects without the subject as controller owner are left out.
func NewRequest(subject client.Object, owned ...client.Object) *Request {
	return newRequest(context.Background(), subject, owned...)
}

// NewRequestWithContext builds a Request backed by ctx for the subject and the objects it owns.
func NewRequestWithContext(ctx context.Context, subject client.Object, owned ...client.Object) *Request {
	if ctx == nil {
		ctx = context.Background()
	}

	return newRequest(ctx, subject, owned...)
}

func newRequest(ctx context.Context, subject client.Object, owned ...client.Object) *Request {
	ctx = withLogFields(withRedactor(withApplication(ctx)), subject)
	r := &Request{subject: subject, ctx: ctx, redactor: redactorOf(ctx)}
	r.redactor.noteObjects(subject)
	for _, o := range owned {
		if metav1.IsControlledBy(o, subject) {
			r.owned = append(r.owned, o)
		}
	}
	r.redactor.noteObjects(r.owned...)
	r.get = memoryGetter(r.owned)

	return r
}

var _ context.Context = (*Request)(nil)

// Context returns the context of the reconcile, which carries the application clock.
func (r *Request) Context() context.Context { return r.ctx }

// Deadline implements context.Context.
func (r *Request) Deadline() (time.Time, bool) { return r.ctx.Deadline() }

// Done implements context.Context.
func (r *Request) Done() <-chan struct{} { return r.ctx.Done() }

// Err implements context.Context.
func (r *Request) Err() error { return r.ctx.Err() }

// Value implements context.Context.
func (r *Request) Value(key any) any { return r.ctx.Value(key) }

// User returns who sent the request that the webhook is admitting, as the API server authenticated them.
// It is the zero value outside a webhook.
func (r *Request) User() authenticationv1.UserInfo { return r.user }

// Operation returns whether the webhook is admitting a create, an update or a delete. It is empty outside a webhook.
func (r *Request) Operation() admissionv1.Operation { return r.operation }

// DryRun tells whether the webhook is admitting a dry run, which the API server does not store.
// It is false outside a webhook.
func (r *Request) DryRun() bool { return r.dryRun }

// Event records a Kubernetes Event for the subject. A webhook records it when its handlers return, and drops it on a dry run.
func (r *Request) Event(kind EventType, reason, format string, args ...any) {
	r.eventMu.Lock()
	defer r.eventMu.Unlock()
	r.events = append(r.events, Event{Type: kind, Reason: reason, Message: sprintf(format, args...)})
}

// Events returns the events that the handler recorded with Event.
func (r *Request) Events() []Event {
	r.eventMu.Lock()
	defer r.eventMu.Unlock()

	return slices.Clone(r.events)
}

// Owned returns the first object of kind U that the subject controls, or nil when there is none.
func (r *Request) Owned[U any]() *U {
	for _, o := range r.owned {
		if u, ok := any(o).(*U); ok {
			r.redactor.noteObjects(o)

			return u
		}
	}

	return nil
}

// Members returns the sorted names of the member clusters the operator knows now.
// It is empty unless the controller declares Members.
func (r *Request) Members() []string {
	if r.members == nil {
		return nil
	}

	return r.members()
}

// HasSpecChanged tells whether the generation of the subject differs from the one the operator last reconciled.
func (r *Request) HasSpecChanged() bool {
	return r.subject.GetGeneration() != observedGenerationOf(r.subject)
}

// IsReady tells whether the Ready condition of the subject is True as stored.
func (r *Request) IsReady() bool {
	conditions := conditionsOf(r.subject)

	return conditions != nil && meta.IsStatusConditionTrue(*conditions, readyType)
}

// Condition returns the subject's status condition of condType, or nil when absent.
func (r *Request) Condition(condType string) *metav1.Condition {
	conditions := conditionsOf(r.subject)
	if conditions == nil {
		return nil
	}

	return meta.FindStatusCondition(*conditions, condType)
}

// ReadyDuration returns how long Ready has been False since its last transition, when its current reason is reason, or zero.
func (r *Request) ReadyDuration(reason string) time.Duration {
	cond := r.Condition(readyType)
	if cond == nil ||
		cond.Status != metav1.ConditionFalse ||
		cond.Reason != reason ||
		cond.LastTransitionTime.IsZero() {
		return 0
	}

	return max(date.Now(r).Sub(cond.LastTransitionTime.Time), 0)
}

// List returns the objects of kind U that carry every label of selector, read from the cache.
// A nil selector matches every object. A namespaced subject sees its own namespace, a cluster-scoped subject sees all, and InAllNamespaces gives all to either.
// U must be declared on the controller with Owns, Reads, Patches or Watches.
func (r *Request) List[U any, PU interface {
	*U
	client.Object
}](selector map[string]string, opts ...ReadOption) ([]*U, error) {
	if r.read == nil {
		return nil, errors.New("List has no reader, run the request in a cluster or give it objects with Reading")
	}
	sample, namespace := PU(new(U)), r.namespaceOf(opts)
	objs, err := r.read(r.ctx, sample, selector, namespace)
	r.trace.listed(sample, namespace, len(objs), err)
	if err != nil {
		return nil, err
	}

	r.redactor.noteObjects(objs...)
	out := make([]*U, 0, len(objs))
	for _, o := range objs {
		if u, ok := any(o).(*U); ok {
			out = append(out, u)
		}
	}

	return out, nil
}

// ListBy returns the objects of kind U whose index has value, read from the cache.
// A namespaced subject sees its own namespace, a cluster-scoped subject sees all, and InAllNamespaces gives all to either.
// The controller must declare the index with Index.
func (r *Request) ListBy[U any, PU interface {
	*U
	client.Object
}](index, value string, opts ...ReadOption) ([]*U, error) {
	if r.listBy == nil {
		return nil, errors.New("ListBy has no reader, run the request in a cluster or give it objects with Reading")
	}
	sample, namespace := PU(new(U)), r.namespaceOf(opts)
	objs, err := r.listBy(r.ctx, sample, index, value, namespace)
	r.trace.listedBy(sample, namespace, index, value, len(objs), err)
	if err != nil {
		return nil, err
	}

	r.redactor.noteObjects(objs...)
	out := make([]*U, 0, len(objs))
	for _, o := range objs {
		if u, ok := any(o).(*U); ok {
			out = append(out, u)
		}
	}

	return out, nil
}

// Get returns the object of kind U with that name from the cache, or nil when absent.
// A namespaced subject reads from its own namespace. U must be declared on the controller with Owns, Reads, Patches or Watches.
func (r *Request) Get[U any, PU interface {
	*U
	client.Object
}](name string, opts ...ReadOption) (*U, error) {
	return r.getVia[U, PU](name, "Get", opts...)
}

func (r *Request) getVia[U any, PU interface {
	*U
	client.Object
}](name, via string, opts ...ReadOption) (*U, error) {
	if r.get == nil {
		return nil, errors.New("Get has no reader, run the request in a cluster or build it with NewRequest")
	}
	if err := refuseAllNamespaces(via, opts); err != nil {
		return nil, err
	}
	sample, namespace := PU(new(U)), r.namespaceOf(opts)
	obj, err := r.get(r.ctx, sample, name, namespace)
	r.trace.got(sample, namespace, name, via, err == nil && obj != nil, err)
	if err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, nil
	}
	r.redactor.noteObjects(obj)
	u, ok := any(obj).(*U)
	if !ok {
		return nil, fmt.Errorf("got %T, want %T", obj, new(U))
	}

	return u, nil
}

// Require is Get for an object that must exist.
// A missing object gives an error that writes Ready=False with the reason <Kind>Missing.
func (r *Request) Require[U any, PU interface {
	*U
	client.Object
}](name string, opts ...ReadOption) (*U, error) {
	obj, err := r.getVia[U, PU](name, "Require", opts...)
	if err != nil {
		return nil, err
	}
	if obj == nil {
		kind := reflect.TypeFor[U]().Name()

		return nil, NotReadyError(kind+"Missing", "%s %s does not exist", kind, name)
	}

	return obj, nil
}

// Exists tells whether an object of kind U with that name exists.
// A failed read counts as missing and fails the reconcile when the handler returns.
func (r *Request) Exists[U any, PU interface {
	*U
	client.Object
}](name string, opts ...ReadOption) bool {
	obj, err := r.getVia[U, PU](name, "Exists", opts...)
	if err != nil {
		r.noteErr(err)
	}

	return obj != nil
}

func (r *Request) noteErr(err error) {
	r.errMu.Lock()
	defer r.errMu.Unlock()
	if r.err == nil {
		r.err = err
	}
}

func (r *Request) firstErr() error {
	r.errMu.Lock()
	defer r.errMu.Unlock()

	return r.err
}

// ApplyPendingError turns the first failed read of Exists into a Fail on the result, unless the result already carries an error.
// The framework calls it before it applies a result, and operatortest.Reconcile does the same.
func (r *Request) ApplyPendingError(result *Result) {
	if result.err != nil {
		return
	}
	if err := r.firstErr(); err != nil {
		failed := Fail(err)
		failed.events = append(slices.Clone(result.events), failed.events...)
		failed.misuses = result.misuses
		*result = *failed
	}
}

// Reading sets the objects that List, Get, ListKind and GetKind can see, for a request built by hand.
func (r *Request) Reading(objs ...client.Object) *Request {
	r.read = func(_ context.Context, sample client.Object, selector map[string]string, namespace string) ([]client.Object, error) {
		var out []client.Object
		for _, o := range objs {
			if reflect.TypeOf(o) != reflect.TypeOf(sample) ||
				!labels.SelectorFromSet(selector).Matches(labels.Set(o.GetLabels())) {
				continue
			}
			if !visibleFrom(namespace, o) {
				continue
			}
			out = append(out, o)
		}

		return out, nil
	}
	r.get = memoryGetter(r.owned, objs)
	r.listBy = func(_ context.Context, sample client.Object, index, value, namespace string) ([]client.Object, error) {
		fn, ok := r.indexFns[indexID{kindOf(sample), index}]
		if !ok {
			return nil, undeclaredIndex(sample, index)
		}
		var out []client.Object
		for _, o := range objs {
			if reflect.TypeOf(o) == reflect.TypeOf(sample) && visibleFrom(namespace, o) && slices.Contains(fn(o), value) {
				out = append(out, o)
			}
		}

		return out, nil
	}
	r.readKindsFrom(objs)

	return r
}

// ReadingIndex sets the function that ListBy uses for the index of kind U, for a request built by hand. Pass the function given to Binding.Index.
func (r *Request) ReadingIndex[U any, PU interface {
	*U
	client.Object
}](index string, fn func(PU) []string) *Request {
	if r.indexFns == nil {
		r.indexFns = map[indexID]func(client.Object) []string{}
	}
	r.indexFns[indexID{reflect.TypeFor[U](), index}] = func(o client.Object) []string { return fn(o.(PU)) }

	return r
}

func visibleFrom(namespace string, o client.Object) bool {
	return namespace == "" || o.GetNamespace() == "" || o.GetNamespace() == namespace
}

func memoryGetter(sources ...[]client.Object) getFunc {
	return func(_ context.Context, sample client.Object, name, namespace string) (client.Object, error) {
		wantType := reflect.TypeOf(sample)
		for _, objs := range sources {
			for _, o := range objs {
				if reflect.TypeOf(o) != wantType || o.GetName() != name || !visibleFrom(namespace, o) {
					continue
				}

				return o, nil
			}
		}

		return nil, nil
	}
}

// Labels returns the standard labels of an object. Apply gives them to what it applies, and they select what the object owns.
func Labels(obj client.Object) map[string]string {
	kind := strings.ToLower(reflect.Indirect(reflect.ValueOf(obj)).Type().Name())

	return map[string]string{
		"app.kubernetes.io/name":     kind,
		"app.kubernetes.io/instance": obj.GetName(),
	}
}
