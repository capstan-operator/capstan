# Results and Status

- [Introduction](#introduction)
- [Choosing a result](#choosing-a-result)
- [Computing Ready](#computing-ready)
- [Overriding Ready](#overriding-ready)
    - [Saying an object is ready](#saying-an-object-is-ready)
    - [Saying an object is not ready](#saying-an-object-is-not-ready)
    - [Saying you do not know](#saying-you-do-not-know)
- [Coming back later](#coming-back-later)
- [Patching objects you do not own](#patching-objects-you-do-not-own)
- [Recording events](#recording-events)
- [Adding a condition](#adding-a-condition)
- [Reading the status](#reading-the-status)
- [Available results](#available-results)
- [Testing results](#testing-results)

<a name="introduction"></a>
## Introduction

A user runs `kubectl get team` and wants to know one thing: does the namespace of the team work? Your operator knows. It must tell the user, and it must tell them why when the answer is no.

A reconcile never writes to the cluster. It returns an `operator.Result` that says what to do. The framework does it, and it writes the answer in the status of the object, as a condition named `Ready`.

```go
// controllers/team/reconcile.go
func Reconcile(r *operator.Request, team *v1alpha1.Team) *operator.Result {
	if ns := r.Owned[corev1.Namespace](); ns != nil && ns.Status.Phase == corev1.NamespaceTerminating {
		return operator.NotReadyf("NamespaceTerminating", "namespace %s is being deleted", ns.Name)
	}
	team.Status.Namespace = namespaceName(team.Name)

	return operator.Apply(namespace(team), roleBinding(team), resourceQuota(team), networkPolicy(team))
}
```

```shell
kubectl get team alpha
```

```text
NAME    READY   NAMESPACE    AGE
alpha   False   team-alpha   4m
```

The first return says the object is not ready and why. The second returns the objects, and the framework works out `Ready` from them.

<a name="choosing-a-result"></a>
## Choosing a result

Each helper in the `operator` package starts a result. You may chain more calls on the result that it returns.

```go
// controllers/team/reconcile.go
return operator.Apply(objects...).Patch(directory).Event(operator.Normal, "Provisioned", "namespace %s is ready for %d members", team.Status.Namespace, len(team.Spec.Members))
```

Only `operator.Apply` prunes. A result without `Apply` changes nothing but the status. [Available results](#available-results) lists every helper.

<a name="computing-ready"></a>
## Computing Ready

After the framework applies your objects, it checks each one and writes `Ready` on the subject. You write no code for this.

The framework asks each applied object how far it is. A Deployment that has not rolled out is in progress. A Job that failed is failed. The answer for the subject is the worst of them.

| What the framework finds | `Ready` | Reason |
|---|---|---|
| Every object is current | `True` | `Ready` |
| An object is not in the cluster yet | `False` | `Provisioning` |
| An object is still rolling out | `False` | `Progressing` |
| An object has failed | `False` | `Failed` |

The message names each object and repeats what its status says. Failed outranks Provisioning, and Provisioning outranks Progressing.

The framework also writes `ObservedGeneration`, and it sets the time of the last change of `Ready`. A user who runs `kubectl wait --for=condition=Ready` waits for a rollout to end.

<a name="overriding-ready"></a>
## Overriding Ready

The computed answer is not always the whole story. All four objects may be current while the team is still missing from the company directory. Override `Ready` when the applied objects do not tell it all.

<a name="saying-an-object-is-ready"></a>
### Saying an object is ready

Call `Ready` on the result with a reason and a message.

```go
// controllers/team/reconcile.go
return operator.Apply(objects...).Ready("Listed", "the team is in the directory")
```

The message takes a format and its arguments.

<a name="saying-an-object-is-not-ready"></a>
### Saying an object is not ready

Call `operator.NotReady` on its own, or on a result that applies objects.

```go
// controllers/team/reconcile.go
if _, err := services.From(r).Members(r, team.Name); err != nil {
	return operator.NotReady("DirectoryUnreadable", err)
}
```

The message of `NotReady` is an error, and the message of `NotReadyf` is a format with its arguments. `NotReady` wins when a result also has `Ready`, in any call order. `Ready` after `NotReady` fails the test in `operatortest`: return early instead. A result that is not ready deletes nothing.

With an error, the framework retries with backoff. With a format, it waits for a change to the objects. Use the format for a state that you know a user must fix.

<a name="saying-you-do-not-know"></a>
### Saying you do not know

Use `operator.Unknown` when you cannot tell. The condition gets the status `Unknown`.

```go
// controllers/team/reconcile.go
return operator.Unknown("Checking", "waiting for the directory to answer")
```

`Unknown` does not retry by itself. Add `RequeueAfter` to look again.

<a name="coming-back-later"></a>
## Coming back later

Most objects run again when something changes. Some need a timer, such as a check of an outside system. Call `RequeueAfter` on a result, or return `operator.RequeueAfter` alone.

```go
// controllers/team/reconcile.go
return operator.Apply(objects...).RequeueAfter(10 * time.Minute)
```

A `RequeueAfter` wins over the retry of a `NotReady` error and over `Every` on the controller. A zero or a negative delay asks for none. To poll on a fixed schedule, read [Polling](polling.md).

<a name="patching-objects-you-do-not-own"></a>
## Patching objects you do not own

The cluster admin keeps one shared ConfigMap that lists the members of every team. You do not own it, but each team needs a line in it.

Call `Patch` with the objects. Declare the kind with `Patches` on the controller, as [Controllers](controllers.md#patching-objects-you-do-not-own) shows.

```go
// controllers/team/reconcile.go
return operator.Apply(objects...).Patch(directory)
```

```go
// controllers/team/directory.go
directory := &corev1.ConfigMap{
	Name:      "team-directory",
	Namespace: "platform-system",
	Data:      map[string]string{team.Name: strings.Join(team.Spec.Members, ",")},
}
```

The framework applies only the fields that you set, and only when the object exists. A missing object is skipped, never created. A patched object has no owner reference, is never pruned and does not count in `Ready`.

To patch without applying anything, return `operator.Patch(ingress)`.

<a name="recording-events"></a>
## Recording events

An event is a short line that `kubectl describe` shows on the subject. Use it for something that happened, such as a new namespace.

```go
// controllers/team/reconcile.go
return operator.Apply(objects...).Event(operator.Normal, "Provisioned", "namespace %s is ready for %d members", team.Status.Namespace, len(team.Spec.Members))
```

Use `operator.Warning` for a problem. Call `Warn` on a result that is not ready to also record a warning with its reason and message.

```go
// controllers/team/reconcile.go
return operator.NotReady("DirectoryUnreadable", err).Warn()
```

<a name="adding-a-condition"></a>
## Adding a condition

`Ready` is the only condition the framework writes. A rare second condition uses `meta.SetStatusCondition` on `Status.Conditions`.

```go
// controllers/team/reconcile.go
meta.SetStatusCondition(&team.Status.Conditions, metav1.Condition{
	Type:    "DirectoryListed",
	Status:  metav1.ConditionFalse,
	Reason:  "NotListed",
	Message: "the directory does not list this team",
})
```

The framework writes the status when it changed. A reason is one word in camel case, because the CRD checks it.

<a name="reading-the-status"></a>
## Reading the status

The request tells you what the last run wrote. Use it to decide what to do now.

```go
// controllers/team/reconcile.go
if r.IsReady() && !r.HasSpecChanged() {
	return operator.RequeueAfter(time.Hour)
}
```

`r.IsReady` is true when the stored `Ready` is true. `r.HasSpecChanged` is true when the generation differs from `ObservedGeneration`. `r.Condition("Ready")` returns the whole condition, and `r.ReadyDuration("Provisioning")` tells how long `Ready` has been false for that reason. To learn more, read [The Request](request.md).

<a name="available-results"></a>
## Available results

| Helper | What the framework does |
|---|---|
| `operator.Apply(objs...)` | Applies the objects, owns them, prunes the rest and computes `Ready` |
| `operator.ApplyDetached(objs...)` | Applies the objects with no owner and no pruning |
| `operator.To(member, objs...)` | Applies the objects to a member cluster, tracks them and computes `Ready` |
| `operator.Patch(objs...)` | Applies only the fields you set, on objects that exist |
| `operator.Delete(objs...)` | Deletes the objects, and skips the ones that are gone |
| `operator.NotReady(reason, err)` | Writes `Ready=False` with the error, and changes nothing else. `NotReadyf(reason, format, args...)` writes a formatted message |
| `operator.Unknown(reason, format, args...)` | Writes `Ready=Unknown`, and changes nothing else |
| `operator.RequeueAfter(d)` | Runs the reconcile again after `d` |
| `operator.Release()` | Removes the finalizer in a `Finalize` function |
| `operator.Fail(err)` | Writes the condition of the error, or retries with backoff |

Chain these calls on a result: `Ready`, `NotReady`, `NotReadyf`, `Unknown`, `Warn`, `Event`, `Patch`, `To`, `Keep`, `RequeueAfter` and `Release`. To learn about `Fail`, read [Error Handling](errors.md). To apply objects to member clusters with `To`, read [Multiple clusters](multicluster.md#applying-objects-to-members).

<a name="testing-results"></a>
## Testing results

A unit test shows what the function asks for. `operatortest.Reconcile` returns the result, so you read the override, the delay and the events from it.

```go
// controllers/team/reconcile_test.go
func TestATeamInATerminatingNamespaceAppliesNothingAndIsNotReadyNamespaceTerminating(t *testing.T) {
	terminating := &corev1.Namespace{Name: "team-alpha", Status: corev1.NamespaceStatus{Phase: corev1.NamespaceTerminating}}

	outcome := operatortest.Reconcile(t, team.Reconcile, factory.Team(), operatortest.WithOwned(terminating))

	ready := outcome.Result.Readiness()
	if len(outcome.Result.Applied()) != 0 || ready == nil || ready.Ready || ready.Reason != "NamespaceTerminating" {
		t.Errorf("Applied() = %d objects, Readiness() = %+v, want none applied and reason NamespaceTerminating", len(outcome.Result.Applied()), ready)
	}
}
```

The computed `Ready` needs a real cluster, because kstatus reads the applied objects. Assert it in a feature test with `AssertReady`, and assert events with `AssertEvent`.

```go
// tests/feature/team_test.go
cluster.AssertReady[v1alpha1.Team]("ready", "Ready")
cluster.AssertEvent("ready", operator.Normal, "Provisioned")
```

The first line is in [`tests/feature/team_test.go`](https://github.com/capstan-operator/examples/blob/0.x/team-operator/tests/feature/team_test.go) of the example.

To learn more, check out the guide's section on [Reconciling](reconciling.md#applying-objects).
