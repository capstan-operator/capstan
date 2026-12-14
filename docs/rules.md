# Schema Rules

- [Introduction](#introduction)
- [Declaring rules](#declaring-rules)
    - [Rules on fields](#rules-on-fields)
    - [Defaults](#defaults)
    - [Rules that compare fields](#rules-that-compare-fields)
- [Rules for nested fields](#rules-for-nested-fields)
- [Rules for list items](#rules-for-list-items)
- [Changing a field after creation](#changing-a-field-after-creation)
- [Deprecating a field](#deprecating-a-field)
- [When a rule is wrong](#when-a-rule-is-wrong)
- [Available rules](#available-rules)
- [Testing rules](#testing-rules)

<a name="introduction"></a>
## Introduction

A user may write any value in a `Bucket` file. A negative number of replicas or a bucket name with a capital letter must not reach your reconcile. You can check the value in code, but then the user sees the error late, in a condition.

Schema rules move the check to the API server. The user gets an error at once, from `kubectl apply`. Your reconcile only sees objects that passed.

You write the rules in Go, in a `Rules` method on the spec. The framework turns them into the CRD schema when you run `capstan build`.

```go
// api/v1/bucket.go
func (s *BucketSpec) Rules() schema.Rules {
	return schema.For(s,
		schema.Field(&s.Region, schema.In("eu-west-1", "us-east-1"), schema.Default("eu-west-1"), schema.Immutable()),
		schema.Field(&s.Replicas, schema.Min(1), schema.Max(3), schema.Default(1)),
		schema.Field(&s.Name, schema.Min(3), schema.Max(63), schema.Pattern(`^[a-z0-9][a-z0-9-]*$`)),
	)
}
```

No comment markers are used. Each field is named by its pointer, as in `&s.Replicas`. A misspelled field does not compile.

<a name="declaring-rules"></a>
## Declaring rules

`schema.For` takes a pointer to the struct and a list of rules. The rules for one field go in `schema.Field`. The framework matches each pointer to its `json` tag.

<a name="rules-on-fields"></a>
### Rules on fields

A field may have several rules. They all apply. The rule names follow the OpenAPI words, so an example from another tool is easy to translate.

```go
// api/v1/bucket.go
schema.Field(&s.Replicas, schema.Min(1), schema.Max(3))
```

`Min` and `Max` mean different things for different types. On a number, they are the lowest and the highest value. On a string, they are the shortest and the longest length. On a slice, they are the fewest and the most items.

<a name="defaults"></a>
### Defaults

`schema.Default` gives the value that the API server writes when the user leaves the field out. Your reconcile never sees an empty field.

```go
// api/v1/bucket.go
schema.Field(&s.Quota, schema.Default("10Gi"))
```

Write the default in the form that fits the field. A `resource.Quantity` takes a string such as `"10Gi"`. A `metav1.Duration` takes a string such as `"30s"`. A number takes a number.

A field that has a default is not required. Add `schema.Required()` to the same field when you want both.

<a name="rules-that-compare-fields"></a>
### Rules that compare fields

A rule on one field cannot look at another field. For that, write a CEL rule. CEL is the expression language of the Kubernetes API server.

Put `schema.CEL` in `schema.For`, next to the fields. The first argument is the expression, and the second is the message the user sees.

```go
// api/v1/bucket.go
func (s *BucketSpec) Rules() schema.Rules {
	return schema.For(s,
		schema.Field(&s.Replicas, schema.Min(1), schema.Max(3), schema.Default(1)),
		schema.CEL("self.replicas <= 1 || self.region == 'eu-west-1'", "replicas need the region eu-west-1"),
	)
}
```

In the expression, `self` is the object that the `Rules` method belongs to. Use `oldSelf` to compare with the stored object. A rule that uses `oldSelf` runs on updates only.

A `Rules` method on the kind itself, such as `func (b *Bucket) Rules()`, puts a rule on the whole object, so `self` includes `metadata`. The API server reports a failure of such a rule at the path `metadata`.

<a name="rules-for-nested-fields"></a>
## Rules for nested fields

Give a nested struct its own `Rules` method. The framework calls `Rules` on every struct it meets, so the rules follow the type wherever you use it. This also works behind a pointer.

```go
// api/v1/bucket.go
type BucketSpec struct {
	Lifecycle LifecycleSpec `json:"lifecycle"`
}

type LifecycleSpec struct {
	ExpireAfterDays int32 `json:"expireAfterDays,omitempty"`
}

func (s *LifecycleSpec) Rules() schema.Rules {
	return schema.For(s, schema.Field(&s.ExpireAfterDays, schema.Min(1), schema.Default(30)))
}
```

A user who writes no `lifecycle:` at all still gets `expireAfterDays: 30`. The framework gives each parent of a defaulted field a default of its own.

Do not set `schema.Default` on an object whose fields have defaults. `build` fails and tells you to remove it.

<a name="rules-for-list-items"></a>
## Rules for list items

Use `schema.Each` for the items of a slice. It takes a pointer to the slice and a function that returns the rules of one item.

```go
// api/v1/bucket.go
type BucketSpec struct {
	Grants []Grant `json:"grants,omitempty"`
}

type Grant struct {
	Principal string `json:"principal"`
	Access    string `json:"access"`
}

func (s *BucketSpec) Rules() schema.Rules {
	return schema.For(s,
		schema.Field(&s.Grants, schema.Max(10)),
		schema.Each(&s.Grants, func(g *Grant) schema.Rules {
			return schema.For(g, schema.Field(&g.Access, schema.In("read", "write")))
		}),
	)
}
```

`schema.Max(10)` on the slice limits the number of items. The `Each` function limits what an item may hold. `Each` may also nest in another `Each`.

<a name="changing-a-field-after-creation"></a>
## Changing a field after creation

Some fields must not change once the object exists. The region of a bucket is one. Add `schema.Immutable()` and the API server refuses any update that changes the field.

```go
// api/v1/bucket.go
schema.Field(&s.Region, schema.In("eu-west-1", "us-east-1"), schema.Immutable())
```

The message is `region is immutable`. The rule runs on updates, so a user may still choose the value at creation.

To forbid shrinking instead of any change, use a CEL rule with `oldSelf`. The Bucket example uses one for its quota.

<a name="deprecating-a-field"></a>
## Deprecating a field

Mark a field as deprecated when you replace it. The message goes first in the description of the field, so `kubectl explain` shows it.

```go
// api/v1/bucket.go
schema.Field(&s.MaxSize, schema.Deprecated("use spec.quota"))
```

The message must say what to use instead. An empty message fails `build`. To learn how to replace a field without a new version, read [API Versions](versions.md).

<a name="when-a-rule-is-wrong"></a>
## When a rule is wrong

The framework checks every rule against the type of its field. Three examples: `schema.Pattern` on a number, `schema.Max(1.5)` on a string, or a default of the wrong type. Each is a mistake in your code, not in the user's file.

`capstan build` fails with the kind, the path of the field and the reason. The tests fail too, because `operatortest` builds the same CRDs when it boots.

```text
Bucket: Bucket.Spec: replicas: Pattern("^[0-9]+$") needs a string, field is int32
```

A CEL rule is checked the same way. `operatortest` compiles every `schema.CEL` rule with the compiler of the API server, and applies the cost limits of the API server. A misspelled field or a rule that costs too much fails `go test` before the API server starts. The error names the kind, the place of the rule and the compiler message:

```text
Bucket: spec x-kubernetes-validations[0] "self.retension >= 90": 1:5: undefined field 'retension'
```

A pointer that does not point into the spec makes `schema.Field` panic with the name of the spec. This happens when you pass a copy of a field.

<a name="available-rules"></a>
## Available rules

| Rule | Fits | What the API server does |
|---|---|---|
| `schema.Required()` | any field | Refuses an object that leaves the field out |
| `schema.Default(value)` | any field | Writes the value when the field is absent |
| `schema.Min(n)` | number, string, slice | Refuses a value below `n`, a string shorter than `n`, or fewer than `n` items |
| `schema.Max(n)` | number, string, slice | Refuses a value above `n`, a string longer than `n`, or more than `n` items |
| `schema.In(values...)` | any field | Refuses a value that is not in the list |
| `schema.Pattern(re)` | string | Refuses a string that does not match the regular expression |
| `schema.Immutable()` | any field | Refuses an update that changes the field |
| `schema.Deprecated(message)` | any field | Puts the message first in the description |
| `schema.CEL(rule, message)` | the whole object | Refuses an object for which the expression is false |
| `schema.Each(&slice, fn)` | slice of structs | Applies the rules of `fn` to each item |

`schema.Min` and `schema.Max` on a string or a slice need a whole number that is zero or more.

<a name="testing-rules"></a>
## Testing rules

The API server enforces the rules, so test them against a real API server. Each test gets its own server and its own namespace.

Use `AssertCreateRejected` and `AssertUpdateRejected`. Both take a piece of the error message, and both fail the test when the object is accepted.

```go
// tests/feature/schema_test.go
package feature_test

import (
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"

	"bucket-operator/api/v1"
	"bucket-operator/tests"
	"bucket-operator/tests/factory"
)

func TestFourReplicasAreRejectedByTheAPIServer(t *testing.T) {
	cluster := tests.New(t)

	cluster.AssertCreateRejected(factory.Bucket(func(b *v1.Bucket) { b.Spec.Replicas = 4 }), "replicas")
}

func TestChangingTheRegionIsRejectedByTheAPIServer(t *testing.T) {
	cluster := tests.New(t)
	cluster.Create(factory.Bucket())

	cluster.AssertUpdateRejected[v1.Bucket]("assets", "region is immutable", func(b *v1.Bucket) { b.Spec.Region = "us-east-1" })
}

func TestShrinkingTheQuotaIsRejectedByTheAPIServer(t *testing.T) {
	cluster := tests.New(t)
	cluster.Create(factory.Bucket())

	cluster.AssertUpdateRejected[v1.Bucket]("assets", "quota cannot shrink", func(b *v1.Bucket) {
		b.Spec.Quota = resource.MustParse("5Gi")
	})
}
```

To test a default, create an object with only a name and read it back with `cluster.Get`. The Bucket example does this in `TestAnEmptySpecGetsTheDefaults`, as [Resources](resources.md#testing-resources) shows.

To learn more, check out the guide's section on [declaring the spec](resources.md#declaring-the-spec).
