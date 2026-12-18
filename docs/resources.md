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
- [Resources of another project](#resources-of-another-project)
- [Testing resources](#testing-resources)

<a name="introduction"></a>
## Introduction

A resource is the API your users write. They run `kubectl apply` with a `Team` file, and your operator makes the namespace of the team. Kubernetes needs a CustomResourceDefinition (CRD) to accept that file.

You do not write the CRD. You describe the resource as a Go struct. When you run `capstan build`, the framework reads the struct and writes the CRD for you. The field names come from the `json` tags, and the descriptions come from the doc comments.

```go
// api/v1alpha1/team.go
package v1alpha1

import (
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/capstan-operator/capstan"
)

// Team is a group of people with a namespace of their own.
type Team struct {
	operator.Resource

	Spec   TeamSpec   `json:"spec,omitzero"`
	Status TeamStatus `json:"status,omitzero"`
}

func (t *Team) DeepCopyObject() runtime.Object { return operator.Copy(t) }
```

`operator.Resource` holds the kind, the API version and the object metadata. That is why you can write `Name: "alpha"` in a struct literal. Nothing is generated, so a new field needs no extra step.

This page builds the `Team` of the [team-operator example](https://github.com/capstan-operator/examples/tree/0.x/team-operator). Its types are in [`api/v1alpha1/team.go`](https://github.com/capstan-operator/examples/blob/0.x/team-operator/api/v1alpha1/team.go).

<a name="creating-a-resource"></a>
## Creating a resource

Run `make:resource` to write the files of a new resource. The command asks for the group, unless `api/<version>/groupversion.go` already names it. Pass `--group` to skip the question.

```shell
capstan make:resource Team --group=platform.acme.io --version=v1alpha1 --short=tm
```

The version is the only one under `api/`, or `v1` in a new project. Pass `--version` for another, such as `v1alpha1`. With several versions, the command fails and lists them until you pass `--version`. Pass `--field` to name the spec field, which is `message` by default. The reconcile copies it into `status.message`.

The command writes the API types, a controller, a factory and two tests. It adds one line to `controllers/controllers.go` and one line to `Resources` in `bootstrap/app.go`. It never edits another file, and it refuses to overwrite a file that exists. To learn about the controller, read [Controllers](controllers.md).

<a name="the-group-and-version"></a>
### The group and version

Each API version has a `groupversion.go` file. It holds the one value that names the group and the version.

```go
// api/v1alpha1/groupversion.go
package v1alpha1

import "k8s.io/apimachinery/pkg/runtime/schema"

var GroupVersion = schema.GroupVersion{Group: "platform.acme.io", Version: "v1alpha1"}
```

Users write `apiVersion: platform.acme.io/v1alpha1` in their files. To add a second version, read [API Versions](versions.md).

<a name="the-resource-file"></a>
### The resource file

The resource file holds the resource, its spec, its status and its rules. It has no `init`. You list each kind in `Resources` of the options in `bootstrap/app.go`.

```go
// bootstrap/app.go
func Options() operator.Options {
	return operator.Options{
		Name:  "platform",
		Group: "platform.acme.io",

		Resources: []operator.Kind{
			operator.KindOf(v1alpha1.GroupVersion, &v1alpha1.Team{}),
		},

		Controllers: controllers.All,
	}
}
```

`make:resource` adds the line for you. `Resources` builds the scheme of this operator, and nothing is shared between two operators in one process. The framework adds the list type as `TeamList`, so you never write it. Boot panics when `DeepCopyObject` does not return `operator.Copy`.

A controller or a webhook can name a kind that is not in `Resources`. The operator then fails at start, and so does `operatortest.New`. The message names the kind and shows the line to add:

```text
Team is not in Options.Resources: add operator.KindOf(v1alpha1.GroupVersion, &v1alpha1.Team{}) to Resources in bootstrap
```

<a name="declaring-the-spec"></a>
## Declaring the spec

The spec is the desired state. It is a plain struct with `json` tags.

```go
// api/v1alpha1/team.go
// TeamSpec is the desired state of a Team.
type TeamSpec struct {
	// Members are the users who may edit the objects of the team namespace.
	Members []string `json:"members"`
	// Quota limits what the team namespace may use.
	Quota Quota `json:"quota,omitzero"`
	// AllowFrom lists the teams whose namespaces may reach the team namespace.
	AllowFrom []string `json:"allowFrom,omitempty"`
}
```

Use the real Kubernetes types where they fit: `resource.Quantity` for sizes, `metav1.Duration` for durations and `intstr.IntOrString` for ports. The framework knows how to describe them in the schema. A type that has no schema, such as a channel, fails `build` with the name of the field.

Rules for each field, such as a minimum or a default, go in a `Rules` method. To learn how, read [Schema Rules](rules.md).

<a name="required-and-optional-fields"></a>
### Required and optional fields

A field is required when its tag has neither `omitempty` nor `omitzero`. An object field is never required. A field with a default is not required either, because the API server fills it in.

`Members` above is required, because its tag has neither. `AllowFrom` is optional. Put `omitempty` on every field that a user may leave out. Use `omitzero` for a struct such as `Quota` or `resource.Quantity`, because `omitempty` does not omit a struct. The two tags mean the same for the CRD, so `go fix` can change `omitempty` into `omitzero` on a field without changing the schema.

<a name="descriptions"></a>
### Descriptions

The doc comment of a type or a field becomes its description in the CRD. `kubectl explain team.spec.members` shows it to your users.

`capstan build` reads the comments from the source of your module. Write them as full sentences, as `Members are the users who may edit the objects of the team namespace.`

<a name="nested-types"></a>
### Nested types

A field may hold another struct, a slice or a map. Each nested struct may have its own `Rules` method, and the rules follow the type wherever you use it.

```go
// api/v1alpha1/team.go
// Quota is the compute limit of a team namespace.
type Quota struct {
	// CPU is the total CPU limit of the namespace.
	CPU resource.Quantity `json:"cpu,omitzero"`
	// Memory is the total memory limit of the namespace.
	Memory resource.Quantity `json:"memory,omitzero"`
}
```

A struct that embeds another with `json:",inline"` has the fields of the inner struct at its own level.

<a name="declaring-the-status"></a>
## Declaring the status

The status is the observed state. Embed `operator.Status` in it and add the fields you want to show.

```go
// api/v1alpha1/team.go
// TeamStatus is the observed state of a Team.
type TeamStatus struct {
	operator.Status
	// Namespace is the namespace of the team.
	Namespace string `json:"namespace,omitempty"`
}
```

`operator.Status` holds `Conditions`, `ObservedGeneration` and `Selector`. The framework writes them. The `Ready` condition comes from the objects you apply, as [Results and Status](results.md#computing-ready) explains.

A resource that has a `Status` field gets the status subresource. Users cannot change the status with `kubectl edit`, and a change to the status does not run the reconcile again.

You set your own fields in the reconcile, and the framework writes them when they changed. There is no call to update the status. To see this, read [Reconciling](reconciling.md#writing-the-status).

<a name="copying-objects"></a>
## Copying objects

Controllers copy objects often, so every resource needs `DeepCopyObject`. You write one line, and `operator.Copy` does the work. It copies every field, also the unexported ones.

```go
// api/v1alpha1/team.go
func (t *Team) DeepCopyObject() runtime.Object { return operator.Copy(t) }
```

The list type is `operator.List[Team]`. The framework adds it for you under the name `TeamList`.

<a name="naming-and-printing"></a>
## Naming and printing

The framework picks the names from the kind. The plural of `Team` is `teams`, and the CRD is `teams.platform.acme.io`. Convention does the rest, and a small method on the resource changes a setting.

<a name="short-names"></a>
### Short names

Add `ShortNames` to give users a shorter word for `kubectl`.

```go
// api/v1alpha1/team.go
func (t *Team) ShortNames() []string { return []string{"tm"} }
```

Now `kubectl get tm` works.

<a name="printer-columns"></a>
### Printer columns

A kind without `Columns` gets a `Ready` column and an `Age` column when the status has a `Ready` condition. A kind with `Columns` gets exactly the list it returns after `NAME`, and nothing else.

```go
// api/v1alpha1/team.go
func (*Team) Columns() []operator.Column {
	return []operator.Column{
		operator.ReadyColumn(),
		{Name: "Namespace", JSONPath: ".status.namespace"},
		operator.AgeColumn(),
	}
}
```

```shell
kubectl get teams
```

```text
NAME    READY   NAMESPACE    AGE
alpha   True    team-alpha   5s
beta    True    team-beta    5s
```

Four helpers build the usual columns.

| Helper | Column |
|---|---|
| `operator.ReadyColumn()` | `Ready`, the status of the `Ready` condition |
| `operator.AgeColumn()` | `Age`, the age of the object |
| `operator.ReadyReason(name)` | the reason of the `Ready` condition |
| `operator.ReadyMessage(name)` | the message of the `Ready` condition |

To show the reason instead of the status, use `ReadyReason`. This example ends with `AgeColumn`, because a list that leaves it out has no age.

```go
// api/v1alpha1/team.go
func (*Team) Columns() []operator.Column {
	return []operator.Column{
		operator.ReadyReason("Status"),
		{Name: "Namespace", JSONPath: ".status.namespace"},
		operator.AgeColumn(),
	}
}
```

```text
NAME    STATUS   NAMESPACE    AGE
alpha   Ready    team-alpha   5s
beta    Ready    team-beta    5s
```

A column has the type `string` unless you set `Type`.

<a name="cluster-scoped-resources"></a>
### Cluster-scoped resources

A resource lives in a namespace unless you say otherwise. Add `Scope` for a resource that belongs to the whole cluster.

```go
// api/v1alpha1/team.go
func (*Team) Scope() operator.Scope { return operator.ClusterScoped }
```

A `Team` is cluster-scoped, because each team gets a namespace of its own and so no namespace can hold the team. A cluster-scoped subject has no namespace to give to the objects it applies. To learn what to do, read [Reconciling](reconciling.md#owning-objects-of-a-cluster-scoped-resource).

<a name="scaling-with-kubectl"></a>
## Scaling with kubectl

A resource scales with `kubectl scale` and with a HorizontalPodAutoscaler when it has an integer `replicas` field in the spec and in the status.

```go
// api/v1alpha1/team.go
type TeamSpec struct {
	// Replicas is the number of CI runners that the team namespace keeps.
	Replicas int32 `json:"replicas,omitempty"`
}

type TeamStatus struct {
	operator.Status
	Replicas int32 `json:"replicas,omitempty"`
}
```

```shell
kubectl scale teams alpha --replicas=3
```

The framework turns on the scale subresource and writes `Status.Selector` for you. You write `Status.Replicas` in the reconcile.

<a name="changing-the-generated-schema"></a>
## Changing the generated schema

Rules cover most needs. When you need more, add a `Schema` method to the spec. It receives the generated schema and may edit it.

```go
// api/v1alpha1/team.go
import (
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/utils/ptr"
)

func (s *TeamSpec) Schema(props *apiextensionsv1.JSONSchemaProps) {
	member := props.Properties["members"].Items.Schema
	member.MinLength, member.MaxLength = ptr.To[int64](1), ptr.To[int64](253)
}
```

Rules cannot reach the items of a list of strings, so `Schema` limits the length of each member here. The framework calls `Schema` after it applies the rules. To mark a kind as deprecated, read [API Versions](versions.md).

<a name="resources-of-another-project"></a>
## Resources of another project

Your operator may own objects of a kind that another project defines, such as a `Cluster` of `k3k.io`. That project ships the CRD. If you list the kind in `Resources`, the framework writes a second CRD for it.

List it in `Requires` instead.

```go
// bootstrap/app.go
Resources: []operator.Kind{
	operator.KindOf(v1.GroupVersion, &v1.VirtualCluster{}),
},
Requires: []operator.Kind{
	operator.KindOf(k3k.GroupVersion, &k3k.Cluster{}),
},
```

The type declares only the fields you read and write. Give it `operator.Resource` and a `DeepCopyObject` that returns `operator.Copy`, as for any resource. For a cluster-scoped kind, add a `Scope` method.

A required kind joins the scheme. `Owns`, `Reads`, `Watches`, `Apply`, owner references, pruning and the generated RBAC work as for your own kinds. The framework writes no CRD for it. `capstan build`, `capstan dev`, the version checks, conversions and `make:version` skip it.

At start, `capstan run` and `capstan dev` check that the cluster serves each required kind. They stop with `k3k.io/v1beta1 Cluster is not served by the cluster; install it first` when it does not. Install the CRD of the other project yourself.

A type cannot be in both `Resources` and `Requires`. The framework refuses it and names the type.

<a name="testing-resources"></a>
## Testing resources

Every test that boots the operator also checks the copy of each registered resource. `operatortest.New` fails the test when a copy is not equal to the original or shares memory with it.

`operatortest.New` installs a CRD in the test cluster for each required kind, built from your type, so a reconcile can apply it. This is test setup only: the framework never writes that CRD for you. For a group under `k8s.io` or `kubernetes.io`, such as `gateway.networking.k8s.io`, the test CRD carries the `api-approved.kubernetes.io` annotation that the API server demands for these groups.

To see what a user would see, create an object with only the fields it requires and read it back. The API server fills in the defaults.

```go
// tests/feature/schema_test.go
package feature_test

import (
	"testing"

	"team-operator/api/v1alpha1"
	"team-operator/tests"
	"team-operator/tests/factory"
)

func TestAQuotaLeftOutDefaultsToFourCPUsAndEightGiOfMemory(t *testing.T) {
	cluster := tests.New(t)

	cluster.Create(factory.Team())

	quota := cluster.Get[v1alpha1.Team]("alpha").Spec.Quota
	if quota.CPU.String() != "4" || quota.Memory.String() != "8Gi" {
		t.Errorf("Spec.Quota = cpu %s, memory %s, want 4 and 8Gi", quota.CPU.String(), quota.Memory.String())
	}
}
```

Each test gets its own API server and its own namespace. The API server enforces the schema, so the test shows what a real cluster does. To test the rules, read [Testing rules](rules.md#testing-rules).

To learn more, check out the guide's section on [Schema Rules](rules.md#available-rules).
