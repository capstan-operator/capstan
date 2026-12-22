package operator

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ErrOwnershipConflict is returned when Apply targets an existing object not controlled by the subject.
var ErrOwnershipConflict = errors.New("object is not controlled by subject")

// EventType classifies a Kubernetes Event emitted for the subject.
type EventType string

const (
	Normal  EventType = EventType(corev1.EventTypeNormal)
	Warning EventType = EventType(corev1.EventTypeWarning)
)

// Event is a Kubernetes Event recorded for the subject.
type Event struct {
	Type    EventType
	Reason  string
	Message string
}

// Result is what a reconcile function wants done.
type Result struct {
	applied      []client.Object
	detached     []client.Object
	patched      []client.Object
	deleted      []client.Object
	toMembers    []memberObjects
	readiness    *metav1.Condition
	events       []Event
	requeueAfter time.Duration
	applies      bool
	keep         bool
	released     bool
	retry        bool
	memberDown   bool
	misuses      []string
	err          error
}

type conditioner interface {
	Condition() metav1.Condition
}

type requeuer interface {
	RequeueAfter() time.Duration
}

type eventer interface {
	Event() Event
}

// Apply records the objects to create or update, and deletes the owned objects it does not list.
// Apply() with no objects deletes every owned object.
func Apply(objs ...client.Object) *Result {
	return &Result{applied: objs, applies: true}
}

// ApplyDetached records objects to create or update with no owner reference.
// They stay when the subject is deleted and are never pruned.
func ApplyDetached(objs ...client.Object) *Result {
	return &Result{detached: objs}
}

// Patch records objects to server-side apply only when they already exist, and changes nothing else.
func Patch(objs ...client.Object) *Result {
	return (&Result{}).Patch(objs...)
}

// Delete records objects to delete. Objects that are already gone are skipped.
func Delete(objs ...client.Object) *Result {
	return &Result{deleted: objs}
}

// NotReady returns a Result that changes nothing but writes Ready=False with the reason and a message.
// An error argument gives its message and retries with backoff. A format string with args waits for a watch event.
func NotReady(reason string, errOrFormat any, args ...any) *Result {
	return (&Result{}).NotReady(reason, errOrFormat, args...)
}

// Unknown returns a Result that changes nothing but writes Ready=Unknown with reason and formatted message.
func Unknown(reason, format string, args ...any) *Result {
	return (&Result{}).Unknown(reason, format, args...)
}

// RequeueAfter returns a Result that changes nothing and asks for another reconcile after d.
func RequeueAfter(d time.Duration) *Result {
	return (&Result{}).RequeueAfter(d)
}

// Release tells a finalizer to remove the finalizer from the subject.
func Release() *Result {
	return &Result{released: true}
}

// ConditionError is an error that Fail translates into a Ready condition, optional Warning event, and requeue delay.
type ConditionError struct {
	status  metav1.ConditionStatus
	reason  string
	message string
	retry   time.Duration
	warn    bool
	err     error
}

var (
	_ conditioner = (*ConditionError)(nil)
	_ requeuer    = (*ConditionError)(nil)
	_ eventer     = (*ConditionError)(nil)
)

// NotReadyError builds a ConditionError with status ConditionFalse.
func NotReadyError(reason, format string, args ...any) *ConditionError {
	return &ConditionError{
		status:  metav1.ConditionFalse,
		reason:  reason,
		message: sprintf(format, args...),
	}
}

// UnknownError builds a ConditionError with status ConditionUnknown.
func UnknownError(reason, format string, args ...any) *ConditionError {
	return &ConditionError{
		status:  metav1.ConditionUnknown,
		reason:  reason,
		message: sprintf(format, args...),
	}
}

// Wrap attaches the underlying error for errors.Is and errors.As.
func (e *ConditionError) Wrap(err error) *ConditionError {
	e.err = err

	return e
}

// Warn marks the error to also emit a Warning Kubernetes Event.
func (e *ConditionError) Warn() *ConditionError {
	e.warn = true

	return e
}

// RetryAfter sets the requeue delay used when Fail translates this error.
func (e *ConditionError) RetryAfter(d time.Duration) *ConditionError {
	e.retry = max(d, 0)

	return e
}

// Error implements error.
func (e *ConditionError) Error() string {
	if e.message != "" {
		return e.message
	}
	if e.err != nil {
		return plain(e.err)
	}

	return e.reason
}

// Unwrap returns the wrapped error, or nil.
func (e *ConditionError) Unwrap() error { return e.err }

