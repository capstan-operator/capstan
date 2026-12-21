package operatortest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
)

type target struct {
	t         testing.TB
	cluster   *Cluster
	label     string
	client    client.Client
	config    *rest.Config
	namespace string
}

func (tg *target) eventually(what string, check func(ctx context.Context) (bool, string)) {
	tg.t.Helper()
	tg.cluster.eventually(what+tg.label, check)
}

func (tg *target) namespaced(obj client.Object) bool {
	tg.t.Helper()
	namespaced, err := tg.client.IsObjectNamespaced(obj)
	if err != nil {
		tg.t.Fatalf("scope of %T%s: %v", obj, tg.label, err)
	}

	return namespaced
}

func (tg *target) inTestNamespace(obj client.Object) {
	if obj.GetNamespace() == "" && tg.namespaced(obj) {
		obj.SetNamespace(tg.namespace)
	}
}

func (tg *target) keyOf(obj client.Object, name string) client.ObjectKey {
	if !tg.namespaced(obj) {
		return client.ObjectKey{Name: name}
	}

	return client.ObjectKey{Namespace: tg.namespace, Name: name}
}

// Create stores the object. A namespaced object with no namespace goes to the test namespace.
// A cluster-scoped object is deleted when the test ends.
func (tg *target) Create(obj client.Object) {
	tg.t.Helper()
	tg.cluster.boot()
	tg.inTestNamespace(obj)
	if err := tg.client.Create(tg.t.Context(), obj); err != nil {
		tg.t.Fatalf("create %T %s%s: %v", obj, obj.GetName(), tg.label, err)
	}
	if !tg.namespaced(obj) {
		tg.t.Cleanup(func() { _ = tg.client.Delete(context.WithoutCancel(tg.t.Context()), obj) })
	}
}

// Get returns the object of kind T with that name once it exists, and fails the test when it does not appear.
func (tg *target) Get[T any, PT interface {
	*T
	client.Object
}](name string) *T {
	tg.t.Helper()
	tg.cluster.boot()
	obj := PT(new(T))
	tg.eventually(fmt.Sprintf("%T %q to exist", obj, name), func(ctx context.Context) (bool, string) {
		err := tg.client.Get(ctx, tg.keyOf(obj, name), obj)

		return err == nil, fmt.Sprint(err)
	})

	return (*T)(obj)
}

// GetIn returns the object of kind T with that name in that namespace once it exists, and fails the test when it does not appear.
func (tg *target) GetIn[T any, PT interface {
	*T
	client.Object
}](namespace, name string) *T {
	tg.t.Helper()
	tg.cluster.boot()
	obj := PT(new(T))
	tg.eventually(fmt.Sprintf("%T %s/%s to exist", obj, namespace, name), func(ctx context.Context) (bool, string) {
		err := tg.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)

		return err == nil, fmt.Sprint(err)
	})

	return (*T)(obj)
}

// AssertExists fails the test unless an object of kind T with that name exists in the test namespace.
func (tg *target) AssertExists[T any, PT interface {
	*T
	client.Object
}](name string) {
	tg.t.Helper()
	tg.Get[T, PT](name)
}

// Delete removes the object of kind T with that name.
func (tg *target) Delete[T any, PT interface {
	*T
	client.Object
}](name string, with ...DeleteOption) {
	tg.t.Helper()
	if err := tg.deleteWith(PT(new(T)), name, with); err != nil {
		tg.t.Fatalf("delete %T %s%s: %v", new(T), name, tg.label, err)
	}
}

// AssertMissing fails the test unless the object of kind T with that name is absent, polling until it is.
func (tg *target) AssertMissing[T any, PT interface {
	*T
	client.Object
}](name string) {
	tg.t.Helper()
	tg.cluster.boot()
	tg.AssertMissingIn[T, PT](tg.keyOf(PT(new(T)), name).Namespace, name)
}

// AssertMissingIn fails the test unless the object of kind T with that name is absent from that namespace, polling until it is.
func (tg *target) AssertMissingIn[T any, PT interface {
	*T
	client.Object
}](namespace, name string) {
	tg.t.Helper()
	tg.cluster.boot()
	tg.eventually(fmt.Sprintf("%T %s/%s to be absent", new(T), namespace, name), func(ctx context.Context) (bool, string) {
		err := tg.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, PT(new(T)))

		return apierrors.IsNotFound(err), fmt.Sprint(err)
	})
}

