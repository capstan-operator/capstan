# Helpers

- [Introduction](#introduction)
- [Finding containers](#finding-containers)
- [Reading labels and annotations](#reading-labels-and-annotations)
- [Reading and setting environment variables](#reading-and-setting-environment-variables)
- [Checking the state of an object](#checking-the-state-of-an-object)
- [What is included](#what-is-included)
- [Available helpers](#available-helpers)
- [Testing helpers](#testing-helpers)

<a name="introduction"></a>
## Introduction

An operator reads Kubernetes objects all day. It looks for a container in a Pod, asks if a label is set and finds an environment variable. Each of these is a loop over a slice, and each loop is a place for a bug.

The `kube` package holds these loops as plain functions. They work on the real Kubernetes types, such as `*corev1.Pod`, and they have no state. The framework has no wrapper type for a Pod or a container.

```go
// controllers/logshipper/inject.go
package logshipper

import (
	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/kube"

	"logging-operator/services"
)

func Inject(r *operator.Request, pod *corev1.Pod) {
	if kube.HasContainer(pod, "log-shipper") {
		return
	}
	pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{
		Name:  "log-shipper",
		Image: services.From(r).LogShipperImage,
	})
}
```

This [webhook handler](webhooks.md#webhooks-on-built-in-kinds) adds a `log-shipper` container to a Pod once. A second call leaves the Pod alone, because `kube.HasContainer` finds the container.

<a name="finding-containers"></a>
## Finding containers

`kube.Container` returns a pointer to the container of a Pod with that name. It returns `nil` when there is none. The pointer points into the Pod, so a change through it changes the Pod:

```go
// controllers/logshipper/inject.go
if shipper := kube.Container(pod, "log-shipper"); shipper != nil {
	shipper.Image = services.From(r).LogShipperImage
}
```

`kube.HasContainer` answers the same question with a `bool`. The functions look at `Spec.Containers`. They do not look at init containers.

<a name="reading-labels-and-annotations"></a>
## Reading labels and annotations

`kube.HasLabel` and `kube.HasAnnotation` tell whether an object carries a key. They do not look at the value. Use them when the key alone is the signal:

```go
// controllers/logshipper/inject.go
if kube.HasAnnotation(pod, "logging.acme.io/skip") {
	return
}
```

They work on any object that has metadata: a Pod, a LogPipeline or a Namespace. For a value, read the map yourself with `pod.GetLabels()["app"]`.

<a name="reading-and-setting-environment-variables"></a>
## Reading and setting environment variables

`kube.Env` returns the value of a variable of a container. It returns an empty string when the container does not set the variable. It also returns an empty string when the variable takes its value from a source, such as a Secret. `kube.SetEnv` sets a plain value. It replaces a variable of that name, and it adds one when there is none:

```go
// controllers/logshipper/inject.go
shipper := kube.Container(pod, "log-shipper")
if kube.Env(shipper, "LOG_LEVEL") == "" {
	kube.SetEnv(shipper, "LOG_LEVEL", "info")
}
```

`SetEnv` replaces a variable even when it came from a source. A variable that the user set with `valueFrom` becomes a plain value.

<a name="checking-the-state-of-an-object"></a>
## Checking the state of an object

`kube.PodReady` is true when the `Ready` condition of a Pod is true. `kube.IsDeleting` is true when an object has a deletion timestamp. Together they count the Pods of a LogPipeline that ship logs:

```go
// controllers/logpipeline/reconcile.go
pods, err := r.List[corev1.Pod](map[string]string{"logging.acme.io/pipeline": pipeline.Name})
if err != nil {
	return operator.Fail(err)
}

shipping := int32(0)
for _, pod := range pods {
	if kube.PodReady(pod) && !kube.IsDeleting(pod) {
		shipping++
	}
}
pipeline.Status.Shipping = shipping
```

`r.List` reads from the cache, so the controller must declare the kind. Add `Reads[corev1.Pod]()` to it, or `Watches[corev1.Pod]()` when a change of a Pod must run the reconcile again. See [declaring what you read](reading.md#declaring-what-you-read).

<a name="what-is-included"></a>
## What is included

Capstan mirrors only what an operator needs. Everything else is plain Go: add the library you like to `go.mod`, and build it in [`services.New`](services.md#using-other-libraries).

| Included | Where |
|---|---|
| Console commands | [Console](console.md) |
| Scheduler | [Console](console.md#scheduling-tasks) |
| Structured logs | [Logging](logging.md) |
| A clock you can freeze | [Time](time.md) |
| HTTP client with fakes | [Services](services.md#reusable-http-clients) |

| Not included | Use instead |
|---|---|
| Database | Any Go driver, such as `pgx` or `database/sql` |
| Cache | Any Go cache library |
| Queue | Any Go queue client |
| Mail | Any Go mail library |

The framework also mirrors packages for events, processes and `log.With`. They are not wired into the operator yet, so do not call them. Tracing is wired: see [OpenTelemetry](opentelemetry.md).

<a name="available-helpers"></a>
## Available helpers

| Function | Returns |
|---|---|
| `kube.Container(pod, name)` | The container, or `nil` |
| `kube.HasContainer(pod, name)` | Whether the container exists |
| `kube.HasLabel(obj, key)` | Whether the label is set, whatever its value |
| `kube.HasAnnotation(obj, key)` | Whether the annotation is set, whatever its value |
| `kube.IsDeleting(obj)` | Whether the object has a deletion timestamp |
| `kube.PodReady(pod)` | Whether the `Ready` condition of the Pod is true |
| `kube.Env(container, name)` | The plain value of a variable, or an empty string |
| `kube.SetEnv(container, name, value)` | Nothing. It sets the variable |

<a name="testing-helpers"></a>
## Testing helpers

The helpers have no dependencies, so a test builds a Pod and calls them. Test your own handler the same way. A handler is a function that takes a request and a Pod:

```go
// controllers/logshipper/inject_test.go
package logshipper_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/kube"

	"logging-operator/controllers/logshipper"
	"logging-operator/services"
)

func TestInjectAddsTheLogShipperOnce(t *testing.T) {
	pod := &corev1.Pod{Name: "web-0"}
	ctx := operator.WithServices(t.Context(), &services.Services{LogShipperImage: "log-shipper:1"})
	request := operator.NewRequestWithContext(ctx, pod)

	logshipper.Inject(request, pod)
	logshipper.Inject(request, pod)

	if got := len(pod.Spec.Containers); got != 1 || !kube.HasContainer(pod, "log-shipper") {
		t.Errorf("len(pod.Spec.Containers) = %d, want 1 with a log-shipper container", got)
	}
}
```

To test that the API server calls the handler for the right Pods, create a Pod with the label in a [cluster test](testing.md#testing-webhooks-and-rules).
