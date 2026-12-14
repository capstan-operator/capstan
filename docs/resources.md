# Resources

- [Introduction](#introduction)
- [Creating a resource](#creating-a-resource)
    - [The group and version](#the-group-and-version)
    - [The resource file](#the-resource-file)
- [Declaring the spec](#declaring-the-spec)
    - [Required and optional fields](#required-and-optional-fields)
    - [Descriptions](#descriptions)
    - [Nested types](#nested-types)
- [Declaring the status](#declaring-the-status)
- [Copying objects](#copying-objects)
- [Naming and printing](#naming-and-printing)
    - [Short names](#short-names)
    - [Printer columns](#printer-columns)
    - [Cluster-scoped resources](#cluster-scoped-resources)
- [Scaling with kubectl](#scaling-with-kubectl)
- [Changing the generated schema](#changing-the-generated-schema)
- [Testing resources](#testing-resources)

<a name="introduction"></a>
## Introduction

A resource is the API your users write. They run `kubectl apply` with a `Bucket` file, and your operator makes the bucket. Kubernetes needs a CustomResourceDefinition (CRD) to accept that file.

You do not write the CRD. You describe the resource as a Go struct. When you run `capstan build`, the framework reads the struct and writes the CRD for you. The field names come from the `json` tags, and the descriptions come from the doc comments.

```go
// api/v1/bucket.go
package v1

import (
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/capstan-operator/capstan"
)

// Bucket is an object storage bucket managed by the operator.
type Bucket struct {
	operator.Resource

	Spec   BucketSpec   `json:"spec"`
	Status BucketStatus `json:"status"`
}

func (b *Bucket) DeepCopyObject() runtime.Object { return operator.Copy(b) }
```

`operator.Resource` holds the kind, the API version and the object metadata. That is why you can write `Name: "assets"` in a struct literal. Nothing is generated, so a new field needs no extra step.

<a name="creating-a-resource"></a>
## Creating a resource

Run `make:resource` to write the files of a new resource. The command asks for the group, unless `api/<version>/groupversion.go` already names it. Pass `--group` to skip the question.

```shell
capstan make:resource Bucket --group=storage.acme.io --short=bkt
```

The version is the only one under `api/`, or `v1` in a new project. Pass `--version` for another, such as `v1alpha1`. With several versions, the command fails and lists them until you pass `--version`. Pass `--field` to name the spec field, which is `message` by default. The reconcile copies it into `status.message`.

The command writes the API types, a controller, a factory and two tests. It adds one line to `controllers/controllers.go`. It never edits another file, and it refuses to overwrite a file that exists. To learn about the controller, read [Controllers](controllers.md).

<a name="the-group-and-version"></a>
### The group and version

Each API version has a `groupversion.go` file. It holds the one value that names the group and the version.

```go
// api/v1/groupversion.go
package v1

import "k8s.io/apimachinery/pkg/runtime/schema"

var GroupVersion = schema.GroupVersion{Group: "storage.acme.io", Version: "v1"}
```

Users write `apiVersion: storage.acme.io/v1` in their files. To add a second version, read [API Versions](versions.md).

<a name="the-resource-file"></a>
### The resource file

The resource file holds the resource, its spec, its status and its rules. Each resource registers itself in `init`.

```go
// api/v1/bucket.go
func init() {
	operator.Register(GroupVersion, &Bucket{})
}
```

`operator.Register` adds the kind to the scheme of the framework. It also registers the list type as `BucketList`, so you never write it. Registration panics when `DeepCopyObject` does not return `operator.Copy`.

<a name="declaring-the-spec"></a>
## Declaring the spec

The spec is the desired state. It is a plain struct with `json` tags.

```go
// api/v1/bucket.go
package v1

import "k8s.io/apimachinery/pkg/api/resource"

// BucketSpec is the desired state of a Bucket.
type BucketSpec struct {
	// Region is the region that holds the bucket. It cannot change.
	Region string `json:"region,omitempty"`
	// Quota is the maximum size of the bucket. It may grow, never shrink.
	Quota resource.Quantity `json:"quota,omitzero"`
	// Replicas is the number of regions that hold a copy.
	Replicas int32 `json:"replicas,omitempty"`
	// Name is the name of the bucket at the provider.
	Name string `json:"name,omitempty"`
	// Paused freezes the bucket: nothing is applied while it is true.
	Paused bool `json:"paused,omitempty"`
}
```

Use the real Kubernetes types where they fit: `resource.Quantity` for sizes, `metav1.Duration` for durations and `intstr.IntOrString` for ports. The framework knows how to describe them in the schema. A type that has no schema, such as a channel, fails `build` with the name of the field.

Rules for each field, such as a minimum or a default, go in a `Rules` method. To learn how, read [Schema Rules](rules.md).

<a name="required-and-optional-fields"></a>
### Required and optional fields

A field is required when its tag has neither `omitempty` nor `omitzero`. An object field is never required. A field with a default is not required either, because the API server fills it in.

Put `omitempty` on every field that a user may leave out. Use `omitzero` for a struct such as `resource.Quantity`, because `omitempty` does not omit a struct.

<a name="descriptions"></a>
### Descriptions

The doc comment of a type or a field becomes its description in the CRD. `kubectl explain bucket.spec.region` shows it to your users.

`capstan build` reads the comments from the source of your module. Write them as full sentences, as `Replicas is the number of regions that hold a copy.`

<a name="nested-types"></a>
### Nested types

A field may hold another struct, a slice or a map. Each nested struct may have its own `Rules` method, and the rules follow the type wherever you use it.

```go
// api/v1/bucket.go
type BucketSpec struct {
	Lifecycle LifecycleSpec `json:"lifecycle"`
}

type LifecycleSpec struct {
	ExpireAfterDays int32 `json:"expireAfterDays,omitempty"`
}
```

A struct that embeds another with `json:",inline"` has the fields of the inner struct at its own level.

<a name="declaring-the-status"></a>
## Declaring the status

The status is the observed state. Embed `operator.Status` in it and add the fields you want to show.

```go
// api/v1/bucket.go
// BucketStatus is the observed state of a Bucket.
type BucketStatus struct {
	operator.Status
	// Endpoint is the address that clients use to reach the bucket.
	Endpoint string `json:"endpoint,omitempty"`
}
```

`operator.Status` holds `Conditions`, `ObservedGeneration` and `Selector`. The framework writes them. The `Ready` condition comes from the objects you apply, as [Results and Status](results.md#computing-ready) explains.

A resource that has a `Status` field gets the status subresource. Users cannot change the status with `kubectl edit`, and a change to the status does not run the reconcile again.

You set your own fields in the reconcile, and the framework writes them when they changed. There is no call to update the status. To see this, read [Reconciling](reconciling.md#writing-the-status).

<a name="copying-objects"></a>
## Copying objects

Controllers copy objects often, so every resource needs `DeepCopyObject`. You write one line, and `operator.Copy` does the work. It copies every field, also the unexported ones.

```go
// api/v1/bucket.go
func (b *Bucket) DeepCopyObject() runtime.Object { return operator.Copy(b) }
```

The list type is `operator.List[Bucket]`. `operator.Register` adds it for you under the name `BucketList`.

<a name="naming-and-printing"></a>
## Naming and printing

The framework picks the names from the kind. The plural of `Bucket` is `buckets`, and the CRD is `buckets.storage.acme.io`. Convention does the rest, and a small method on the resource changes a setting.

<a name="short-names"></a>
### Short names

Add `ShortNames` to give users a shorter word for `kubectl`.

```go
// api/v1/bucket.go
func (b *Bucket) ShortNames() []string { return []string{"bkt"} }
```

Now `kubectl get bkt` works.

<a name="printer-columns"></a>
### Printer columns

When the status has a `Ready` condition, `kubectl get` shows a `Ready` column and an `Age` column. Add `Columns` to show more.

```go
// api/v1/bucket.go
func (b *Bucket) Columns() []operator.Column {
	return []operator.Column{{Name: "Endpoint", JSONPath: ".status.endpoint"}}
}
```

The framework places your columns between `Ready` and `Age`. A column has the type `string` unless you set `Type`.

<a name="cluster-scoped-resources"></a>
### Cluster-scoped resources

A resource lives in a namespace unless you say otherwise. Add `Scope` for a resource that belongs to the whole cluster.

```go
// api/v1/bucketclass.go
func (b *BucketClass) Scope() operator.Scope { return operator.ClusterScoped }
```

A cluster-scoped subject has no namespace to give to the objects it applies. To learn what to do, read [Reconciling](reconciling.md#owning-objects-of-a-cluster-scoped-resource).

<a name="scaling-with-kubectl"></a>
## Scaling with kubectl

A resource scales with `kubectl scale` and with a HorizontalPodAutoscaler when it has an integer `replicas` field in the spec and in the status.

```go
// api/v1/bucket.go
type BucketSpec struct {
	Replicas int32 `json:"replicas,omitempty"`
}

type BucketStatus struct {
	operator.Status
	Replicas int32 `json:"replicas,omitempty"`
}
```

```shell
kubectl scale buckets assets --replicas=3
```

The framework turns on the scale subresource and writes `Status.Selector` for you. You write `Status.Replicas` in the reconcile.

<a name="changing-the-generated-schema"></a>
## Changing the generated schema

Rules cover most needs. When you need more, add a `Schema` method to the spec. It receives the generated schema and may edit it.

```go
// api/v1/bucket.go
import apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

func (s *BucketSpec) Schema(props *apiextensionsv1.JSONSchemaProps) {
	props.Description = "The desired state of a Bucket."
}
```

The framework calls `Schema` after it applies the rules. To mark a kind as deprecated, read [API Versions](versions.md).

<a name="testing-resources"></a>
## Testing resources

Every test that boots the operator also checks the copy of each registered resource. `operatortest.New` fails the test when a copy is not equal to the original or shares memory with it.

To see what a user would see, create an object with only a name and read it back. The API server fills in the defaults.

```go
// tests/feature/schema_test.go
package feature_test

import (
	"testing"

	"bucket-operator/api/v1"
	"bucket-operator/tests"
)

func TestAnEmptySpecGetsTheDefaults(t *testing.T) {
	cluster := tests.New(t)
	cluster.Create(&v1.Bucket{Name: "bare"})

	bucket := cluster.Get[v1.Bucket]("bare")

	if bucket.Spec.Region != "eu-west-1" || bucket.Spec.Replicas != 1 {
		t.Errorf("bucket.Spec = %+v, want region eu-west-1 and 1 replica", bucket.Spec)
	}
}
```

Each test gets its own API server and its own namespace. The API server enforces the schema, so the test shows what a real cluster does. To test the rules, read [Testing rules](rules.md#testing-rules).

To learn more, check out the guide's section on [Schema Rules](rules.md#available-rules).