// AssertThat fails the test unless check holds for the object of kind T, polling until it does.
func (tg *target) AssertThat[T any, PT interface {
	*T
	client.Object
}](name, what string, check func(*T) bool) {
	tg.t.Helper()
	tg.cluster.boot()
	tg.eventually(fmt.Sprintf("%T %q to have %s", new(T), name, what), func(ctx context.Context) (bool, string) {
		obj := PT(new(T))
		if err := tg.client.Get(ctx, tg.keyOf(obj, name), obj); err != nil {
			return false, err.Error()
		}

		return check((*T)(obj)), fmt.Sprintf("%+v", obj)
	})
}

func writeObject(ctx context.Context, api client.Client, obj client.Object) error {
	return api.Update(ctx, obj)
}

func writeStatus(ctx context.Context, api client.Client, obj client.Object) error {
	return api.Status().Update(ctx, obj)
}

func (tg *target) mutate[T any, PT interface {
	*T
	client.Object
}](name string, change func(*T), write func(context.Context, client.Client, client.Object) error) error {
	tg.t.Helper()
	tg.Get[T, PT](name)

	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		obj := PT(new(T))
		if err := tg.client.Get(tg.t.Context(), tg.keyOf(obj, name), obj); err != nil {
			return err
		}
		change((*T)(obj))

		return write(tg.t.Context(), tg.client, obj)
	})
}

// Update reads the object of kind T, applies change and writes it back, retrying on conflict.
func (tg *target) Update[T any, PT interface {
	*T
	client.Object
}](name string, change func(*T)) {
	tg.t.Helper()
	if err := tg.mutate[T, PT](name, change, writeObject); err != nil {
		tg.t.Fatalf("update %T %s%s: %v", new(T), name, tg.label, err)
	}
}

// UpdateStatus reads the object of kind T, applies change and writes its status back, retrying on conflict.
func (tg *target) UpdateStatus[T any, PT interface {
	*T
	client.Object
}](name string, change func(*T)) {
	tg.t.Helper()
	if err := tg.mutate[T, PT](name, change, writeStatus); err != nil {
		tg.t.Fatalf("update the status of %T %s%s: %v", new(T), name, tg.label, err)
	}
}

// AssertCondition fails the test unless the object has the condition with that status and, when reasons are given, one of them.
func (tg *target) AssertCondition[T any, PT interface {
	*T
	client.Object
}](name, conditionType string, status metav1.ConditionStatus, reasons ...string) {
	tg.t.Helper()
	tg.cluster.boot()
	want := fmt.Sprintf("%T %q to have condition %s=%s", new(T), name, conditionType, status)
	if len(reasons) > 0 {
		want += " with reason " + strings.Join(reasons, " or ")
	}

	tg.eventually(want, func(ctx context.Context) (bool, string) {
		obj := PT(new(T))
		if err := tg.client.Get(ctx, tg.keyOf(obj, name), obj); err != nil {
			return false, err.Error()
		}
		conditions := operator.ConditionsOf(obj)
		if conditions == nil {
			return false, "the object has no Status.Conditions"
		}
		found := meta.FindStatusCondition(*conditions, conditionType)
		if found == nil {
			return false, fmt.Sprintf("conditions %s", describe(*conditions))
		}
		ok := found.Status == status && (len(reasons) == 0 || slices.Contains(reasons, found.Reason))

		return ok, fmt.Sprintf("%s=%s reason %s message %q", found.Type, found.Status, found.Reason, found.Message)
	})
}

// AssertReady fails the test unless the object has its Ready condition True with that reason, polling until it does.
func (tg *target) AssertReady[T any, PT interface {
	*T
	client.Object
}](name, reason string) {
	tg.t.Helper()
	tg.AssertCondition[T, PT](name, "Ready", metav1.ConditionTrue, reason)
}

// AssertNotReady fails the test unless the object has its Ready condition False with that reason, polling until it does.
func (tg *target) AssertNotReady[T any, PT interface {
	*T
	client.Object
}](name, reason string) {
	tg.t.Helper()
	tg.AssertCondition[T, PT](name, "Ready", metav1.ConditionFalse, reason)
}

func describe(conditions []metav1.Condition) string {
	if len(conditions) == 0 {
		return "none"
	}
	parts := make([]string, len(conditions))
	for i, c := range conditions {
		parts[i] = c.Type + "=" + string(c.Status)
	}

	return strings.Join(parts, ", ")
}
