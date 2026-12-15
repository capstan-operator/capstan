# Reconciling

- [Introduction](#introduction)
- [Writing a reconcile](#writing-a-reconcile)
- [Building the objects](#building-the-objects)
    - [Names, namespaces and labels](#names-namespaces-and-labels)
    - [Leaving fields to someone else](#leaving-fields-to-someone-else)
- [Steps that can fail](#steps-that-can-fail)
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

A user writes what they want: a `Team` with two members and a quota of 2 CPUs. Your operator must make the cluster match. If it changes the cluster step by step, it has to remember what it did, and a crash in the middle leaves a mess.

The framework asks for the end state instead. Your reconcile returns the objects that must exist. The framework creates the ones that are missing, updates the ones that differ, and deletes the ones that you no longer list.

```go
// controllers/team/reconcile.go
package team

import (
	"github.com/capstan-operator/capstan"

	"team-operator/api/v1alpha1"
)

func Reconcile(r *operator.Request, team *v1alpha1.Team) *operator.Result {
	team.Status.Namespace = namespaceName(team.Name)

	return operator.Apply(
		namespace(team),
		roleBinding(team),
		resourceQuota(team),
		networkPolicy(team),
	)
}
```

The code is [`controllers/team/reconcile.go`](https://github.com/capstan-operator/examples/blob/0.x/team-operator/controllers/team/reconcile.go) of the team-operator example.

The function may run many times for the same object, so it must give the same result for the same input. To learn when the framework calls it, read [Object Lifecycle](lifecycle.md#handling-a-request).

<a name="writing-a-reconcile"></a>
## Writing a reconcile

A reconcile is a function with the signature `func(*operator.Request, *Kind) *operator.Result`. Register it with `c.Reconcile`, as [Controllers](controllers.md#registering-a-controller) shows.

The function does three things. It reads the spec of the subject and the objects around it. It builds the objects that must exist. It returns a result that says what to do with them.

```go
// controllers/team/reconcile.go
func Reconcile(r *operator.Request, team *v1alpha1.Team) *operator.Result {
	if ns := r.Owned[corev1.Namespace](); ns != nil && ns.Status.Phase == corev1.NamespaceTerminating {
		return operator.NotReady("NamespaceTerminating", "namespace %s is being deleted", ns.Name)
	}

	objects := []client.Object{namespace(team), roleBinding(team), resourceQuota(team), networkPolicy(team)}
	if team.Spec.PullSecret != "" {
		secret, err := pullSecret(r, team)
		if err != nil {
			return operator.Fail(err)
		}
		objects = append(objects, secret)
	}

	return operator.Apply(objects...)
}
```

An early return with `operator.NotReady` changes nothing in the cluster. It only writes the `Ready` condition. [Results and Status](results.md) explains the results.

Do not call the Kubernetes client. Reads come from the cache through the request, and writes leave only through the result.

<a name="building-the-objects"></a>
## Building the objects

An object is a normal Kubernetes type, such as `*corev1.ResourceQuota`. Write one small function for each object, in its own file. You may then test each one alone.

```go
// controllers/team/quota.go
package team

import (
	corev1 "k8s.io/api/core/v1"

	"team-operator/api/v1alpha1"
)

func resourceQuota(team *v1alpha1.Team) *corev1.ResourceQuota {
	return &corev1.ResourceQuota{
		Name:      "limits",
		Namespace: namespaceName(team.Name),
		Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{
			corev1.ResourceLimitsCPU:    team.Spec.Quota.CPU,
			corev1.ResourceLimitsMemory: team.Spec.Quota.Memory,
		}},
	}
}
```

The framework wraps no Kubernetes type. You use the real `rbacv1` and `corev1` types, and everything you know about them applies.

<a name="names-namespaces-and-labels"></a>
### Names, namespaces and labels

You may leave out the name, the namespace and the labels, and `operator.Apply` fills them in from the subject. The quota above sets its own name and namespace, because a `Team` is cluster-scoped and has no namespace to give. It leaves the labels out.

| Field | Left empty | The framework writes |
|---|---|---|
| Name | The name | The name of the subject |
| Namespace | The namespace | The namespace of the subject |
| Labels | No labels at all | The two labels that `operator.Labels` returns |

`operator.Labels(team)` returns `app.kubernetes.io/name` and `app.kubernetes.io/instance`. Use it for a selector, so the selector matches what the framework wrote.

Set a field yourself when you need another value. The `RoleBinding` is named `members`, so a second one for the admins of the team needs its own name.

<a name="leaving-fields-to-someone-else"></a>
### Leaving fields to someone else

The framework uses server-side apply. A field you do not set is not yours, so you never undo what another controller wrote there.

This matters when a cluster admin tunes a value by hand. If you set the pod limit on every run, you undo each change that the admin makes. Leave the field out when someone else manages it.

```go
// controllers/team/quota.go
func resourceQuota(team *v1alpha1.Team) *corev1.ResourceQuota {
	quota := &corev1.ResourceQuota{
		Name:      "limits",
		Namespace: namespaceName(team.Name),
		Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{
			corev1.ResourceLimitsCPU:    team.Spec.Quota.CPU,
			corev1.ResourceLimitsMemory: team.Spec.Quota.Memory,
		}},
	}
	if team.Spec.Quota.Pods > 0 {
		quota.Spec.Hard[corev1.ResourcePods] = *resource.NewQuantity(int64(team.Spec.Quota.Pods), resource.DecimalSI)
	}

	return quota
}
```

Here the spec has a `Quota.Pods` field. When it is above zero, the operator sets the pod limit. When it is zero, the admin owns the field.

<a name="steps-that-can-fail"></a>
## Steps that can fail

A reconcile never loops over writes. It loops to build the objects, and it returns them in the result. The framework applies them and reports each failure, as [Results and Status](results.md) explains. A step that can fail is a different case: parsing a value of the spec, a call to an outside API, or [an exec in a pod](exec.md). It returns an error, and the reconcile must handle it.

To stop at the first error, return from the loop with `operator.Fail`. The framework retries with backoff, and it applies nothing from this run.

```go
// controllers/team/reconcile.go
objects := []client.Object{namespace(team)}
for _, member := range team.Spec.Members {
	binding, err := memberBinding(team, member)
	if err != nil {
		return operator.Fail(err)
	}
	objects = append(objects, binding)
}

return operator.Apply(objects...)
```

To report every failure, run every item first. Collect the errors, then fail once with `errors.Join`. It drops the nil errors, so the user sees one error for each member that failed.

```go
// controllers/team/reconcile.go
var errs []error
objects := []client.Object{namespace(team)}
for _, member := range team.Spec.Members {
	binding, err := memberBinding(team, member)
	if err != nil {
		errs = append(errs, err)
		continue
	}
	objects = append(objects, binding)
}
if len(errs) > 0 {
	return operator.Fail(errors.Join(errs...))
}

return operator.Apply(objects...)
```

A remote source with pages is a third case. Write it as an `iter.Seq2[T, error]`, and read it with `range`. Each page is fetched when the loop asks for it. A `return` or a `break` stops the fetching.

```go
// controllers/team/repositories.go
func repositories(r *operator.Request, team *v1alpha1.Team) iter.Seq2[Repository, error] {
	return func(yield func(Repository, error) bool) {
		for page := 1; ; page++ {
			batch, more, err := listRepositories(r, team.Name, page)
			if err != nil {
				yield(Repository{}, err)
				return
			}
			for _, repository := range batch {
				if !yield(repository, nil) {
					return
				}
			}
			if !more {
				return
			}
		}
	}
}
```

```go
// controllers/team/reconcile.go
for repository, err := range repositories(r, team) {
	if err != nil {
		return operator.Fail(err)
	}
	objects = append(objects, repositoryWebhook(team, repository))
}
```

For a filter or a split over steps that cannot fail, the standard `slices` and `maps` packages cover most loops. [`github.com/mpyw/collect`](https://github.com/mpyw/collect) is an option.

<a name="applying-objects"></a>
## Applying objects

`operator.Apply` takes any number of objects. For each one, the framework creates it when it is missing and updates it when it differs. An object that is already right is not changed.

After it applies, the framework checks each object and writes the `Ready` condition on the subject. [Results and Status](results.md#computing-ready) explains how.

<a name="owner-references"></a>
### Owner references

`operator.Apply` makes the subject the owner of each object. When the user deletes a `Team`, Kubernetes deletes the Namespace with it, and the namespace takes everything inside. Your operator does nothing for this.

Declare each kind that you apply with `Owns` on the controller. Without it, the framework does not see the objects of that kind, and it cannot prune them.

<a name="pruning"></a>
### Pruning

Only `operator.Apply` prunes. After it applies, the framework deletes the owned objects that you did not list. Say a `Team` drops its `pullSecret`. You leave the Secret out, and the framework deletes it.

```go
// controllers/team/reconcile.go
return operator.Apply(namespace(team), roleBinding(team), resourceQuota(team), networkPolicy(team))
```

`operator.Apply()` with no objects deletes every owned object.

A result that is not ready never prunes. If you return `operator.Apply(...).NotReady(...)`, nothing is deleted. A result with no `Apply`, such as `operator.NotReady(...)`, changes nothing but the status.

<a name="keeping-objects-you-stop-applying"></a>
### Keeping objects you stop applying

Add `Keep` when you want the objects to stay. This is useful for data that must outlive the setting that made it.

```go
// controllers/team/reconcile.go
return operator.Apply(objects...).Keep()
```

`Keep` stops the pruning of this one `Apply`. The next run prunes again, unless it also calls `Keep`.

<a name="objects-that-belong-to-someone-else"></a>
### Objects that belong to someone else

When an object with the same name exists, and the subject does not own it, the framework does not touch it. The reconcile fails with `operator.ErrOwnershipConflict`, and the framework retries with backoff.

This protects you from a name clash. A `Namespace` named `team-alpha` that an admin made by hand is never taken over. The error wraps `operator.ErrOwnershipConflict`, and no condition is written.

To change an object that you do not own on purpose, use a patch. [Results and Status](results.md#patching-objects-you-do-not-own) shows how.

<a name="applying-objects-that-outlive-the-subject"></a>
## Applying objects that outlive the subject

Some objects must stay when the subject is deleted. The audit record of a team, a ConfigMap in `platform-system`, is one. Use `operator.ApplyDetached` for them. The framework applies them without an owner reference and never prunes them.

```go
// controllers/team/reconcile.go
return operator.ApplyDetached(auditRecord(r, team))
```

The framework still counts a detached object in the `Ready` condition. It gives it the same name, namespace and labels as an owned object.

<a name="deleting-objects"></a>
## Deleting objects

Owned objects go away on their own. Use `operator.Delete` for an object that you do not own, such as the audit record you made earlier with `ApplyDetached`.

```go
// controllers/team/finalize.go
return operator.Delete(auditRecord(r, team)).Release()
```

An object that is already gone is skipped. This is most often used in a finalizer, as [Controllers](controllers.md#cleaning-up-on-delete) shows.

<a name="owning-objects-of-a-cluster-scoped-resource"></a>
## Owning objects of a cluster-scoped resource

A cluster-scoped subject, such as a `Team`, has no namespace to give to its objects. Set the namespace on each namespaced object yourself.

```go
// controllers/team/reconcile.go
func Reconcile(r *operator.Request, team *v1alpha1.Team) *operator.Result {
	return operator.Apply(
		&corev1.Namespace{Name: namespaceName(team.Name)},
		&corev1.ResourceQuota{Name: "limits", Namespace: namespaceName(team.Name)},
	)
}
```

The namespace itself is cluster-scoped, so it needs none. The quota is namespaced, so it needs one. When you forget it, the reconcile fails with an error that names the object.

<a name="writing-the-status"></a>
## Writing the status

Change the status on the subject. The framework writes it after the result is applied, when it differs from what the framework read.

```go
// controllers/team/reconcile.go
team.Status.Namespace = namespaceName(team.Name)

return operator.Apply(namespace(team), roleBinding(team), resourceQuota(team), networkPolicy(team))
```

There is no call to update the status. The framework also writes `Ready`, `ObservedGeneration` and `Selector`. Never set them yourself.

The framework writes nothing when the reconcile returns an error that is not a condition. Set the fields before you return a result. To add a condition besides `Ready`, read [Results and Status](results.md#adding-a-condition).

<a name="changing-nothing"></a>
## Changing nothing

A reconcile may run for a reason that needs no work, such as a status update. Return early with `operator.RequeueAfter` when the object is ready and nothing changed.

```go
// controllers/team/reconcile.go
if !r.HasSpecChanged() && r.IsReady() {
	return operator.RequeueAfter(time.Hour)
}
```

`r.HasSpecChanged` is true when the spec changed since the last run. `r.IsReady` is true when the stored `Ready` condition is true. A result without `Apply` prunes nothing.

<a name="testing-reconciles"></a>
## Testing reconciles

Test the function without a cluster. `operatortest.Reconcile` runs it and returns an outcome. The outcome lists what the result applies, and it is filled the same way as in a cluster.

```go
// controllers/team/reconcile_test.go
package team_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan/operatortest"

	"team-operator/api/v1alpha1"
	"team-operator/controllers/team"
	"team-operator/tests/factory"
)

func reconcile(t *testing.T, modify ...func(*v1alpha1.Team)) (*v1alpha1.Team, *operatortest.Outcome) {
	t.Helper()
	subject := factory.Team(modify...)

	return subject, operatortest.Reconcile(t, team.Reconcile, subject)
}

func TestATeamGetsANamespaceNamedAfterItAndSaysSoInItsStatus(t *testing.T) {
	subject, outcome := reconcile(t)

	outcome.Applied[corev1.Namespace]("team-alpha")
	if subject.Status.Namespace != "team-alpha" {
		t.Errorf("Status.Namespace = %q, want %q", subject.Status.Namespace, "team-alpha")
	}
}
```

`outcome.Applied` fails the test when the object is not there. Give the objects that exist with `operatortest.WithOwned`, then check `outcome.Pruned[corev1.Secret]()` to see what the result deletes.

The test changes the subject you give it, so read `subject.Status` after the call to check the status, as the test above does. For a test that boots the whole operator, read [Testing](testing.md).

To learn more, check out the guide's section on [Results and Status](results.md).
