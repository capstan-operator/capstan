# Webhooks

- [Introduction](#introduction)
- [Validating objects](#validating-objects)
    - [Refusing a field](#refusing-a-field)
    - [Reading the cluster](#reading-the-cluster)
- [Choosing the operations](#choosing-the-operations)
- [Validating deletes](#validating-deletes)
    - [Recording who asked](#recording-who-asked)
    - [Dry runs](#dry-runs)
- [Changing objects before they are stored](#changing-objects-before-they-are-stored)
- [Several handlers for one kind](#several-handlers-for-one-kind)
- [The order of admission](#the-order-of-admission)
- [Webhooks on built-in kinds](#webhooks-on-built-in-kinds)
    - [Choosing the objects](#choosing-the-objects)
    - [How webhooks stay safe](#how-webhooks-stay-safe)
- [Available selectors](#available-selectors)
- [Testing webhooks](#testing-webhooks)

<a name="introduction"></a>
## Introduction

[`Rules()`](rules.md#available-rules) checks a field against a fixed rule. It cannot read the cluster, and it cannot change what the API server stores. A Team whose namespace exists already needs a different check: the operator must refuse it. A Team that names no cost center needs a different fix: the operator writes the cost center it runs for.

Webhooks do this work. A `Validate` handler may refuse an object. A `Mutate` handler may change it. Both are plain functions, and you list them next to your controllers:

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
	c.Mutate(team.DefaultCostCenter)
	c.Validate(team.RejectTakenNamespace)
}
```

The kind comes from the signature of each handler, as it does for `c.Reconcile`. The framework serves the handlers itself. It makes and renews its own certificate, so you do not need cert-manager. `capstan build` writes the webhook configurations to `deploy/webhooks/`, and only for the handlers you use.

> [!NOTE]
> An operator with webhooks needs the webhook port and two or more replicas. `capstan about` shows both. See [deployment](deployment.md) for how to set them.

<a name="validating-objects"></a>
## Validating objects

A `Validate` handler takes the request, the new object and the old one. It returns an error to refuse the object, or `nil` to accept it. On create, `old` is `nil`. On update, it is the stored object.

The framework calls the handler on every create and update of the kind. [`OnDelete`](#validating-deletes) adds deletes. Use [`Rules()`](rules.md#available-rules) for each check on the spec that does not read the cluster. Use `Validate` when the check needs the name, the old object or the cluster.

<a name="refusing-a-field"></a>
### Refusing a field

`operator.Invalid` builds an error about one field. It takes the path of the field and a message, written like `fmt.Sprintf`:

```go
// controllers/team/validate.go
package team

import (
	"fmt"

	"github.com/capstan-operator/capstan"

	"team-operator/api/v1alpha1"
)

func RejectDuplicateMembers(r *operator.Request, team, old *v1alpha1.Team) error {
	seen := map[string]bool{}
	for i, member := range team.Spec.Members {
		if seen[member] {
			return operator.Invalid(fmt.Sprintf("spec.members[%d]", i), "%s is listed twice", member)
		}
		seen[member] = true
	}

	return nil
}
```

`kubectl apply` then fails with `spec.members[1]: ada@acme.io is listed twice` in its error. The framework replaces any value that came from a Secret with `[redacted]` in the message.

Any other error also refuses the object. It names no field, so prefer `operator.Invalid`.

The name of an object is a field too. The name of a team becomes part of a namespace name, and an admin may have made that namespace by hand. This handler refuses a new team whose namespace exists already:

```go
// controllers/team/validate.go
func RejectTakenNamespace(r *operator.Request, team, old *v1alpha1.Team) error {
	if old != nil || !r.Exists[corev1.Namespace](namespaceName(team.Name)) {
		return nil
	}

	return operator.Invalid("metadata.name", "namespace %s exists already", namespaceName(team.Name))
}
```

The handler may compare the new object with `old`. This one refuses a Team whose CPU quota goes down by more than half:

```go
// controllers/team/validate.go
func LimitQuotaCut(r *operator.Request, team, old *v1alpha1.Team) error {
	if old == nil {
		return nil
	}
	oldCPU, newCPU := old.Spec.Quota.CPU.MilliValue(), team.Spec.Quota.CPU.MilliValue()
	if oldCPU-newCPU > oldCPU/2 {
		return operator.Invalid("spec.quota.cpu", "cannot go down from %s to %s at once", old.Spec.Quota.CPU.String(), team.Spec.Quota.CPU.String())
	}

	return nil
}
```

<a name="reading-the-cluster"></a>
### Reading the cluster

A webhook reads the cluster with `r.Exists`, `r.Get`, `r.Require` and `r.List`, as a reconcile does. Reads come from the informer cache. See [the request in webhooks](request.md#the-request-in-webhooks) for how they work.

A handler may only read a kind that the operator declared. The `Owns`, `Reads`, `Patches` and `Watches` calls on a controller [declare a kind](reading.md#declaring-what-you-read) for every handler. In the example above, `Owns[corev1.Namespace]()` declares the kind that `RejectTakenNamespace` reads. When no controller declares the kind, declare it on the webhook with `Reads`. A handler that checks the teams in `allowFrom` reads `Team` objects:

```go
// controllers/controllers.go
c.Validate(team.RequireAllowedTeams).Reads[v1alpha1.Team]()
```

A read of a kind that nobody declared refuses the object with an error that says the kind is not declared. A webhook cannot run commands in pods: `r.Exec` always fails there.

A Team namespace may get its certificates from a `ClusterIssuer` that cert-manager keeps, a kind your operator has no Go type for. `r.GetKind` and `r.ListKind` read it as an `unstructured.Unstructured`. Declare the kind on the webhook with `ReadsKind`:

```go
// controllers/controllers.go
var clusterIssuer = schema.GroupVersionKind{Group: "cert-manager.io", Version: "v1", Kind: "ClusterIssuer"}

c.Validate(team.RequireIssuer).ReadsKind(clusterIssuer)
```

`ReadsKind` reads the kind from the cache. `ReadsAllKinds` reads any kind from the API server without a cache, so each read costs a request. It makes `capstan build` give the operator `get`, `list` and `watch` on every resource in every group, cluster-wide, and print a warning. Prefer `ReadsKind`.

`ReadsLogs` lets the handler call `r.Logs`:

```go
// controllers/controllers.go
c.Validate(team.RefuseWhileOnboardingFails).ReadsLogs()
```

`capstan build` writes the RBAC rules of these calls, as it does for a controller. A call to `r.GetKind`, `r.ListKind` or `r.Logs` that nobody declared refuses the object with an error that says what to add.

A webhook must answer before the API server gives up, after 10 seconds. The framework stops every read of a handler 1 second before that. `r.Logs` in a webhook reads at most 1 MiB, even when you pass a larger `operator.LogLimitBytes`. A tail keeps the read short. See [reading pod logs](reading.md#reading-pod-logs).

The framework hides the value of every Secret that a handler reads, in the refusal as in a reconcile.

<a name="choosing-the-operations"></a>
## Choosing the operations

A webhook runs on create and update by default. Three calls on the handler choose the operations instead:

| Call | The handler runs on |
|---|---|
| none | Create and update |
| `OnCreate()` | Create |
| `OnUpdate()` | Update |
| `OnDelete()` | Delete |

Combine them to add operations. `OnCreate().OnDelete()` runs on create and delete, and `OnCreate().OnUpdate().OnDelete()` on all three:

```go
// controllers/controllers.go
c.Validate(team.RejectTakenNamespace).OnCreate()
c.Validate(team.RecordDeleteRequest).OnDelete()
```

On create, `old` is `nil`. On delete, `obj` is `nil` and `old` is the object that the API server is about to remove. A handler that runs on more than one operation reads `r.Operation()` to tell them apart. It returns `admissionv1.Create`, `admissionv1.Update` or `admissionv1.Delete` from `k8s.io/api/admission/v1`:

```go
// controllers/team/validate.go
func Guard(r *operator.Request, team, old *v1alpha1.Team) error {
	if r.Operation() == admissionv1.Delete {
		return operator.Invalid("metadata.name", "%s cannot be deleted", old.Name)
	}

	return nil
}
```

A handler without these calls never sees a delete, so its `obj` is never `nil`. Handlers with different operations get a webhook each, as handlers with different [selectors](#choosing-the-objects) do.

`Mutate` handlers take `OnCreate` and `OnUpdate`, with the same rule. `OnDelete` on a `Mutate` handler is an error: `capstan build` fails, and so does the operator at startup. An object that is deleted cannot be changed, so use `Validate`.

<a name="validating-deletes"></a>
## Validating deletes

`OnDelete` makes a `Validate` handler run when an object is deleted. Return an error to refuse the delete. `kubectl delete` then fails with your message:

```go
// controllers/storage/validate.go
func RefuseWhileInUse(r *operator.Request, bucket, old *v1.Bucket) error {
	if len(r.List[v1.Volume](nil)) > 0 {
		return operator.Invalid("metadata.name", "bucket %s still has volumes", old.Name)
	}

	return nil
}
```

```go
// controllers/controllers.go
c.Validate(storage.RefuseWhileInUse).OnDelete()
```

A finalizer cleans up after a delete. A delete webhook decides whether the delete may start. The deployed operator registers its webhook with `failurePolicy: Fail`. If the operator is down, the API server refuses the delete of your own kinds. [`capstan dev`](development.md#webhooks-in-a-local-run) removes its webhook configurations when it stops, so deletes pass while it is stopped.

A delete of a namespace and the cascade of the garbage collector call the webhook as well. The user is then the service account of the controller that sends the delete, for example `system:serviceaccount:kube-system:namespace-controller` or `system:serviceaccount:kube-system:generic-garbage-collector`. The human who deleted the namespace is only in the cluster audit log.

<a name="recording-who-asked"></a>
### Recording who asked

`r.User()` returns who sent the request, as the API server authenticated them: the name, the groups, the UID and the extra values. A service account has the name `system:serviceaccount:<namespace>:<name>`. `r.User()` works in every `Validate` and `Mutate` handler, and is empty outside a webhook.

`r.Event` records a Kubernetes Event on the object. This handler keeps a record of the requester, which a health-data audit may ask for:

```go
// controllers/storage/validate.go
func RecordDeleteRequest(r *operator.Request, bucket, old *v1.Bucket) error {
	user := r.User()
	r.Event(operator.Normal, "DeleteRequested", "%s asked to delete bucket %s (groups: %s)", user.Username, old.Name, strings.Join(user.Groups, ", "))

	return nil
}
```

```go
// controllers/controllers.go
c.Validate(storage.RecordDeleteRequest).OnDelete()
```

The framework records the events when the handlers return, also when a handler refuses the delete. `kubectl describe bucket archive` lists the event while the object exists. Events expire after an hour by default, and they go with the object. The cluster audit log of the API server is the other source of truth: it records every delete with its user, whatever the operator does. Keep the audit log for the long term, and use the events for what the operator knows.

The framework also writes one log line for each event, at info level, before it creates the event. The log line is always written, so the record stays when the event cannot be created:

```
level=INFO msg="event recorded by a webhook" reason=DeleteRequested message="..." kind=Bucket namespace=team2 name=archive user=system:serviceaccount:kube-system:namespace-controller groups="[system:serviceaccounts ...]" operation=DELETE dry_run=false
```

An event cannot be created in a namespace that is being deleted. When a namespace delete calls the webhook, the framework creates the event in the namespace of the operator instead. The event keeps the reference to the object, so `kubectl get events -n <operator-namespace>` lists it. A `--watch-namespace` deploy gets a Role in the operator namespace for this. The framework drops the event, and the log line, on a dry run.

<a name="dry-runs"></a>
### Dry runs

`kubectl delete --dry-run=server` calls the webhook but removes nothing. A webhook that records something would then record a delete that never happens. So `OnDelete` declares the side effects of the webhook as `NoneOnDryRun`, and the framework drops every event that a handler records with `r.Event` when the request is a dry run. `r.DryRun()` tells a handler that it runs in a dry run, so it can skip any other record that it keeps:

```go
// controllers/storage/validate.go
if !r.DryRun() {
	services.From(r).Audit.Record(user.Username, old.Name)
}
```

<a name="changing-objects-before-they-are-stored"></a>
## Changing objects before they are stored

A `Mutate` handler takes the request and the new object. It changes the object in place and returns nothing. The API server stores the changed object.

This handler writes the cost center of the operator into each Team that names none:

```go
// controllers/team/mutate.go
package team

import (
	"github.com/capstan-operator/capstan"

	"team-operator/api/v1alpha1"
	"team-operator/services"
)

func DefaultCostCenter(r *operator.Request, team *v1alpha1.Team) {
	if team.Spec.CostCenter == "" {
		team.Spec.CostCenter = services.From(r).CostCenter
	}
}
```

The user applies a Team with `spec: {members: [ada@acme.io]}`. The API server stores `spec: {members: [ada@acme.io], costCenter: cc-4200}`. A later change to the cost center of the operator reaches new teams only, never the ones that exist.

[`schema.Default`](rules.md#available-rules) cannot do this. `capstan build` writes its value into the CRD, so it cannot follow a [service](services.md#using-services) or a [setting](settings.md) that changes after the build.

A handler that changes nothing leaves the object as it was sent. `Mutate` has no error to return. To refuse an object, use `Validate`.

<a name="several-handlers-for-one-kind"></a>
## Several handlers for one kind

You may add as many handlers for a kind as you need:

```go
// controllers/controllers.go
c.Mutate(team.LowercaseMembers)
c.Mutate(team.DefaultCostCenter)
c.Validate(team.RejectDuplicateMembers)
c.Validate(team.RejectTakenNamespace)
c.Validate(team.LimitQuotaCut)
```

`Mutate` handlers run in the order of their lines. Each one sees the changes of the one before. All `Validate` handlers run, and the user gets every error in one message, not only the first.

Handlers with the same selectors share one webhook. Handlers with different [selectors](#choosing-the-objects) get a webhook each, and the API server decides the order between those.

<a name="the-order-of-admission"></a>
## The order of admission

For each create or update, the API server runs these steps in this order:

1. `schema.Default` fills empty fields.
2. `c.Mutate` handlers change the object.
3. `Rules()` and CEL check it.
4. `c.Validate` handlers may refuse it.
5. The API server stores the object, and `kubectl apply` returns.
6. `c.Reconcile` runs later, from the watch.

A delete runs only the `Validate` handlers that [opt in](#validating-deletes) with `OnDelete`. Clean up in a finalizer. See [the object lifecycle](lifecycle.md#admitting-an-object) for the whole path of a request.

<a name="webhooks-on-built-in-kinds"></a>
## Webhooks on built-in kinds

A webhook is not limited to your own kinds. A handler for `corev1.Pod`, `appsv1.Deployment` or any other type registered with the Kubernetes scheme works the same way. This handler adds a `proxy` container to a Pod:

```go
// controllers/sidecar/inject.go
package sidecar

import (
	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/kube"

	"team-operator/services"
)

func Inject(r *operator.Request, pod *corev1.Pod) {
	if kube.HasContainer(pod, "proxy") {
		return
	}
	pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{
		Name:  "proxy",
		Image: services.From(r).ProxyImage,
	})
}
```

Keep it in its own package, such as `controllers/sidecar/`, and add one line to `controllers.go`. The [kube helpers](helpers.md) read and change the Kubernetes types.

<a name="choosing-the-objects"></a>
### Choosing the objects

A handler on a built-in kind must say which objects it wants. Without a selector, it would run for every object of its kind in the cluster. So `capstan build` fails with an error that names the handler.

`WhereLabel` selects objects by their own labels:

```go
// controllers/controllers.go
c.Mutate(sidecar.Inject).WhereLabel("sidecar.acme.io/inject", "true")
```

`WhereNamespaceLabel` selects objects by the labels of their namespace:

```go
// controllers/controllers.go
c.Mutate(sidecar.Inject).WhereNamespaceLabel("sidecar.acme.io/inject", "enabled")
```

When you call several of them on one handler, an object must match all of them. The API server applies the selectors before it calls the operator, so objects that do not match cost nothing. `c.Validate` works on built-in kinds in the same way.

<a name="how-webhooks-stay-safe"></a>
### How webhooks stay safe

A broken webhook on a built-in kind can stop a cluster from starting Pods. The framework sets the safe values for you:

| Setting | Your kinds | Built-in kinds |
|---|---|---|
| Which objects | All of the kind | Only those a selector picks. `build` fails without one |
| When the operator is down | The API server refuses the object | The API server lets the object through |
| The operator's own namespace | Included | Always left out, so the operator can start its own Pods |
| Timeout and side effects | 10 seconds, none | 10 seconds, none |

> [!WARNING]
> A built-in webhook that lets objects through when the operator is down also skips your checks then. Do not use it for a rule that protects data.

<a name="available-selectors"></a>
## Available selectors

These calls change a handler after `c.Validate` or `c.Mutate` returns it. `OnDelete` is for `Validate` only:

| Call | Meaning |
|---|---|
| `WhereLabel(key, value)` | Only objects that carry the label |
| `WhereNamespaceLabel(key, value)` | Only objects in a namespace that carries the label |
| `OnCreate()`, `OnUpdate()`, `OnDelete()` | The operations the handler runs on. See [choosing the operations](#choosing-the-operations) |
| `Reads[T]()` | The handler reads kinds that no controller declares |
| `ReadsKind(gvks...)` | The handler reads untyped kinds from the cache |
| `ReadsAllKinds()` | The handler reads any kind from the API server |
| `ReadsLogs()` | The handler may call `r.Logs` |

<a name="testing-webhooks"></a>
## Testing webhooks

`capstan dev` serves your webhooks to a local kind cluster, so you may also try them with `kubectl`. See [webhooks in a local run](development.md#webhooks-in-a-local-run).

Webhooks run in the test API server, as they do in a cluster. `AssertCreateRejected` creates an object and fails the test unless the API server refuses it with a message that contains your text:

```go
// tests/feature/webhooks_test.go
package feature_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan/operatortest"

	"team-operator/api/v1alpha1"
	"team-operator/tests"
	"team-operator/tests/factory"
)

func TestATeamWhoseNamespaceExistsAlreadyIsRefused(t *testing.T) {
	cluster := tests.New(t)
	cluster.Create(&corev1.Namespace{Name: "team-taken"})

	cluster.AssertCreateRejected(factory.Team(named("taken")), "namespace team-taken exists already")
}

func TestANewTeamIsStoredWithTheCostCenterOfTheOperator(t *testing.T) {
	cluster := tests.New(t, operatortest.Env(map[string]string{"TEAM_COST_CENTER": "cc-4200"}))

	cluster.Create(factory.Team(named("costed")))

	cluster.AssertThat[v1alpha1.Team]("costed", "the default cost center", func(team *v1alpha1.Team) bool {
		return team.Spec.CostCenter == "cc-4200"
	})
}

func TestATeamIsAcceptedOnceTheTeamItAllowsExists(t *testing.T) {
	cluster := tests.New(t)
	cluster.Create(factory.Team(named("beta")))

	cluster.Create(factory.Team(named("gamma"), func(team *v1alpha1.Team) { team.Spec.AllowFrom = []string{"beta"} }))
}
```

To refuse a delete, use `AssertDeleteRejected`. `operatortest.By` sends the delete as a user, so a handler reads that user in `r.User()`, and `AssertEventMessage` checks the text of an event:

```go
// tests/feature/webhooks_test.go
cluster.Delete[v1.Bucket]("archive", operatortest.By("ada@acme.io", "storage-admins"))
cluster.AssertEventMessage("archive", operator.Normal, "DeleteRequested", "ada@acme.io asked to delete")
```

`operatortest.DryRun()` sends a dry run. The user of `By` is also in `system:masters`, so the API server accepts the delete.

To refuse an update, use `AssertUpdateRejected`. It reads the object, applies your change and expects a refusal:

```go
// tests/feature/webhooks_test.go
cluster.AssertUpdateRejected[v1alpha1.Team]("cut", "cannot go down", func(team *v1alpha1.Team) { team.Spec.Quota.CPU = resource.MustParse("1") })
```

The same assertions check `Rules()`. Both run in the test API server.

A handler is also a plain function. To test one without a cluster, build a request with `operator.NewRequest` and give it the objects it may read with `Reading`:

```go
// controllers/team/validate_test.go
package team_test

import (
	"testing"

	"github.com/capstan-operator/capstan"

	"team-operator/api/v1alpha1"
	"team-operator/controllers/team"
	"team-operator/tests/factory"
)

func TestATeamThatAllowsAnExistingTeamIsAccepted(t *testing.T) {
	subject := factory.Team(func(team *v1alpha1.Team) { team.Spec.AllowFrom = []string{"beta"} })
	request := operator.NewRequest(subject).Reading(&v1alpha1.Team{Name: "beta"})

	if err := team.RequireAllowedTeams(request, subject, nil); err != nil {
		t.Errorf("RequireAllowedTeams() = %v, want nil", err)
	}
}
```

To learn more, check out the testing guide's section on [testing webhooks and rules](testing.md#testing-webhooks-and-rules).
