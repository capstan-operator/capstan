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

Users keep Website objects for years. Your operator changes in that time. If you remove a field or change its type, the objects that already exist stop matching the schema. Then `kubectl apply` of an old manifest fails.

The framework gives you two safe paths. You may change a version in a compatible way, and `operator build` checks that it is compatible. When a change cannot be compatible, you add a version, such as `v2`, and write two small functions that convert between `v1` and `v2`. The framework serves the conversion itself.

Most changes need no new version. Start with [changing a version without breaking it](#changing-a-version-without-breaking-it), and add a version only when `build` tells you to.

<a name="changing-a-version-without-breaking-it"></a>
## Changing a version without breaking it

<a name="adding-a-field"></a>
### Adding a field

Add the field to the spec with a default:

```go
// api/v1/website.go
func (s *WebsiteSpec) Rules() schema.Rules {
	return schema.For(s,
		schema.Field(&s.CacheTTL, schema.Default("1h")),
	)
}
```

Objects that exist get the default when they are read, so you do not need a new version. See [available rules](rules.md#available-rules) for the rules a field may carry.

<a name="renaming-a-field"></a>
### Renaming a field

A rename removes a field and adds another, and `build` refuses a removal. Expand first, and contract in the next version.

Add the new field and mark the old one with `schema.Deprecated`. The message must say what to use instead:

```go
// api/v1/website.go
func (s *WebsiteSpec) Rules() schema.Rules {
	return schema.For(s,
		schema.Field(&s.Origin, schema.Deprecated("use spec.address")),
	)
}
```

The reconcile reads both fields, and the new one wins:

```go
// controllers/website/config.go
address := site.Spec.Address
if address == "" {
	address = site.Spec.Origin
}
```

Remove the old field in the next version. See [deprecating a field](rules.md#deprecating-a-field) for what the message does.

<a name="catching-breaking-changes"></a>
## Catching breaking changes

`operator build` compares your types with `api/<version>/schema.json`, the schema it wrote the last time it succeeded. It fails when a field is removed, changes type or changes default inside the same version. Commit these files with your code.

```shell
operator build
```

When `build` finds a breaking change, it names the kind and the field, and it writes nothing. A change that is safe makes `build` write the new `schema.json` with the other files. `operator build --check` compares and writes nothing, so it is the form to run in CI.

To make a change that is not compatible, add a version. The guard checks each version on its own, so the new version may differ from the old one.

<a name="adding-a-version"></a>
## Adding a version

`make:version` takes the new version and the kind:

```shell
operator make:version v2 Website
```

```text
Version v2 created. Move controllers/website to v2 when you need its new fields.
```

The command writes its files once, and it never changes the controller:

| File | What the command does |
|---|---|
| `api/v2/website.go`, `api/v2/groupversion.go` | Writes a copy of the newest version |
| `api/v1/conversion.go` | Writes empty `ToV2` and `FromV2` |
| `api/v1/website.go` | Adds `operator.Converts(ToV2, FromV2)` to `init()` |
| `api/v1/conversion_test.go` | Writes a round-trip test |

`v2` becomes the stored version and the hub: the version that the API server writes to etcd. Older versions convert to the hub and back. Write a new version only for a kind that really changed, and give the version name a Kubernetes form such as `v2`, `v1beta1` or `v2alpha1`.

The controller keeps working on `v1`. The API server converts each object to the version the operator watches. Move `controllers/website` to `v2` when it needs the new fields.

With two versions, `operator build` writes the conversion webhook into the CRD. The operator serves it on the webhook port with a certificate it makes and renews. Run two or more replicas, as `operator about` says.

<a name="converting-between-versions"></a>
## Converting between versions

The command writes both functions empty. Write only what you changed in `api/v2`. Say the v2 spec splits `address` into `host` and `port`:

```go
// api/v1/conversion.go
package v1

import (
	"fmt"
	"strconv"
	"strings"

	v2 "website-operator/api/v2"
)

func ToV2(in *Website, out *v2.Website) {
	host, port, _ := strings.Cut(in.Spec.Address, ":")
	out.Spec.Host = host
	if n, err := strconv.Atoi(port); err == nil {
		out.Spec.Port = int32(n)
	}
}

func FromV2(in *v2.Website, out *Website) {
	out.Spec.Address = fmt.Sprintf("%s:%d", in.Spec.Host, in.Spec.Port)
}
```

The framework copies each field that has the same JSON name in both versions, so the functions only handle the fields you moved. A `v2` field that `v1` cannot hold goes into an annotation of the `v1` object, and it comes back when the object returns to `v2`. An update made through `v1` does not lose it.

A conversion cannot fail, and it reads nothing from the cluster. It gets two objects and fills the second from the first.

<a name="deprecating-a-version"></a>
## Deprecating a version

Give the old type a `Deprecated` method:

```go
// api/v1/website.go
func (w *Website) Deprecated() string { return "web.acme.io/v1 is deprecated, use v2" }
```

The CRD marks the version as deprecated, and `kubectl` prints the message to everyone who still uses it.

<a name="rewriting-stored-objects"></a>
## Rewriting stored objects

After the deploy, etcd may still hold objects in `v1`. `operator migrate` rewrites every stored object in the stored version of its CRD, and it removes the old versions from `status.storedVersions` of the CRD:

```shell
operator migrate
```

```text
websites.web.acme.io: rewrote 42 objects in v2, stored versions now [v2]
```

The command needs the CRDs installed and a cluster in your kubeconfig. It skips a kind that is already stored in one version only. When it has run, delete the old version from your code. Kubernetes refuses to drop a version that `status.storedVersions` still lists.

> [!WARNING]
> The rewrite makes the API server convert each stored object, so the conversion webhook must be running. Deploy the new operator before you run `operator migrate`.

<a name="testing-versions"></a>
## Testing versions

`AssertRoundTrip` converts an object to the hub and back, and it fails the test when the object changed. `make:version` writes this test for you:

```go
// api/v1/conversion_test.go
package v1_test

import (
	"testing"

	"github.com/capstan-operator/capstan/operatortest"

	v2 "website-operator/api/v2"
	"website-operator/tests/factory"
)

func TestWebsiteSurvivesARoundTripThroughV2(t *testing.T) {
	operatortest.AssertRoundTrip[v2.Website](t, factory.Website())
}
```

A field that you split in `v2` and forgot in `ToV2` fails this test. The factory builds a full object, so the test sees each field.

The test cluster serves conversions as a real cluster does. Create an object in one version, and read it in the other:

```go
// tests/feature/versions_test.go
func TestAV1WebsiteIsReadBackAsV2(t *testing.T) {
	cluster := tests.New(t)

	cluster.Create(factory.Website())

	cluster.AssertThat[v2.Website]("docs", "the address split", func(w *v2.Website) bool {
		return w.Spec.Host == "docs.acme.io" && w.Spec.Port == 8443
	})
}
```

`cluster.Operator().Command("migrate")` runs the command against the test cluster, and `AssertSuccess` checks its status.

To learn more, check out the testing guide's section on [testing the whole operator](testing.md#testing-the-whole-operator).
