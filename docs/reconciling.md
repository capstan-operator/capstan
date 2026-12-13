# Reconciling

- [Introduction](#introduction)
- [Writing a reconcile](#writing-a-reconcile)
- [Building the objects](#building-the-objects)
    - [Names, namespaces and labels](#names-namespaces-and-labels)
    - [Leaving fields to someone else](#leaving-fields-to-someone-else)
- [Applying objects](#applying-objects)
    - [Owner references](#owner-references)
    - [Pruning](#pruning)
    - [Keeping objects you stop applying](#keeping-objects-you-stop-applying)
    - [Objects that belong to someone else](#objects-that-belong-to-someone-else)
- [Applying objects that outlive the subject](#applying-objects-that-outlive-the-subject)
- [Deleting objects](#deleting-objects)
- [Owning objects of a cluster-scoped resource](#owning-objects-of-a-cluster-scoped-resource)
- [Writing the status](#writing-the-status)
- [Changing nothing](#changing-nothing)
- [Testing reconciles](#testing-reconciles)

<a name="introduction"></a>
## Introduction

A user writes what they want: a `StaticSite` with three replicas. Your operator must make the cluster match. If it changes the cluster step by step, it has to remember what it did, and a crash in the middle leaves a mess.

The framework asks for the end state instead. Your reconcile returns the objects that must exist. The framework creates the ones that are missing, updates the ones that differ, and deletes the ones that you no longer list.

```go
// controllers/staticsite/reconcile.go
package staticsite

import (
	"github.com/capstan-operator/capstan"

	"staticsite-operator/api/v1"
)

func Reconcile(r *operator.Request, site *v1.StaticSite) *operator.Result {
	return operator.Apply(service(site), deployment(r, site))
}
```

The function may run many times for the same object, so it must give the same result for the same input. To learn when the framework calls it, read [Object Lifecycle](lifecycle.md#handling-a-request).

<a name="writing-a-reconcile"></a>
## Writing a reconcile

A reconcile is a function with the signature `func(*operator.Request, *Kind) *operator.Result`. Register it with `c.Reconcile`, as [Controllers](controllers.md#registering-a-controller) shows.

The function does three things. It reads the spec of the subject and the objects around it. It builds the objects that must exist. It returns a result that says what to do with them.

```go
// controllers/staticsite/reconcile.go
func Reconcile(r *operator.Request, site *v1.StaticSite) *operator.Result {
	if site.Spec.Repository == "" {
		return operator.NotReady("NoRepository", "spec.repository is empty")
	}

	objects := []client.Object{service(site), deployment(r, site)}
	if len(site.Spec.Build.Commands) > 0 {
		objects = append([]client.Object{buildScript(site)}, objects...)
	}

	return operator.Apply(objects...)
}
```

An early return with `operator.NotReady` changes nothing in the cluster. It only writes the `Ready` condition. [Results and Status](results.md) explains the results.

Do not call the Kubernetes client. Reads come from the cache through the request, and writes leave only through the result.

<a name="building-the-objects"></a>
## Building the objects

An object is a normal Kubernetes type, such as `*corev1.Service`. Write one small function for each object, in its own file. You may then test each one alone.

```go
// controllers/staticsite/service.go
package staticsite

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/capstan-operator/capstan"

	"staticsite-operator/api/v1"
)

func service(site *v1.StaticSite) *corev1.Service {
	return &corev1.Service{
		Spec: corev1.ServiceSpec{
			Selector: operator.Labels(site),
			Ports:    []corev1.ServicePort{{Name: "http", Port: 80, TargetPort: intstr.FromInt32(8080)}},
		},
	}
}
```

The framework wraps no Kubernetes type. You use the real `appsv1` and `corev1` types, and everything you know about them applies.

<a name="names-namespaces-and-labels"></a>
### Names, namespaces and labels

You do not set the name, the namespace or the labels. The service above has none, and `operator.Apply` fills them in from the subject.

| Field | Left empty | The framework writes |
|---|---|---|
| Name | The name | The name of the subject |
| Namespace | The namespace | The namespace of the subject |
| Labels | No labels at all | The two labels that `operator.Labels` returns |

`operator.Labels(site)` returns `app.kubernetes.io/name` and `app.kubernetes.io/instance`. Use it for a selector, as the service does, so the selector matches what the framework wrote.

Set a field yourself when you need another value. A second object of the same kind, such as an `-admin` service, needs its own name.

<a name="leaving-fields-to-someone-else"></a>
### Leaving fields to someone else

The framework uses server-side apply. A field you do not set is not yours, so you never undo what another controller wrote there.

This matters for an autoscaler. If you set `Replicas` on every run, you undo each scale that the autoscaler makes. Leave the field out when someone else manages it.

```go
// controllers/staticsite/deployment.go
func deployment(r *operator.Request, site *v1.StaticSite) *appsv1.Deployment {
	deploy := &appsv1.Deployment{
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{MatchLabels: operator.Labels(site)},
			Template: podTemplate(r, site),
		},
	}
	if !site.Spec.Autoscale {
		deploy.Spec.Replicas = new(site.Spec.Replicas)
	}

	return deploy
}
```

Here the spec has an `Autoscale` field. When it is false, the operator sets the replicas. When it is true, the autoscaler owns the field.

<a name="applying-objects"></a>
## Applying objects

`operator.Apply` takes any number of objects. For each one, the framework creates it when it is missing and updates it when it differs. An object that is already right is not changed.

After it applies, the framework checks each object and writes the `Ready` condition on the subject. [Results and Status](results.md#computing-ready) explains how.

<a name="owner-references"></a>
### Owner references

`operator.Apply` makes the subject the owner of each object. When the user deletes a `StaticSite`, Kubernetes deletes the Service and the Deployment with it. Your operator does nothing for this.

Declare each kind that you apply with `Owns` on the controller. Without it, the framework does not see the objects of that kind, and it cannot prune them.

<a name="pruning"></a>
### Pruning

Only `operator.Apply` prunes. After it applies, the framework deletes the owned objects that you did not list. Say a `StaticSite` drops its build commands. You leave the build script out, and the framework deletes it.

```go
// controllers/staticsite/reconcile.go
return operator.Apply(service(site), deployment(r, site))
```

`operator.Apply()` with no objects deletes every owned object.

A result that is not ready never prunes. If you return `operator.Apply(...).NotReady(...)`, nothing is deleted. A result with no `Apply`, such as `operator.NotReady(...)`, changes nothing but the status.

<a name="keeping-objects-you-stop-applying"></a>
### Keeping objects you stop applying

Add `Keep` when you want the objects to stay. This is useful for data that must outlive the setting that made it.

```go
// controllers/staticsite/reconcile.go
return operator.Apply(objects...).Keep()
```

`Keep` stops the pruning of this one `Apply`. The next run prunes again, unless it also calls `Keep`.

<a name="objects-that-belong-to-someone-else"></a>
### Objects that belong to someone else

When an object with the same name exists, and the subject does not own it, the framework does not touch it. The reconcile fails with `operator.ErrOwnershipConflict`, and the framework retries with backoff.

This protects you from a name clash. A `Service` that a user made by hand is never overwritten. The error wraps `operator.ErrOwnershipConflict`, and no condition is written.

To change an object that you do not own on purpose, use a patch. [Results and Status](results.md#patching-objects-you-do-not-own) shows how.

<a name="applying-objects-that-outlive-the-subject"></a>
## Applying objects that outlive the subject

Some objects must stay when the subject is deleted. Use `operator.ApplyDetached` for them. The framework applies them without an owner reference and never prunes them.

```go
// controllers/staticsite/reconcile.go
return operator.ApplyDetached(buildCache(site))
```

The framework still counts a detached object in the `Ready` condition. It gives it the same name, namespace and labels as an owned object.

<a name="deleting-objects"></a>
## Deleting objects

Owned objects go away on their own. Use `operator.Delete` for an object that you do not own, such as one you made earlier with `ApplyDetached`.

```go
// controllers/staticsite/finalize.go
return operator.Delete(&corev1.PersistentVolumeClaim{Name: buildCacheName(site)}).Release()
```

An object that is already gone is skipped. This is most often used in a finalizer, as [Controllers](controllers.md#cleaning-up-on-delete) shows.

<a name="owning-objects-of-a-cluster-scoped-resource"></a>
## Owning objects of a cluster-scoped resource

A cluster-scoped subject has no namespace to give to its objects. Set the namespace on each namespaced object yourself.

```go
// controllers/sitegroup/reconcile.go
func Reconcile(r *operator.Request, g *v1.SiteGroup) *operator.Result {
	return operator.Apply(
		&corev1.Namespace{Name: g.Name},
		&corev1.ResourceQuota{Name: "quota", Namespace: g.Name},
	)
}
```

The namespace itself is cluster-scoped, so it needs none. The quota is namespaced, so it needs one. When you forget it, the reconcile fails with an error that names the object.

<a name="writing-the-status"></a>
## Writing the status

Change the status on the subject. The framework writes it after the result is applied, when it differs from what the framework read.

```go
// controllers/staticsite/reconcile.go
site.Status.URL = "https://" + site.Spec.Host

return operator.Apply(service(site), deployment(r, site))
```

There is no call to update the status. The framework also writes `Ready`, `ObservedGeneration` and `Selector`. Never set them yourself.

The framework writes nothing when the reconcile returns an error that is not a condition. Set the fields before you return a result. To add a condition besides `Ready`, read [Results and Status](results.md#adding-a-condition).

<a name="changing-nothing"></a>
## Changing nothing

A reconcile may run for a reason that needs no work, such as a status update. Return early with `operator.RequeueAfter` when the object is ready and nothing changed.

```go
// controllers/staticsite/reconcile.go
next := nextPoll(r, site)
if !r.HasSpecChanged() && r.IsReady() && time.Until(next) > 0 {
	return operator.RequeueAfter(time.Until(next))
}
```

`r.HasSpecChanged` is true when the spec changed since the last run. `r.IsReady` is true when the stored `Ready` condition is true. A result without `Apply` prunes nothing.

<a name="testing-reconciles"></a>
## Testing reconciles

Test the function without a cluster. `operatortest.Reconcile` runs it and returns an outcome. The outcome lists what the result applies, and it is filled the same way as in a cluster.

```go
// controllers/staticsite/reconcile_test.go
package staticsite_test

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan/operatortest"

	"staticsite-operator/controllers/staticsite"
	"staticsite-operator/services"
	"staticsite-operator/tests/factory"
)

func TestItAppliesAServiceAndADeploymentNamedAfterTheStaticSite(t *testing.T) {
	outcome := operatortest.Reconcile(t, staticsite.Reconcile, factory.StaticSite(), operatortest.WithServices(&services.Services{}))

	outcome.Applied[corev1.Service]("docs")
	outcome.Applied[appsv1.Deployment]("docs")
}
```

`outcome.Applied` fails the test when the object is not there. Give the objects that exist with `operatortest.WithOwned`, then check `outcome.Pruned[corev1.ConfigMap]()` to see what the result deletes.

The test changes the subject you give it, so read `site.Status` after the call to check the status. For a test that boots the whole operator, read [Testing](testing.md).

To learn more, check out the guide's section on [Results and Status](results.md).
