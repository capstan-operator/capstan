# Controllers

- [Introduction](#introduction)
- [Registering a controller](#registering-a-controller)
- [Declaring the kinds a controller uses](#declaring-the-kinds-a-controller-uses)
    - [Owned kinds](#owned-kinds)
    - [Reading other kinds](#reading-other-kinds)
    - [Watching what you read](#watching-what-you-read)
    - [Patching objects you do not own](#patching-objects-you-do-not-own)
- [Cleaning up on delete](#cleaning-up-on-delete)
- [Setting concurrency](#setting-concurrency)
    - [Sharing settings with a group](#sharing-settings-with-a-group)
- [Polling an outside system](#polling-an-outside-system)
- [Reconciling only some objects](#reconciling-only-some-objects)
- [Running commands in pods](#running-commands-in-pods)
- [Available declarations](#available-declarations)
- [Testing controllers](#testing-controllers)

<a name="introduction"></a>
## Introduction

An operator watches objects and makes the cluster match what they say. The code that does this for one kind is a controller. In this framework, a controller is a plain Go function.

The function takes the [request](request.md) and the object, and it returns a result. The framework calls it each time the object, or something it uses, changes.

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

The kind comes from the second argument, so you never name it twice. The `Team` controller above is the one of the [team-operator example](https://github.com/capstan-operator/examples/tree/0.x/team-operator). To learn what the function does, read [Reconciling](reconciling.md).

<a name="registering-a-controller"></a>
## Registering a controller

Every controller is listed in one file, `controllers/controllers.go`. You see all that your operator does in one place. The framework does not discover controllers by itself.

```go
// controllers/controllers.go
package controllers

import (
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"

	"github.com/capstan-operator/capstan"

	"team-operator/controllers/team"
)

func Controllers(c *operator.Router, cfg *operator.Config) {
	c.Reconcile(team.Reconcile).
		Owns[corev1.Namespace]().
		Owns[rbacv1.RoleBinding]().
		Owns[corev1.ResourceQuota]().
		Owns[networkingv1.NetworkPolicy]()
}
```

This is [`controllers/controllers.go`](https://github.com/capstan-operator/examples/blob/0.x/team-operator/controllers/controllers.go) of the example. `bootstrap/app.go` passes this function in `operator.Options`. The `make:resource` command adds the `c.Reconcile` line for you.

`c.Reconcile` returns the controller, so you chain the declarations of the next section on it. The router also takes webhooks in the same file. To learn how, read [Webhooks](webhooks.md).

<a name="declaring-the-kinds-a-controller-uses"></a>
## Declaring the kinds a controller uses

A controller touches other kinds than its own. You declare each one. The framework needs the list for three jobs. It watches the right objects, it builds the permissions in `capstan build`, and it refuses a read you did not declare.

<a name="owned-kinds"></a>
### Owned kinds

Use `Owns` for each kind that the reconcile applies. The framework sets the subject as owner of what you apply. A change to an owned object runs the reconcile again.

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).
	Owns[corev1.Namespace]().
	Owns[rbacv1.RoleBinding]().
	Owns[corev1.ResourceQuota]().
	Owns[networkingv1.NetworkPolicy]()
```

Owned objects are also what `r.Owned[corev1.Namespace]()` returns, and what the framework deletes when you stop applying them. Declare every kind that you pass to `operator.Apply`.

<a name="reading-other-kinds"></a>
### Reading other kinds

Use `Reads` for a kind that the reconcile reads but does not own. The read comes from the cache of the framework. A change to such an object does not run the reconcile again.

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).
	Owns[corev1.Namespace]().
	Reads[rbacv1.ClusterRole]()
```

Here the reconcile checks with `r.Exists[rbacv1.ClusterRole]("edit")` that the role of the members exists. The cluster admin owns that role.

A read of a kind you did not declare returns an error that tells you to add `Reads` or `Watches`. To learn how to read, check out [Reading Objects](reading.md).

<a name="watching-what-you-read"></a>
### Watching what you read

Use `Watches` when a change to the object must run the reconcile again. The user may point a `Team` at a Secret with a registry pull secret, and a new secret must reach the namespace of the team.

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).
	Owns[corev1.Namespace]().
	Watches[corev1.Secret]()
```

The framework records what each run reads with `r.Get`, `r.Require`, `r.Exists` and `r.List`. A change runs again only the objects that read it last time. A missing object that you asked for counts too, so creating it runs the reconcile again.

A kind that you read with `r.List` runs the objects that listed it on any change of that kind in the namespace they listed. A cluster-scoped subject such as a `Team` lists all namespaces.

<a name="patching-objects-you-do-not-own"></a>
### Patching objects you do not own

Use `Patches` for a kind that you change but do not own. The Team example adds a line for each team to a shared ConfigMap that lists all teams. The cluster admin owns the ConfigMap, not the operator.

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).
	Owns[corev1.Namespace]().
	Patches[corev1.ConfigMap]().
	Watches[corev1.ConfigMap]()
```

`Patches` includes `Reads`. You add `Watches` when a change to the ConfigMap must run the reconcile again. To learn how to return the patch, read [Results and Status](results.md#patching-objects-you-do-not-own).

<a name="cleaning-up-on-delete"></a>
## Cleaning up on delete

Objects you own go away with the subject. A thing outside the cluster does not. The `team-operator` example needs no finalizer, because deleting a `Team` deletes its namespace through the owner reference. Say the company also keeps a directory that lists each team. Use `Finalize` to remove the team from it, and its [audit record](reconciling.md#applying-objects-that-outlive-the-subject), while the subject is being deleted.

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).Finalize(team.Finalize)
```

```go
// controllers/team/finalize.go
func Finalize(r *operator.Request, team *v1alpha1.Team) *operator.Result {
	if err := services.From(r).Forget(r, team.Name); err != nil {
		return operator.Fail(err)
	}

	return operator.Delete(auditRecord(r, team)).Release()
}
```

The framework adds a finalizer to each object before the first reconcile. When the user deletes the object, the framework calls your function instead of the reconcile. The object stays until the function returns `operator.Release()`.

`Finalize` panics when its function takes another kind than the controller. To learn about deletion, read [Object Lifecycle](lifecycle.md#deleting-an-object).

<a name="setting-concurrency"></a>
## Setting concurrency

A controller reconciles one object at a time. Set a higher number for a controller whose reconcile mostly waits.

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).Concurrency(5)
```

Several objects of one kind then run together. The framework never runs the same object twice at once.

For every controller, set `cfg.Controllers.Concurrency` with `Options.Configure`. A number on one controller wins over it.

```go
// bootstrap/app.go
Configure: func(cfg *operator.Config) {
	cfg.Controllers.Concurrency = 4
},
```

<a name="sharing-settings-with-a-group"></a>
### Sharing settings with a group

`c.Concurrency(n)` also returns a router. Use it with `c.Group` to give a number to several controllers.

```go
// controllers/controllers.go
c.Concurrency(4).Group(func(c *operator.Router) {
	c.Reconcile(team.Reconcile)
	c.Reconcile(pullsecret.Reconcile)
})
```

<a name="polling-an-outside-system"></a>
## Polling an outside system

The truth of some kinds lives outside the cluster, such as the list of people in a company directory. No event tells you when it changes. Use `Every` to run the reconcile again after each run.

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).Every(10 * time.Minute)
```

A `RequeueAfter` on a result wins for its object. A `NotReady` result that carries an error retries with backoff instead. To learn more, read [Polling](polling.md).

<a name="reconciling-only-some-objects"></a>
## Reconciling only some objects

A controller reconciles every object of its kind by default. Use `Matching` to reconcile only the objects whose labels match a selector. It takes the same syntax as `kubectl get -l`.

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).Matching("env=prod,tier!=sandbox")
```

Use `MatchingAnnotations` for annotations. Every key must be present with that value. An empty value means any value.

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).MatchingAnnotations(map[string]string{"owner": "platform", "managed": ""})
```

You can use both. An object must match all of them. A selector that does not parse stops the operator at startup, with the selector in the message.

An object that stops matching is no longer reconciled. This holds for changes, for `Every` and for `operator.Wake` too. The cache still holds every object, so the filter does not save memory.

An object that carries the finalizer of the controller is still finalized when it is deleted, even if it does not match. Without this, the delete would hang.

`operatortest.Reconcile` runs the function on the object you give it and does not apply the filter. Test the filter with `tests.New`, against a real API server.

<a name="running-commands-in-pods"></a>
## Running commands in pods

A reconcile may run a command in a pod with `r.Exec`. Declare it with `Execs()` on the controller, so `capstan build` adds the `pods/exec` permission.

`r.Exec` runs in the namespace of the subject. A cluster-scoped `Team` has none, so its controller cannot use it. Without `Execs()`, `r.Exec` returns an error. To learn how to run a command, read [Running Commands in Pods](exec.md).

<a name="available-declarations"></a>
## Available declarations

| Call | The reconcile | A change to the object |
|---|---|---|
| `Owns[T]()` | Applies it, and the framework prunes it | Runs the reconcile again |
| `Reads[T]()` | Reads it from the cache | Does nothing |
| `Watches[T]()` | Reads it from the cache | Runs again the objects that read it |
| `Patches[T]()` | Reads it, and patches it with `Result.Patch` | Does nothing |
| `Finalize(fn)` | Runs `fn` while the subject is deleted | Not applicable |
| `Every(d)` | Runs again `d` after each run | Not applicable |
| `Concurrency(n)` | Runs `n` objects at once | Not applicable |
| `Matching(selector)` | Reconciles only the objects whose labels match | Objects that do not match are ignored |
| `MatchingAnnotations(want)` | Reconciles only the objects that carry the annotations | Objects that do not match are ignored |
| `Index[T](name, fn)` | Reads `T` from the cache, and finds it with `r.ListBy` | Does nothing |
| `Execs()` | May run commands in pods | Not applicable |
| `ReadsKind(gvk...)` | Reads the kinds without a Go type from the cache | Does nothing |
| `WatchesKind(gvk...)` | Reads the kinds without a Go type from the cache | Runs again the objects that read it |
| `ReadsAllKinds()` | Reads any kind from the API server | Does nothing |
| `ReadsLogs()` | May read pod logs | Not applicable |
| `Members()` | Enables `r.Members()`, `r.Member` and `operator.To` | Runs again when members change |
| `OwnsInMembers[T]()` | Applies `T` to member clusters, and prunes it | Runs the reconcile again |

`ReadsKind`, `ReadsAllKinds` and `ReadsLogs` exist on the handlers of `Validate` and `Mutate` too. See [Webhooks](webhooks.md#reading-the-cluster).

For reading objects and pod logs in member clusters (`ReadsInMembers`, `WatchesInMembers`, `ReadsKindInMembers`, `WatchesKindInMembers`, `ReadsLogsInMembers`), see [Multiple clusters](multicluster.md#declaring-what-you-read).

<a name="testing-controllers"></a>
## Testing controllers

Test the wiring against a real API server. `tests.New` boots the same `Options` as the binary, so a missing declaration fails the test.

```go
// tests/feature/team_test.go
package feature_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"team-operator/api/v1alpha1"
	"team-operator/tests"
	"team-operator/tests/factory"
)

func named(name string) func(*v1alpha1.Team) {
	return func(team *v1alpha1.Team) { team.Name = name }
}

func TestATeamCreatesItsFourObjectsOwnedByIt(t *testing.T) {
	cluster := tests.New(t)

	cluster.Create(factory.Team(named("owner")))

	team := cluster.Get[v1alpha1.Team]("owner")
	owned := map[string]metav1.Object{
		"Namespace":     cluster.Get[corev1.Namespace]("team-owner"),
		"RoleBinding":   cluster.GetIn[rbacv1.RoleBinding]("team-owner", "members"),
		"ResourceQuota": cluster.GetIn[corev1.ResourceQuota]("team-owner", "limits"),
		"NetworkPolicy": cluster.GetIn[networkingv1.NetworkPolicy]("team-owner", "ingress"),
	}
	for kind, obj := range owned {
		if !metav1.IsControlledBy(obj, team) {
			t.Errorf("%s is not controlled by the Team, owners = %v", kind, obj.GetOwnerReferences())
		}
	}
}
```

`cluster.Get` waits until the object exists. To test the function alone, without a cluster, use `operatortest.Reconcile`, as [Testing](testing.md) shows. The example keeps this test, and others, in [`tests/feature/team_test.go`](https://github.com/capstan-operator/examples/blob/0.x/team-operator/tests/feature/team_test.go).

To learn more, check out the guide's section on [Reconciling](reconciling.md).