// Condition returns the Ready condition that Fail writes for this error.
func (e *ConditionError) Condition() metav1.Condition {
	return metav1.Condition{
		Type:    readyType,
		Status:  e.status,
		Reason:  e.reason,
		Message: e.message,
	}
}

// RequeueAfter returns the requeue delay set by RetryAfter.
func (e *ConditionError) RequeueAfter() time.Duration { return e.retry }

// Event returns a Warning event when Warn was called, or the zero Event otherwise.
func (e *ConditionError) Event() Event {
	if !e.warn || e.reason == "" {
		return Event{}
	}

	return Event{
		Type:    Warning,
		Reason:  e.reason,
		Message: e.message,
	}
}

// Fail turns err into a Result. Fail(nil) changes nothing.
// An error with Condition() metav1.Condition writes that condition, plus optional RequeueAfter() and Event().
// Any other error requeues with backoff.
func Fail(err error) *Result {
	if err == nil {
		return &Result{}
	}

	var cond conditioner
	if !errors.As(err, &cond) {
		return &Result{err: err}
	}

	c := cond.Condition()
	res := &Result{readiness: &metav1.Condition{
		Status:  c.Status,
		Reason:  c.Reason,
		Message: c.Message,
	}}

	var rq requeuer
	if errors.As(err, &rq) {
		res.RequeueAfter(rq.RequeueAfter())
	}

	var evErr eventer
	if errors.As(err, &evErr) {
		if ev := evErr.Event(); ev.Reason != "" {
			res.events = append(res.events, ev)
		}
	}

	return res
}

// Patch records objects to server-side apply only when they already exist.
// A missing object is skipped, never created. A patched object gets no owner reference, is never pruned and does not count in Ready.
// The kind must be declared on the controller with Patches.
func (r *Result) Patch(objs ...client.Object) *Result {
	r.patched = append(r.patched, objs...)

	return r
}

// Ready overrides the computed Ready condition with a true one. NotReady wins over it, in any call order.
func (r *Result) Ready(reason, format string, args ...any) *Result {
	if r.readiness != nil && r.readiness.Status == metav1.ConditionFalse {
		r.misuses = append(r.misuses, fmt.Sprintf("Ready(%q) after NotReady(%q) is ignored, NotReady wins: return early instead", reason, r.readiness.Reason))

		return r
	}
	if r.readiness != nil && r.readiness.Status != metav1.ConditionTrue {
		return r
	}
	r.readiness = &metav1.Condition{
		Status:  metav1.ConditionTrue,
		Reason:  reason,
		Message: sprintf(format, args...),
	}

	return r
}

// NotReady overrides the computed Ready condition with a false one.
// An error argument gives the message and retries with backoff. A format string with args waits for a watch event.
// RequeueAfter overrides both.
func (r *Result) NotReady(reason string, errOrFormat any, args ...any) *Result {
	switch v := errOrFormat.(type) {
	case error:
		r.retry = true
		if len(args) > 0 {
			r.misuses = append(r.misuses, fmt.Sprintf("NotReady(%q, err, args...) ignores the args: pass a format string to format a message", reason))
		}

		return r.notReady(reason, plain(v))
	case string:
		r.retry = false

		return r.notReady(reason, sprintf(v, args...))
	case nil:
		r.retry = true
		r.misuses = append(r.misuses, fmt.Sprintf("NotReady(%q, nil) has no error or format: pass the error or a format string", reason))
	default:
		r.retry = true
		r.misuses = append(r.misuses, fmt.Sprintf("NotReady(%q, %T) takes an error or a format string", reason, errOrFormat))
	}

	return r.notReady(reason, "")
}

func (r *Result) notReady(reason, message string) *Result {
	r.readiness = &metav1.Condition{
		Status:  metav1.ConditionFalse,
		Reason:  reason,
		Message: message,
	}

	return r
}

// Unknown overrides the computed Ready condition with an unknown one.
func (r *Result) Unknown(reason, format string, args ...any) *Result {
	r.retry = false
	r.readiness = &metav1.Condition{
		Status:  metav1.ConditionUnknown,
		Reason:  reason,
		Message: sprintf(format, args...),
	}

	return r
}

// Warn appends a Warning event matching the result's explicit readiness reason and message.
func (r *Result) Warn() *Result {
	if r.readiness != nil && r.readiness.Reason != "" {
		r.events = append(r.events, Event{
			Type:    Warning,
			Reason:  r.readiness.Reason,
			Message: r.readiness.Message,
		})
	}

	return r
}

