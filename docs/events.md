# Events

- [Introduction](#introduction)
- [Recording an event](#recording-an-event)
- [Recording a warning](#recording-a-warning)
    - [Warning from a result](#warning-from-a-result)
    - [Warning from an error](#warning-from-an-error)
- [Recording an event only when something changed](#recording-an-event-only-when-something-changed)
- [Available event types](#available-event-types)
- [Testing events](#testing-events)

<a name="introduction"></a>
## Introduction

A condition tells a user what state an object is in. It does not tell what the operator did to get there. When the operator scales a Gateway or fails to reach its upstream, the user wants to see it in `kubectl describe`.

Kubernetes Events do this. An event is a short record with a type, a reason and a message, attached to an object. You add events to the result of a reconcile, and the framework records them on the subject:

```go
// controllers/gateway/reconcile.go
package gateway

import (
	"github.com/capstan-operator/capstan"

	"gateway-operator/api/v1"
)

func Reconcile(r *operator.Request, gw *v1.Gateway) *operator.Result {
	result := operator.Apply(service(gw), deployment(gw))
	if r.HasSpecChanged() {
		result.Event(operator.Normal, "Updated", "applied generation %d", gw.Generation)
	}

	return result
}
```

`kubectl describe gateway edge` then lists the event under `Events`. `capstan build` gives the operator the permission to create events, so you do not write RBAC for it.

> [!NOTE]
> This page is about Kubernetes Events. The `event` package of the framework, which dispatches events to listeners, is not connected to the operator, and `Options` has no listeners.

<a name="recording-an-event"></a>
## Recording an event

`Event` takes the type, a reason and a message that you write like `fmt.Sprintf`. The reason is a short word in CamelCase, such as `Scaled`. Tools and users filter on it, so keep it stable.

You may add any number of events to one result. The framework records them after the run, in the order you added them. It records them also when the run fails or ends not ready.

The framework replaces every value that the run read from a Secret with `[redacted]` in the message, as it does in conditions and logs.

<a name="recording-a-warning"></a>
## Recording a warning

A `Warning` event marks something that the user may need to fix. `kubectl get events --field-selector type=Warning` lists them.

<a name="warning-from-a-result"></a>
### Warning from a result

`Warn` turns the `NotReady` reason and message of a result into a `Warning` event. It does nothing on a result that has no `NotReady`:

```go
// controllers/gateway/reconcile.go
if err != nil {
	return operator.NotReady("RoutesUnreadable", err).Warn()
}
```

For any other warning, call `Event` with `operator.Warning`.

<a name="warning-from-an-error"></a>
### Warning from an error

An error that carries its own condition may also carry a warning. `operator.NotReadyError` builds one, and `Warn` marks it. `Fail` writes the condition, records the event and retries:

```go
// controllers/gateway/reconcile.go
if err != nil {
	return operator.Fail(operator.NotReadyError("UpstreamUnavailable", "%s", err).Wrap(err).Warn().RetryAfter(time.Minute))
}
```

See [error handling](errors.md) for the errors that carry a condition.

<a name="recording-an-event-only-when-something-changed"></a>
## Recording an event only when something changed

A reconcile runs often: on each change, on each retry and on each poll. An event that you add on every run fills the history of the object with the same line.

Add the event only when the run does something new. This reconcile records a `Scaled` event when the replicas in the spec differ from the ones the Deployment has:

```go
// controllers/gateway/reconcile.go
func Reconcile(r *operator.Request, gw *v1.Gateway) *operator.Result {
	result := operator.Apply(service(gw), deployment(gw))

	current := r.Owned[appsv1.Deployment]()
	if current != nil && current.Spec.Replicas != nil && *current.Spec.Replicas != gw.Spec.Replicas {
		result.Event(operator.Normal, "Scaled", "replicas went from %d to %d", *current.Spec.Replicas, gw.Spec.Replicas)
	}

	return result
}
```

`r.Owned` reads the Deployment from the cache, as it was before this run applies. `r.HasSpecChanged()` is another guard: it is true when the spec changed since the last run.

A `Validate` handler records an event with `r.Event(type, reason, format, args...)`. See [recording who asked](webhooks.md#recording-who-asked). The framework drops it on a dry run.

<a name="available-event-types"></a>
## Available event types

| Constant | When to use it |
|---|---|
| `operator.Normal` | Something happened as planned |
| `operator.Warning` | Something went wrong, and a user may need to act |

<a name="testing-events"></a>
## Testing events

A reconcile test without a cluster reads the events from the outcome:

```go
// controllers/gateway/reconcile_test.go
func TestItRecordsAScaledEventWhenTheReplicasChange(t *testing.T) {
	existing := &appsv1.Deployment{Name: "edge", Spec: appsv1.DeploymentSpec{Replicas: new(int32(1))}}
	gw := factory.Gateway(func(g *v1.Gateway) { g.Spec.Replicas = 2 })

	outcome := reconcile(t, gw, operatortest.WithOwned(existing))

	events := outcome.Events()
	if len(events) != 1 || events[0].Reason != "Scaled" || events[0].Type != operator.Normal {
		t.Errorf("Events() = %+v, want one Scaled event of type Normal", events)
	}
}
```

A test with a cluster asserts the event on the object. `AssertEvent` polls until the event appears or the timeout passes:

```go
// tests/feature/gateway_test.go
cluster.Update[v1.Gateway]("edge", func(gw *v1.Gateway) { gw.Spec.Replicas = 3 })
cluster.AssertEvent("edge", operator.Normal, "Scaled")
```

To learn more, check out the results guide's section on [recording events](results.md#recording-events).
