# Object Lifecycle

- [Introduction](#introduction)
- [Starting up](#starting-up)
    - [Booting](#booting)
    - [Serving](#serving)
- [Handling a request](#handling-a-request)
    - [Admitting an object](#admitting-an-object)
    - [Reconciling an object](#reconciling-an-object)
    - [Writing the status](#writing-the-status)
- [Deleting an object](#deleting-an-object)
- [Shutting down](#shutting-down)
- [Where your code goes](#where-your-code-goes)

<a name="introduction"></a>
## Introduction

When you run `kubectl apply -f alpha.yaml`, a `Team` named `alpha` passes through several steps before it is ready. The API server checks it. The framework runs your reconcile. The framework writes the result to the status.

If some of the terms are new, don't worry. This page follows one object from `kubectl apply` to `Ready=True`. Each step names the page that teaches it in depth.

```text
kubectl apply
  1. defaults filled in by the API server
  2. Mutate handlers
  3. Rules() and CEL rules
  4. Validate handlers
  5. the object is stored, kubectl returns
  6. the watch wakes the reconcile
  7. Reconcile returns a Result
  8. the framework applies the Result
  9. the framework writes the status
```

Steps 1 to 5 happen while `kubectl apply` waits. Steps 6 to 9 happen after it returns.

<a name="starting-up"></a>
## Starting up

`main.go` hands the whole operator to the framework as data:

```go
// main.go
package main

import (
	"github.com/capstan-operator/capstan"

	"team-operator/bootstrap"
)

func main() {
	operator.Run(bootstrap.Options())
}
```

`operator.Run` reads the command from `os.Args` and runs it. It cancels the context of the command when the process gets `SIGINT` or `SIGTERM`.

<a name="booting"></a>
### Booting

Every command boots the application first, also `about` and `build`. Booting does three things, in this order:

1. It reads the environment and builds `operator.Config`, then calls `Options.Configure` so you may change it.
2. It calls your `Services` constructor with the environment. See [Services](services.md).
3. It installs the logger at the level of `LOG_LEVEL`.

A bad environment variable stops the boot. The operator prints every problem it found and exits with status 1. No controller starts.

<a name="serving"></a>
### Serving

The `run` command, the entry point of the image, starts the controllers. It does the following before the first reconcile:

1. It makes the webhook certificate when a handler needs one. See [Webhooks](webhooks.md).
2. It checks that the metrics, health and webhook ports are free.
3. It registers each controller of `All(c, cfg)`, and the tasks of `Schedule`.
4. It adds the `/healthz` and `/readyz` probes.
5. It takes the leader lease, then starts the reconcile loops.

Leader election is on in a cluster. The lock uses `Options.Name`, so the framework refuses to start without it. In `capstan dev` and in tests, the framework runs with `operator.Local`, and election is off.

<a name="handling-a-request"></a>
## Handling a request

A request here means one create or update of an object. It has three stages. The API server admits the object, the framework reconciles it, and the framework writes the status.

<a name="admitting-an-object"></a>
### Admitting an object

The API server runs your rules and handlers in a fixed order for each create and update. This table lists the order for a `Team`:

| Step | Who | Declared with |
|---|---|---|
| 1 | The API server fills empty fields | `schema.Default` in `Rules()` |
| 2 | The framework calls the `Mutate` handlers | `c.Mutate(team.LowercaseMembers)` |
| 3 | The API server checks the schema and CEL rules | `Rules()` |
| 4 | The framework calls the `Validate` handlers | `c.Validate(team.RequireAllowedTeams)` |

An object that fails a step is refused, and `kubectl apply` prints why. Later steps do not run.

Admission does not run on delete. A delete goes through the [finalizer](#deleting-an-object).

#### Mutating

A `Mutate` handler changes the object before the API server stores it. It runs after the defaults, so it sees them. Handlers run in the order of their lines in `controllers/controllers.go`, and each one sees the changes of the one before:

```go
// controllers/team/mutate.go
package team

import (
	"strings"

	"github.com/capstan-operator/capstan"

	"team-operator/api/v1alpha1"
)

func LowercaseMembers(r *operator.Request, team *v1alpha1.Team) {
	for i, member := range team.Spec.Members {
		team.Spec.Members[i] = strings.ToLower(member)
	}
}
```

#### Validating

A `Validate` handler can refuse an object. It runs after `Rules()`, so it sees an object that already passed the schema. It receives the old object, which is nil on create. With `OnDelete` it also runs on a delete, with a nil object. See [validating deletes](webhooks.md#validating-deletes). Every handler runs, and the user gets all the errors in one message:

```go
// controllers/team/validate.go
package team

import (
	"fmt"

	"github.com/capstan-operator/capstan"

	"team-operator/api/v1alpha1"
)

func RequireAllowedTeams(r *operator.Request, team, old *v1alpha1.Team) error {
	for i, name := range team.Spec.AllowFrom {
		if !r.Exists[v1alpha1.Team](name) {
			return operator.Invalid(fmt.Sprintf("spec.allowFrom[%d]", i), "Team %s does not exist", name)
		}
	}

	return nil
}
```

<a name="reconciling-an-object"></a>
### Reconciling an object

After the API server stores the object, the framework calls `team.Reconcile` with the object and a request that carries the world around it. The handler reads, then it returns a `*operator.Result`. It does not write to the cluster itself:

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

Before each call, the framework reads the object from the cache and lists the objects the subject owns. It adds the finalizer first, when the controller has a `Finalize` handler. The request page explains what the handler may read. See [The Request](request.md).

#### What starts a reconcile

The framework reconciles an object when one of these happens:

- The object changes in its spec, labels, annotations or finalizers, or it gets a deletion time.
- An object the controller declared with `Owns` or `OwnsInMembers` changes.
- An object declared with `Watches`, `WatchesKind`, or a member watch changes, and the last reconcile read it.
- A member Secret is added, changed or removed when the controller declares `Members`.
- The result asked for it with `RequeueAfter`, or the controller declared `Every`.
- The last reconcile returned an error, so the framework retries with backoff.

A change that only touches the status does not start a reconcile. Without this rule, the status write of each reconcile would start the next one.

#### What the framework does with the result

The framework applies a result in a fixed order:

1. It applies the objects of `Apply`, with the subject as owner.
2. It applies the objects of `To` to each named member cluster, tagged with the subject labels and annotations.
3. It applies the objects of `ApplyDetached`, with no owner.
4. It patches the objects of `Patch` that already exist.
5. It deletes the objects of `Delete`.
6. It deletes the owned objects in the hub and in member clusters that the result did not list. Only `Apply` or `To` prunes, and a result that is not ready never does.

Then it computes `Ready` across `Apply` and `To` objects, and writes the status. See [Results and Status](results.md) and [Multiple clusters](multicluster.md#computing-ready).

<a name="writing-the-status"></a>
### Writing the status

When the result applied objects, the framework checks each one with `kstatus` and computes the `Ready` condition:

| State of the applied objects | `Ready` | Reason |
|---|---|---|
| One is missing | False | `Provisioning` |
| One is still rolling out | False | `Progressing` |
| One failed | False | `Failed` |
| All are current | True | `Ready` |

A `NotReady` or `Ready` on the result replaces the computed condition. The framework also copies `metadata.generation` into `Status.ObservedGeneration`.

The framework writes the status only on kinds in `Options.Resources`. A built-in subject or a kind in `Options.Requires` keeps the status its own controller writes.

The framework writes the status only on your own resources. A built-in kind as subject, such as a `Deployment`, keeps the status that Kubernetes writes, and the operator gets no `/status` permission for it. The framework writes the status only when it differs from the one it read. Your handler changes `b.Status` in memory, and the framework saves it. There is no `UpdateStatus()` call.

The framework hides the Secret values that the reconcile read before it writes a condition or an event.

<a name="deleting-an-object"></a>
## Deleting an object

An object that you delete while the controller has no `Finalize` handler goes away at once. The API server deletes the owned objects through their owner references.

A controller with a handler needs time to clean up an outside system. The [team-operator example](https://github.com/capstan-operator/examples/tree/0.x/team-operator) has none, because deleting a `Team` deletes its namespace through the owner reference. The framework adds the finalizer `<group>/finalizer` before the first reconcile. When the object gets a deletion time, the framework calls the handler instead of `Reconcile`:

```go
// controllers/team/finalize.go
package team

import (
	"github.com/capstan-operator/capstan"

	"team-operator/api/v1alpha1"
)

func Finalize(r *operator.Request, team *v1alpha1.Team) *operator.Result {
	return operator.Release()
}
```

`operator.Release()` tells the framework to remove the finalizer. The API server then deletes the object. A result without `Release` keeps the object. Return `RequeueAfter` to have the handler called again.

<a name="shutting-down"></a>
## Shutting down

On `SIGTERM`, the context ends. The framework stops taking new work and lets running reconciles finish. It then gives the leader lease back, so another replica takes over at once.

Give the pod a `terminationGracePeriodSeconds` longer than your slowest reconcile.

<a name="where-your-code-goes"></a>
## Where your code goes

| You want to | Put it in |
|---|---|
| Fill a value when the user leaves it empty | `schema.Default` in `Rules()` |
| Refuse an object by its fields | `Rules()` or a CEL rule |
| Change an object before it is stored | A `Mutate` handler |
| Refuse an object that needs the cluster | A `Validate` handler |
| Build the objects of a `Team` | `Reconcile` |
| Clean up outside the cluster | `Finalize` |
| Build a client once | `services.New` |
| Run work on a timer | `commands.Schedule` |

To learn more, check out the [Services](services.md) guide's section on [using services](services.md#using-services).
