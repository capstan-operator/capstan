package writes

import (
	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	operator "github.com/capstan-operator/capstan"
)

type store struct{ client client.Client }

func Reconcile(r *operator.Request, c client.Client, dep *appsv1.Deployment) *operator.Result {
	_ = c.Create(r, dep)                          // want `capstan/writes: c.Create in a handler: return the object with operator.Apply instead`
	_ = c.Update(r, dep)                          // want `capstan/writes: c.Update in a handler: return the object with operator.Apply instead`
	_ = c.Patch(r, dep, client.MergeFrom(dep))    // want `capstan/writes: c.Patch in a handler: return the object with operator.Patch instead`
	_ = c.Delete(r, dep)                          // want `capstan/writes: c.Delete in a handler: return the object with operator.Delete instead`
	_ = c.DeleteAllOf(r, dep)                     // want `capstan/writes: c.DeleteAllOf in a handler: list the objects with r.List`
	_ = c.Status().Update(r, dep)                 // want `capstan/writes: c.Status\(\).Update in a handler: set the status on the subject, the framework writes it`
	func() { _ = c.Update(r, dep) }()             // want `capstan/writes: c.Update in a handler`
	_ = (&store{client: c}).client.Update(r, dep) // want `capstan/writes: .*client.Update in a handler`
	_ = c.Get(r, client.ObjectKeyFromObject(dep), dep)

	return operator.Apply(dep)
}

func Closure() func(*operator.Request, client.Client, *appsv1.Deployment) {
	return func(r *operator.Request, c client.Client, dep *appsv1.Deployment) {
		_ = c.Create(r, dep) // want `capstan/writes: c.Create in a handler`
	}
}

func Seed(c client.Client, dep *appsv1.Deployment) error {
	return c.Create(nil, dep)
}
