# Webhooks

- [Introduction](#introduction)
- [Validating objects](#validating-objects)
    - [Refusing a field](#refusing-a-field)
    - [Reading the cluster](#reading-the-cluster)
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

[`Rules()`](rules.md#available-rules) checks a field against a fixed rule. It cannot read the cluster, and it cannot change what the API server stores. A Bucket that names a credentials Secret needs a different check: the Secret must exist. A Bucket that names no region needs a different fix: the operator writes the region it runs in.

Webhooks do this work. A `Validate` handler may refuse an object. A `Mutate` handler may change it. Both are plain functions, and you list them next to your controllers:

```go
// controllers/controllers.go
package controllers

import (
	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"

	"bucket-operator/controllers/bucket"
)

func Controllers(c *operator.Router, cfg *operator.Config) {
	c.Reconcile(bucket.Reconcile).
		Owns[corev1.Secret]()
	c.Mutate(bucket.DefaultRegion)
	c.Validate(bucket.RequireCredentialsSecret)
}
```

The kind comes from the signature of each handler, as it does for `c.Reconcile`. The framework serves the handlers itself. It makes and renews its own certificate, so you do not need cert-manager. `operator build` writes the webhook configurations to `deploy/webhooks/`, and only for the handlers you use.

> [!NOTE]
> An operator with webhooks needs the webhook port and two or more replicas. `operator about` shows both. See [deployment](deployment.md) for how to set them.

<a name="validating-objects"></a>
## Validating objects

A `Validate` handler takes the request, the new object and the old one. It returns an error to refuse the object, or `nil` to accept it. On create, `old` is `nil`. On update, it is the stored object.

The framework calls the handler on every create and update of the kind. Use [`Rules()`](rules.md#available-rules) for each check on the spec that does not read the cluster. Use `Validate` when the check needs the name, the old object or the cluster.

<a name="refusing-a-field"></a>
### Refusing a field

`operator.Invalid` builds an error about one field. It takes the path of the field and a message, written like `fmt.Sprintf`:

```go
// controllers/bucket/validate.go
package bucket

import (
	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"

	"bucket-operator/api/v1"
)

func RequireCredentialsSecret(r *operator.Request, b, old *v1.Bucket) error {
	if b.Spec.CredentialsSecret == "" || r.Exists[corev1.Secret](b.Spec.CredentialsSecret) {
		return nil
	}

	return operator.Invalid("spec.credentialsSecret", "Secret %s does not exist", b.Spec.CredentialsSecret)
}
```

`kubectl apply` then fails with `spec.credentialsSecret: Secret assets-keys does not exist` in its error. The framework replaces any value that came from a Secret with `[redacted]` in the message.

Any other error also refuses the object. It names no field, so prefer `operator.Invalid`.

The name of an object is a field too. The API server accepts a name with dots and up to 253 characters. A bucket name becomes a DNS label, so this handler refuses both:

```go
// controllers/bucket/validate.go
var dnsLabel = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)

func RequireDNSName(r *operator.Request, b, old *v1.Bucket) error {
	if dnsLabel.MatchString(b.Name) {
		return nil
	}

	return operator.Invalid("metadata.name", "%q must be 3 to 63 characters of a-z, 0-9 and -", b.Name)
}
```

The handler may compare the new object with `old`. This one refuses a Bucket whose quota goes down by more than 100 GiB:

```go
// controllers/bucket/validate.go
func LimitQuotaCut(r *operator.Request, b, old *v1.Bucket) error {
	if old != nil && old.Spec.QuotaGiB-b.Spec.QuotaGiB > 100 {
		return operator.Invalid("spec.quotaGiB", "cannot go down from %d to %d GiB at once", old.Spec.QuotaGiB, b.Spec.QuotaGiB)
	}

	return nil
}
```

<a name="reading-the-cluster"></a>
### Reading the cluster

A webhook reads the cluster with `r.Exists`, `r.Get`, `r.Require` and `r.List`, as a reconcile does. Reads come from the informer cache. See [the request in webhooks](request.md#the-request-in-webhooks) for how they work.

A handler may only read a kind that the operator declared. The `Owns`, `Reads`, `Patches` and `Watches` calls on a controller [declare a kind](reading.md#declaring-what-you-read) for every handler. In the example above, `Owns[corev1.Secret]()` does it. When no controller declares the kind, declare it on the webhook with `Reads`:

```go
// controllers/controllers.go
c.Validate(bucket.RequireStorageClass).Reads[storagev1.StorageClass]()
```

A read of a kind that nobody declared refuses the object with an error that says the kind is not declared. A webhook cannot run commands in pods: `r.Exec` always fails there.

A Bucket may name an encryption key that a KMS operator keeps as a `Key`, a kind your operator has no Go type for. `r.GetKind` and `r.ListKind` read it as an `unstructured.Unstructured`. Declare the kind on the webhook with `ReadsKind`:

```go
// controllers/controllers.go
var encryptionKey = schema.GroupVersionKind{Group: "kms.example.com", Version: "v1", Kind: "Key"}

c.Validate(bucket.RequireEncryptionKey).ReadsKind(encryptionKey)
```

`ReadsKind` reads the kind from the cache. `ReadsAllKinds` reads any kind from the API server without a cache, so each read costs a request. It makes `operator build` give the operator `get`, `list` and `watch` on every resource in every group, cluster-wide, and print a warning. Prefer `ReadsKind`.

`ReadsLogs` lets the handler call `r.Logs`:

```go
// controllers/controllers.go
c.Validate(bucket.RefuseWhileSyncFails).ReadsLogs()
```

`operator build` writes the RBAC rules of these calls, as it does for a controller. A call to `r.GetKind`, `r.ListKind` or `r.Logs` that nobody declared refuses the object with an error that says what to add.

A webhook must answer before the API server gives up, after 10 seconds. The framework stops every read of a handler 1 second before that. `r.Logs` in a webhook reads at most 1 MiB, even when you pass a larger `operator.LogLimitBytes`. A tail keeps the read short. See [reading pod logs](reading.md#reading-pod-logs).

The framework hides the value of every Secret that a handler reads, in the refusal as in a reconcile.

<a name="changing-objects-before-they-are-stored"></a>
## Changing objects before they are stored

A `Mutate` handler takes the request and the new object. It changes the object in place and returns nothing. The API server stores the changed object.

This handler writes the region of the operator into each Bucket that names none:

```go
// controllers/bucket/mutate.go
package bucket

import (
	"github.com/capstan-operator/capstan"

	"bucket-operator/api/v1"
	"bucket-operator/services"
)

func DefaultRegion(r *operator.Request, b *v1.Bucket) {
	if b.Spec.Region == "" {
		b.Spec.Region = services.From(r).Region
	}
}
```

The user applies a Bucket with `spec: {quotaGiB: 500}`. The API server stores `spec: {quotaGiB: 500, region: eu-west-1}`. A later change to the region reaches new buckets only, never the ones that exist.

[`schema.Default`](rules.md#available-rules) cannot do this. `operator build` writes its value into the CRD, so it cannot follow a [service](services.md#using-services) or a [setting](settings.md) that changes after the build.

A handler that changes nothing leaves the object as it was sent. `Mutate` has no error to return. To refuse an object, use `Validate`.

<a name="several-handlers-for-one-kind"></a>
## Several handlers for one kind

You may add as many handlers for a kind as you need:

```go
// controllers/controllers.go
c.Mutate(bucket.DefaultRegion)
c.Mutate(bucket.AddManagedLabel)
c.Validate(bucket.RequireDNSName)
c.Validate(bucket.RequireCredentialsSecret)
c.Validate(bucket.LimitQuotaCut)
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

Webhooks do not run when an object is deleted. Clean up in a finalizer instead. See [the object lifecycle](lifecycle.md#admitting-an-object) for the whole path of a request.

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

	"bucket-operator/services"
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

A handler on a built-in kind must say which objects it wants. Without a selector, it would run for every object of its kind in the cluster. So `operator build` fails with an error that names the handler.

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

These calls change a handler after `c.Validate` or `c.Mutate` returns it:

| Call | Meaning |
|---|---|
| `WhereLabel(key, value)` | Only objects that carry the label |
| `WhereNamespaceLabel(key, value)` | Only objects in a namespace that carries the label |
| `Reads[T]()` | The handler reads kinds that no controller declares |
| `ReadsKind(gvks...)` | The handler reads untyped kinds from the cache |
| `ReadsAllKinds()` | The handler reads any kind from the API server |
| `ReadsLogs()` | The handler may call `r.Logs` |

<a name="testing-webhooks"></a>
## Testing webhooks

`operator dev` serves your webhooks to a local kind cluster, so you may also try them with `kubectl`. See [webhooks in a local run](development.md#webhooks-in-a-local-run).

Webhooks run in the test API server, as they do in a cluster. `AssertCreateRejected` creates an object and fails the test unless the API server refuses it with a message that contains your text:

```go
// tests/feature/webhooks_test.go
package feature_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan/operatortest"

	"bucket-operator/api/v1"
	"bucket-operator/tests"
	"bucket-operator/tests/factory"
)

func TestABucketThatNamesAMissingCredentialsSecretIsRefused(t *testing.T) {
	cluster := tests.New(t)

	cluster.AssertCreateRejected(factory.Bucket(func(b *v1.Bucket) { b.Spec.CredentialsSecret = "assets-keys" }), "spec.credentialsSecret: Secret assets-keys does not exist")
}

func TestANewBucketIsStoredWithTheRegionOfTheOperator(t *testing.T) {
	cluster := tests.New(t, operatortest.Env(map[string]string{"BUCKET_REGION": "eu-west-3"}))

	cluster.Create(factory.Bucket())

	cluster.AssertThat[v1.Bucket]("assets", "the default region", func(b *v1.Bucket) bool {
		return b.Spec.Region == "eu-west-3"
	})
}

func TestABucketIsAcceptedOnceItsCredentialsSecretExists(t *testing.T) {
	cluster := tests.New(t)
	cluster.Create(&corev1.Secret{Name: "assets-keys", Data: map[string][]byte{"accessKey": []byte("from-the-user")}})

	cluster.Create(factory.Bucket(func(b *v1.Bucket) { b.Spec.CredentialsSecret = "assets-keys" }))
}
```

To refuse an update, use `AssertUpdateRejected`. It reads the object, applies your change and expects a refusal:

```go
// tests/feature/webhooks_test.go
cluster.AssertUpdateRejected[v1.Bucket]("assets", "cannot go down", func(b *v1.Bucket) { b.Spec.QuotaGiB = 100 })
```

The same assertions check `Rules()`. Both run in the test API server.

A handler is also a plain function. To test one without a cluster, build a request with `operator.NewRequest` and give it the objects it may read with `Reading`:

```go
// controllers/bucket/validate_test.go
package bucket_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"

	"bucket-operator/api/v1"
	"bucket-operator/controllers/bucket"
	"bucket-operator/tests/factory"
)

func TestABucketThatNamesAnExistingCredentialsSecretIsAccepted(t *testing.T) {
	b := factory.Bucket(func(b *v1.Bucket) { b.Spec.CredentialsSecret = "assets-keys" })
	request := operator.NewRequest(b).Reading(&corev1.Secret{Name: "assets-keys", Namespace: b.Namespace})

	if err := bucket.RequireCredentialsSecret(request, b, nil); err != nil {
		t.Errorf("RequireCredentialsSecret() = %v, want nil", err)
	}
}
```

To learn more, check out the testing guide's section on [testing webhooks and rules](testing.md#testing-webhooks-and-rules).
