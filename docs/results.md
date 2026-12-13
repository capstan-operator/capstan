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

A user runs `kubectl get staticsite` and wants to know one thing: does the site work? Your operator knows. It must tell the user, and it must tell them why when the answer is no.

A reconcile never writes to the cluster. It returns an `operator.Result` that says what to do. The framework does it, and it writes the answer in the status of the object, as a condition named `Ready`.

```go
// controllers/staticsite/reconcile.go
func Reconcile(r *operator.Request, site *v1.StaticSite) *operator.Result {
	if site.Spec.Host == "" {
		return operator.NotReady("NoHost", "spec.host is empty")
	}

	return operator.Apply(service(site), deployment(r, site))
}
```

```shell
kubectl get staticsite docs
```

```text
NAME   READY   URL   AGE
docs   False         4m
```

The first return says the object is not ready and why. The second returns the objects, and the framework works out `Ready` from them.

<a name="choosing-a-result"></a>
## Choosing a result

Each helper in the `operator` package starts a result. You may chain more calls on the result that it returns.

```go
// controllers/staticsite/reconcile.go
return operator.Apply(objects...).Patch(ingress).Event(operator.Normal, "Published", "site published at %s", site.Spec.Host)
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

The computed answer is not always the whole story. A Deployment may be rolled out while the site is still building. Override `Ready` when the applied objects do not tell it all.

<a name="saying-an-object-is-ready"></a>
### Saying an object is ready

Call `Ready` on the result with a reason and a message.

```go
// controllers/staticsite/reconcile.go
return operator.Apply(deploy).Ready("Published", "the site is published")
```

The message takes a format and its arguments.

<a name="saying-an-object-is-not-ready"></a>
### Saying an object is not ready

Call `operator.NotReady` on its own, or on a result that applies objects.

```go
// controllers/staticsite/reconcile.go
build, err := buildState(r, site)
if err != nil {
	return operator.NotReady("BuildUnreadable", err)
}
```

The message is an error or a format with its arguments. `NotReady` wins when a result also has `Ready`, in any call order. A result that is not ready deletes nothing.

With an error, the framework retries with backoff. With a format, it waits for a change to the objects. Use the format for a state that you know a user must fix.

<a name="saying-you-do-not-know"></a>
### Saying you do not know

Use `operator.Unknown` when you cannot tell. The condition gets the status `Unknown`.

```go
// controllers/staticsite/reconcile.go
return operator.Unknown("Checking", "waiting for the build to start")
```

`Unknown` does not retry by itself. Add `RequeueAfter` to look again.

<a name="coming-back-later"></a>
## Coming back later

Most objects run again when something changes. Some need a timer, such as a check of an outside system. Call `RequeueAfter` on a result, or return `operator.RequeueAfter` alone.

```go
// controllers/staticsite/reconcile.go
return operator.Apply(deployment(r, site)).RequeueAfter(site.Spec.Poll.Duration)
```

A `RequeueAfter` wins over the retry of a `NotReady` error and over `Every` on the controller. A zero or a negative delay asks for none. To poll on a fixed schedule, read [Polling](polling.md).

<a name="patching-objects-you-do-not-own"></a>
## Patching objects you do not own

The cluster admin keeps one shared Ingress. You do not own it, but each site needs a host rule in it.

Call `Patch` with the objects. Declare the kind with `Patches` on the controller, as [Controllers](controllers.md#patching-objects-you-do-not-own) shows.

```go
// controllers/staticsite/reconcile.go
return operator.Apply(objects...).Patch(ingress)
```

```go
// controllers/staticsite/ingress.go
ingress := &networkingv1.Ingress{
	Name:      "shared",
	Namespace: "edge",
	Spec: networkingv1.IngressSpec{
		Rules: []networkingv1.IngressRule{{Host: site.Spec.Host}},
	},
}
```

The framework applies only the fields that you set, and only when the object exists. A missing object is skipped, never created. A patched object has no owner reference, is never pruned and does not count in `Ready`.

To patch without applying anything, return `operator.Patch(ingress)`.

<a name="recording-events"></a>
## Recording events

An event is a short line that `kubectl describe` shows on the subject. Use it for something that happened, such as a publish.

```go
// controllers/staticsite/reconcile.go
return operator.Apply(objects...).Event(operator.Normal, "Published", "site published at %s", site.Spec.Host)
```

Use `operator.Warning` for a problem. Call `Warn` on a result that is not ready to also record a warning with its reason and message.

```go
// controllers/staticsite/reconcile.go
return operator.NotReady("BuildUnreadable", err).Warn()
```

<a name="adding-a-condition"></a>
## Adding a condition

`Ready` is the only condition the framework writes. A rare second condition uses `meta.SetStatusCondition` on `Status.Conditions`.

```go
// controllers/staticsite/reconcile.go
meta.SetStatusCondition(&site.Status.Conditions, metav1.Condition{
	Type:    "BuildReady",
	Status:  metav1.ConditionFalse,
	Reason:  "NoBuildYet",
	Message: "no build has run",
})
```

The framework writes the status when it changed. A reason is one word in camel case, because the CRD checks it.

<a name="reading-the-status"></a>
## Reading the status

The request tells you what the last run wrote. Use it to decide what to do now.

```go
// controllers/staticsite/reconcile.go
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
| `operator.NotReady(reason, errOrFormat, args...)` | Writes `Ready=False`, and changes nothing else |
| `operator.Unknown(reason, format, args...)` | Writes `Ready=Unknown`, and changes nothing else |
| `operator.RequeueAfter(d)` | Runs the reconcile again after `d` |
| `operator.Release()` | Removes the finalizer in a `Finalize` function |
| `operator.Fail(err)` | Writes the condition of the error, or retries with backoff |

Chain these calls on a result: `Ready`, `NotReady`, `Unknown`, `Warn`, `Event`, `Patch`, `To`, `Keep`, `RequeueAfter` and `Release`. To learn about `Fail`, read [Error Handling](errors.md). To apply objects to member clusters with `To`, read [Multiple clusters](multicluster.md#applying-objects-to-members).

<a name="testing-results"></a>
## Testing results

A unit test shows what the function asks for. `operatortest.Reconcile` returns the result, so you read the override, the delay and the events from it.

```go
// controllers/staticsite/reconcile_test.go
func TestAStaticSiteWithoutAHostAppliesNothingAndIsNotReadyNoHost(t *testing.T) {
	site := factory.StaticSite(func(s *v1.StaticSite) { s.Spec.Host = "" })

	outcome := operatortest.Reconcile(t, staticsite.Reconcile, site, operatortest.WithServices(&services.Services{}))

	ready := outcome.Result.Readiness()
	if len(outcome.Result.Applied()) != 0 || ready == nil || ready.Ready || ready.Reason != "NoHost" {
		t.Errorf("Applied() = %d objects, Readiness() = %+v, want none applied and reason NoHost", len(outcome.Result.Applied()), ready)
	}
}
```

The computed `Ready` needs a real cluster, because kstatus reads the applied objects. Assert it in a feature test with `AssertCondition`, and assert events with `AssertEvent`.

```go
// tests/feature/staticsite_test.go
cluster.AssertCondition[v1.StaticSite]("docs", "Ready", metav1.ConditionFalse, "NoHost")
cluster.AssertEvent("docs", operator.Normal, "Published")
```

To learn more, check out the guide's section on [Reconciling](reconciling.md#applying-objects).
