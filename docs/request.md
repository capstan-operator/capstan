# The Request

- [Introduction](#introduction)
- [Using the request as a context](#using-the-request-as-a-context)
- [Reading objects](#reading-objects)
    - [Reading the objects you own](#reading-the-objects-you-own)
    - [Reading other objects](#reading-other-objects)
    - [Reading from another namespace](#reading-from-another-namespace)
- [Reading what the last reconcile left](#reading-what-the-last-reconcile-left)
- [Running commands in a pod](#running-commands-in-a-pod)
- [The request in webhooks](#the-request-in-webhooks)
- [Available methods](#available-methods)
- [Testing with a request](#testing-with-a-request)

<a name="introduction"></a>
## Introduction

A reconcile needs two things. It needs the object it works on, and it needs to look at the objects around it. Each call needs a deadline, a logger, the clock and your services too. Passing all of this as separate arguments makes every function long.

The framework gives you one value for all of it, the `*operator.Request`. It is the first argument of every handler:

```go
// controllers/bucket/reconcile.go
package bucket

import (
	"github.com/capstan-operator/capstan"

	"bucket-operator/api/v1"
)

func Reconcile(r *operator.Request, b *v1.Bucket) *operator.Result {
	return operator.Apply(credentials(r, b))
}
```

The framework builds a new request for each call. It holds the subject, the objects the subject owns, and a reader for the cluster cache. You never build one in production code. Tests build their own. See [Testing with a request](#testing-with-a-request).

Reads come from the informer cache. Writes never go through the request. They leave only through the `*operator.Result` that you return. See [Results and Status](results.md).

<a name="using-the-request-as-a-context"></a>
## Using the request as a context

An `*operator.Request` is a `context.Context`. Pass `r` to any function that takes a context:

```go
// controllers/bucket/credentials.go
func expiresAt(r *operator.Request, b *v1.Bucket) time.Time {
	return date.Now(r).AddDate(0, 0, int(b.Spec.Lifecycle.ExpireAfterDays))
}
```

Because the request is the context, `services.From(r)` finds your [services](services.md), and `date.Now(r)` reads the clock that tests can freeze. A call to `slog.InfoContext(r, "...")` adds the `kind`, `namespace` and `name` of the subject to the log line. See [Logging](logging.md).

The context ends when the operator shuts down. `r.Done()` and `r.Err()` work as for any context.

`r.Context()` returns the inner context. You rarely need it.

<a name="reading-objects"></a>
## Reading objects

A handler reads objects with `Owned`, `Get`, `Require`, `Exists`, `List`, `GetKind` and `ListKind`. It reads pod logs with `Logs`, and member clusters with `Members` and `Member`. The cluster kinds must be declared on the controller:

```go
// controllers/controllers.go
c.Reconcile(bucket.Reconcile).
	Owns[corev1.Secret]().
	Owns[corev1.ConfigMap]().
	Patches[corev1.ServiceAccount]().
	Watches[v1.BucketClass]()
```

A read of a kind that no declaration names returns an error. This keeps the permissions of the operator in step with its code, because `operator build` writes the RBAC rules from these lines. See [Controllers](controllers.md).

<a name="reading-the-objects-you-own"></a>
### Reading the objects you own

`r.Owned[U]()` returns the first object of kind `U` that the subject controls. It returns nil when there is none. The framework listed these objects before it called the handler, so the call costs nothing:

```go
// controllers/bucket/credentials.go
func accessKey(r *operator.Request, b *v1.Bucket) []byte {
	if existing := r.Owned[corev1.Secret](); existing != nil {
		return existing.Data["accessKey"]
	}

	return newAccessKey(b)
}
```

The provider shows an access key once. The code keeps the key of the existing Secret and makes a new one only for a new bucket.

<a name="reading-other-objects"></a>
### Reading other objects

`r.Get[U](name)` returns the object of kind `U` with that name, or nil when it does not exist. `r.Require[U](name)` does the same, but a missing object stops the reconcile and writes `Ready=False` with the reason `<Kind>Missing`:

```go
// controllers/bucket/reconcile.go
class, err := r.Require[v1.BucketClass](b.Spec.Region)
if err != nil {
	return operator.Fail(err)
}
```

`r.Exists[U](name)` returns a bool. `r.List[U](selector)` returns the objects that carry every label of the selector. A nil selector matches every object:

```go
// controllers/bucket/credentials.go
keys, err := r.List[corev1.Secret](operator.Labels(b))
```

`operator.Labels(b)` returns the standard labels of an object. `Apply` puts them on every object it applies.

> [!NOTE]
> A `Watches` kind starts the reconcile again when an object you read changes. A `Reads` kind does not. Use `Reads` for an object whose changes need no reaction.

<a name="reading-from-another-namespace"></a>
### Reading from another namespace

A namespaced subject reads from its own namespace. A cluster-scoped subject reads from all of them. Pass `operator.In` to read from another namespace:

```go
// controllers/bucket/reconcile.go
secret, err := r.Get[corev1.Secret]("provider-auth", operator.In("storage-system"))
```

<a name="reading-what-the-last-reconcile-left"></a>
## Reading what the last reconcile left

The request also reads the status of the subject as stored before this call:

| Method | Returns |
|---|---|
| `r.HasSpecChanged()` | True when the generation differs from `Status.ObservedGeneration` |
| `r.IsReady()` | True when the stored `Ready` condition is true |
| `r.Condition("Ready")` | The stored condition of that type, or nil |
| `r.ReadyDuration("Provisioning")` | How long `Ready` has been false with that reason, or zero |

Use `ReadyDuration` to give up on an object that never becomes ready. It measures with the clock of the context, so a test can move the time.

<a name="running-commands-in-a-pod"></a>
## Running commands in a pod

`r.Exec(pod, container, command...)` runs a command in a container of a pod in the namespace of the subject. It returns the standard output as a string:

```go
// controllers/bucket/reconcile.go
out, err := r.Exec("minio-0", "minio", "mc", "ls", "local/"+b.Spec.Name)
```

The controller must declare it with `Execs()`. Without it, the call returns an error, and `operator build` does not grant the `pods/exec` permission:

```go
// controllers/controllers.go
c.Reconcile(bucket.Reconcile).Owns[corev1.Secret]().Execs()
```

> [!WARNING]
> `Exec` runs code in a pod of your users. Keep the commands fixed in your code. Never build them from a field of the spec.

<a name="the-request-in-webhooks"></a>
## The request in webhooks

`Validate` and `Mutate` handlers receive a request too. It reads from the cache the same way. It cannot run `Exec`.

A webhook reads only the kinds that a controller or the webhook itself declared. Declare an extra kind with `Reads` on the webhook. `ReadsKind`, `ReadsAllKinds` and `ReadsLogs` work the same way for `r.GetKind`, `r.ListKind` and `r.Logs`:

```go
// controllers/controllers.go
c.Validate(bucket.RequireBucketClass).Reads[v1.BucketClass]()
```

See [Webhooks](webhooks.md).

<a name="available-methods"></a>
## Available methods

| Method | What it does |
|---|---|
| `r.Owned[U]()` | The first owned object of kind `U`, or nil |
| `r.Get[U](name, opts...)` | An object by name, or nil |
| `r.Require[U](name, opts...)` | An object by name, or a `NotReady` error |
| `r.Exists[U](name, opts...)` | Whether an object exists |
| `r.List[U](selector, opts...)` | Objects that match the labels |
| `r.GetKind(gvk, name, opts...)` | An untyped object by `GroupVersionKind` and name, or nil |
| `r.ListKind(gvk, selector, opts...)` | Untyped objects that match the labels |
| `r.Logs(pod, opts...)` | Logs of a pod as a string |
| `r.Members()` | Sorted names of registered member clusters |
| `r.Member(name)` | A reader for one member cluster |
| `r.HasSpecChanged()` | Whether the spec changed since the last reconcile |
| `r.IsReady()` | Whether the stored `Ready` is true |
| `r.Condition(type)` | A stored condition |
| `r.ReadyDuration(reason)` | How long `Ready` has been false for a reason |
| `r.Exec(pod, container, command...)` | Runs a command in a pod |
| `r.Context()` | The inner context |

<a name="testing-with-a-request"></a>
## Testing with a request

`operatortest.Reconcile` builds the request for you, and calls your handler without a cluster. Give it the objects the handler reads with `operatortest.WithObjects`, and the objects that exist already with `operatortest.WithOwned`:

```go
// controllers/bucket/reconcile_test.go
func TestItKeepsTheAccessKeyOfTheExistingSecret(t *testing.T) {
	existing := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "assets"}}
	existing.Data = map[string][]byte{"accessKey": []byte("kept")}

	outcome := operatortest.Reconcile(t, bucket.Reconcile, factory.Bucket(),
		operatortest.WithOwned(existing))

	secret := outcome.Applied[corev1.Secret]("assets")
	if string(secret.Data["accessKey"]) != "kept" {
		t.Errorf("secret.Data[%q] = %q, want %q", "accessKey", secret.Data["accessKey"], "kept")
	}
}
```

`WithOwned` sets the subject as the controller owner of each object, so `r.Owned` finds it. Use `operatortest.WithNow` to freeze the clock, and `operatortest.WithExec` to answer `r.Exec`.

To learn more, check out the [Reading Objects](reading.md) guide.