// Event records a Kubernetes Event to emit for the subject.
func (r *Result) Event(kind EventType, reason, format string, args ...any) *Result {
	r.events = append(r.events, Event{
		Type:    kind,
		Reason:  reason,
		Message: sprintf(format, args...),
	})

	return r
}

// RequeueAfter asks for another reconcile after d. A zero or negative d asks for none.
func (r *Result) RequeueAfter(d time.Duration) *Result {
	r.requeueAfter = max(d, 0)

	return r
}

// Release tells a finalizer to remove the finalizer from the subject.
func (r *Result) Release() *Result {
	r.released = true

	return r
}

// Keep stops Apply and To from deleting the objects they do not list.
func (r *Result) Keep() *Result {
	r.keep = true

	return r
}

// Pruning tells whether the result deletes the owned objects it does not apply.
// Only Apply prunes, and a result that is not ready never does.
func (r *Result) Pruning() bool {
	if r == nil {
		return false
	}

	return r.applies && !r.keep && !r.overridesNotReady()
}

func (r *Result) overridesNotReady() bool {
	return r.readiness != nil && r.readiness.Status != metav1.ConditionTrue
}

// Requeue returns the delay set by RequeueAfter, or zero when there is none.
func (r *Result) Requeue() time.Duration {
	if r == nil {
		return 0
	}

	return r.requeueAfter
}

// Released tells whether a finalizer asked to remove the finalizer.
func (r *Result) Released() bool { return r != nil && r.released }

// Events returns the Kubernetes Events recorded on the result.
func (r *Result) Events() []Event {
	if r == nil {
		return nil
	}

	return r.events
}

// Applied returns the objects recorded by Apply.
func (r *Result) Applied() []client.Object {
	if r == nil {
		return nil
	}

	return r.applied
}

// Detached returns the objects recorded by ApplyDetached.
func (r *Result) Detached() []client.Object {
	if r == nil {
		return nil
	}

	return r.detached
}

// Patched returns the objects recorded by Patch.
func (r *Result) Patched() []client.Object {
	if r == nil {
		return nil
	}

	return r.patched
}

// Deleted returns the objects recorded by Delete.
func (r *Result) Deleted() []client.Object {
	if r == nil {
		return nil
	}

	return r.deleted
}

// Misuse describes a call chain that the Result ignored, or an empty string when there is none.
func (r *Result) Misuse() string {
	if r == nil {
		return ""
	}

	return strings.Join(r.misuses, "; ")
}

// Readiness returns the explicit Ready condition, or nil when none was set.
func (r *Result) Readiness() *metav1.Condition {
	if r == nil {
		return nil
	}

	return r.readiness
}

// Err returns the error recorded by Fail for requeue with backoff, or nil.
func (r *Result) Err() error {
	if r == nil {
		return nil
	}

	return r.err
}

func (r *Result) changesReady() bool {
	return r.applies || len(r.detached) > 0 || r.readiness != nil || len(r.toMembers) > 0
}

// Complete gives each object the name and the namespace of the subject when it has none, and Apply the standard labels.
// A namespaced object of a cluster-scoped subject needs its own namespace.
func (r *Result) Complete(subject client.Object, namespaced func(runtime.Object) (bool, error)) error {
	subjectNamespaced, err := namespaced(subject)
	if err != nil {
		return err
	}
	labelled := slices.Concat(r.applied, r.detached)
	for _, obj := range labelled {
		if len(obj.GetLabels()) == 0 {
			obj.SetLabels(Labels(subject))
		}
	}
	for _, obj := range slices.Concat(labelled, r.patched, r.deleted) {
		if err := completeObject(obj, subject, subjectNamespaced, namespaced); err != nil {
			return err
		}
	}

	return nil
}

func completeObject(obj, subject client.Object, subjectNamespaced bool, namespaced func(runtime.Object) (bool, error)) error {
	if obj.GetName() == "" {
		obj.SetName(subject.GetName())
	}
	if obj.GetNamespace() != "" {
		return nil
	}
	isNamespaced, err := namespaced(obj)
	if err != nil {
		return err
	}
	switch {
	case !isNamespaced:
	case !subjectNamespaced:
		return fmt.Errorf("%T %s needs a namespace: the subject %s is cluster-scoped", obj, obj.GetName(), subject.GetName())
	default:
		obj.SetNamespace(subject.GetNamespace())
	}

	return nil
}
