# API Versions

- [Introduction](#introduction)
- [Changing a version without breaking it](#changing-a-version-without-breaking-it)
    - [Adding a field](#adding-a-field)
    - [Renaming a field](#renaming-a-field)
- [Catching breaking changes](#catching-breaking-changes)
- [Adding a version](#adding-a-version)
- [Converting between versions](#converting-between-versions)
- [Deprecating a version](#deprecating-a-version)
- [Rewriting stored objects](#rewriting-stored-objects)
- [Testing versions](#testing-versions)

<a name="introduction"></a>
## Introduction

Users keep `Team` objects for years. Your operator changes in that time. If you remove a field or change its type, the objects that already exist stop matching the schema. Then `kubectl apply` of an old manifest fails.

The framework gives you two safe paths. You may change a version in a compatible way, and `capstan build` checks that it is compatible. When a change cannot be compatible, you add a version, such as `v1`, and write two small functions that convert between `v1alpha1` and `v1`. The framework serves the conversion itself.

The [team-operator example](https://github.com/capstan-operator/examples/tree/0.x/team-operator) serves `v1alpha1` only. This page follows the `Team` of that example through the changes of a later year. Most changes need no new version. Start with [changing a version without breaking it](#changing-a-version-without-breaking-it), and add a version only when `build` tells you to.

<a name="changing-a-version-without-breaking-it"></a>
## Changing a version without breaking it

<a name="adding-a-field"></a>
### Adding a field

Add the field to the spec with a default:

```go
// api/v1alpha1/team.go
func (s *TeamSpec) Rules() schema.Rules {
	return schema.For(s,
		schema.Field(&s.Replicas, schema.Default(1)),
	)
}
```

Objects that exist get the default when they are read, so you do not need a new version. See [available rules](rules.md#available-rules) for the rules a field may carry.

<a name="renaming-a-field"></a>
### Renaming a field

A rename removes a field and adds another, and `build` refuses a removal. Expand first, and contract in the next version.

Add the new field and mark the old one with `schema.Deprecated`. The message must say what to use instead:

```go
// api/v1alpha1/team.go
func (s *TeamSpec) Rules() schema.Rules {
	return schema.For(s,
		schema.Field(&s.AllowFrom, schema.Deprecated("use spec.ingressFrom")),
	)
}
```

The reconcile reads both fields, and the new one wins:

```go
// controllers/team/policy.go
from := team.Spec.IngressFrom
if len(from) == 0 {
	from = team.Spec.AllowFrom
}
```

Remove the old field in the next version. See [deprecating a field](rules.md#deprecating-a-field) for what the message does.

<a name="catching-breaking-changes"></a>
## Catching breaking changes

`capstan build` compares your types with `api/<version>/schema.json`, the schema it wrote the last time it succeeded. It fails when a field is removed, changes type or changes default inside the same version. Commit these files with your code. The guard also checks CEL rules, `Immutable()`, `format`, int-or-string, preserve-unknown-fields and list-map-keys: adding or changing one is breaking, and removing a rule is allowed.

```shell
capstan build
```

When `build` finds a breaking change, it names the kind and the field, and it writes nothing. A change that is safe makes `build` write the new `schema.json` with the other files. `capstan build --check` compares and writes nothing, so it is the form to run in CI.

To make a change that is not compatible, add a version. The guard checks each version on its own, so the new version may differ from the old one.

<a name="adding-a-version"></a>
## Adding a version

`make:version` takes the new version and the kind:

```shell
capstan make:version v1 Team
```

```text
created api/v1/team.go
created api/v1/groupversion.go
created api/v1alpha1/team_conversion.go
created api/v1alpha1/team_conversion_test.go
updated bootstrap/app.go
Next: move controllers/team to v1 when you need its new fields
```

The command writes its files once, and it never changes the controller:

| File | What the command does |
|---|---|
| `api/v1/team.go`, `api/v1/groupversion.go` | Writes a copy of the newest version |
| `api/v1alpha1/team_conversion.go` | Writes empty `TeamToV1` and `TeamFromV1` |
| `bootstrap/app.go` | Adds `operator.KindOf(v1.GroupVersion, &v1.Team{})` to `Resources`, and `operator.Converts(v1alpha1.TeamToV1, v1alpha1.TeamFromV1)` to `Conversions` |
| `api/v1alpha1/team_conversion_test.go` | Writes a round-trip test |

`v1` becomes the stored version and the hub: the version that the API server writes to etcd. Older versions convert to the hub and back. Write a new version only for a kind that really changed, and give the version name a Kubernetes form such as `v1`, `v1beta1` or `v2alpha1`.

The controller keeps working on `v1alpha1`. The API server converts each object to the version the operator watches. Move `controllers/team` to `v1` when it needs the new fields.

The bootstrap lists both versions and the conversion between them. Nothing registers itself in `init`:

```go
// bootstrap/app.go
Resources: []operator.Kind{
	operator.KindOf(v1alpha1.GroupVersion, &v1alpha1.Team{}),
	operator.KindOf(v1.GroupVersion, &v1.Team{}),
},

Conversions: []operator.Conversion{
	operator.Converts(v1alpha1.TeamToV1, v1alpha1.TeamFromV1),
},
```

A conversion that names a kind outside `Resources` stops the operator at start, and so does a kind with two versions and no conversion.

With two versions, `capstan build` writes the conversion webhook into the CRD. The operator serves it on the webhook port with a certificate it makes and renews. Run two or more replicas, as `capstan about` says.

<a name="converting-between-versions"></a>
## Converting between versions

The command writes both functions empty. Write only what you changed in `api/v1`. Say the `v1` spec drops `allowFrom`, which `v1alpha1` keeps as the old name of `ingressFrom`:

```go
// api/v1alpha1/team_conversion.go
package v1alpha1

import (
	"slices"

	v1 "team-operator/api/v1"
)

func TeamToV1(in *Team, out *v1.Team) {
	if len(in.Spec.IngressFrom) == 0 {
		out.Spec.IngressFrom = slices.Clone(in.Spec.AllowFrom)
	}
}

func TeamFromV1(in *v1.Team, out *Team) {
	out.Spec.AllowFrom = slices.Clone(in.Spec.IngressFrom)
}
```

The framework copies each field that has the same JSON name in both versions, so the functions only handle the fields you moved. A `v1` field that `v1alpha1` cannot hold goes into an annotation of the `v1alpha1` object, and it comes back when the object returns to `v1`. An update made through `v1alpha1` does not lose it.

A conversion cannot fail, and it reads nothing from the cluster. It gets two objects and fills the second from the first.

<a name="deprecating-a-version"></a>
## Deprecating a version

Give the old type a `Deprecated` method:

```go
// api/v1alpha1/team.go
func (t *Team) Deprecated() string { return "platform.acme.io/v1alpha1 is deprecated, use v1" }
```

The CRD marks the version as deprecated, and `kubectl` prints the message to everyone who still uses it.

<a name="rewriting-stored-objects"></a>
## Rewriting stored objects

After the deploy, etcd may still hold objects in `v1alpha1`. `capstan migrate` rewrites every stored object in the stored version of its CRD, and it removes the old versions from `status.storedVersions` of the CRD:

```shell
capstan migrate
```

```text
teams.platform.acme.io: rewrote 42 objects in v1, stored versions now [v1]
```

The command needs the CRDs installed and a cluster in your kubeconfig. It skips a kind that is already stored in one version only. When it has run, delete the old version from your code. Kubernetes refuses to drop a version that `status.storedVersions` still lists.

> [!WARNING]
> The rewrite makes the API server convert each stored object, so the conversion webhook must be running. Deploy the new operator before you run `capstan migrate`.

<a name="testing-versions"></a>
## Testing versions

`AssertRoundTrip` converts an object to the hub and back, and it fails the test when the object changed. `make:version` writes this test for you:

```go
// api/v1alpha1/team_conversion_test.go
package v1alpha1_test

import (
	"testing"

	"github.com/capstan-operator/capstan/operatortest"

	"team-operator/api/v1"
	"team-operator/bootstrap"
	"team-operator/tests/factory"
)

func TestATeamSurvivesARoundTripThroughV1(t *testing.T) {
	operatortest.AssertRoundTrip[v1.Team](t, bootstrap.Options(), factory.Team())
}
```

A field that you renamed in `v1` and forgot in `TeamToV1` fails this test. The factory builds a full object, so the test sees each field.

The test cluster serves conversions as a real cluster does. Create an object in one version, and read it in the other:

```go
// tests/feature/versions_test.go
func TestAV1alpha1TeamIsReadBackAsV1(t *testing.T) {
	cluster := tests.New(t)

	cluster.Create(factory.Team(func(team *v1alpha1.Team) { team.Spec.AllowFrom = []string{"beta"} }))

	cluster.AssertThat[v1.Team]("alpha", "the renamed ingress", func(team *v1.Team) bool {
		return slices.Equal(team.Spec.IngressFrom, []string{"beta"})
	})
}
```

`cluster.Operator().Command("migrate")` runs the command against the test cluster, and `AssertSuccess` checks its status.

To learn more, check out the testing guide's section on [testing the whole operator](testing.md#testing-the-whole-operator).
