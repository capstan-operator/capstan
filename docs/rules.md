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
    - [Versions](#versions)
- [Testing rules](#testing-rules)

<a name="introduction"></a>
## Introduction

A user may write any value in a `Team` file. An empty list of members or a team name with a capital letter must not reach your reconcile. You can check the value in code, but then the user sees the error late, in a condition.

Schema rules move the check to the API server. The user gets an error at once, from `kubectl apply`. Your reconcile only sees objects that passed.

You write the rules in Go, in a `Rules` method on the spec. The framework turns them into the CRD schema when you run `capstan build`.

```go
// api/v1alpha1/team.go
func (s *TeamSpec) Rules() schema.Rules {
	return schema.For(s,
		schema.Field(&s.Members, schema.Required(), schema.Min(1), schema.Max(100)),
		schema.Field(&s.AllowFrom, schema.Max(50)),
	)
}
```

No comment markers are used. Each field is named by its pointer, as in `&s.Members`. A misspelled field does not compile.

The rules on this page come from the [team-operator example](https://github.com/capstan-operator/examples/tree/0.x/team-operator). Its rules are in [`api/v1alpha1/team.go`](https://github.com/capstan-operator/examples/blob/0.x/team-operator/api/v1alpha1/team.go).

<a name="declaring-rules"></a>
## Declaring rules

`schema.For` takes a pointer to the struct and a list of rules. The rules for one field go in `schema.Field`. The framework matches each pointer to its `json` tag.

<a name="rules-on-fields"></a>
### Rules on fields

A field may have several rules. They all apply. The rule names follow the OpenAPI words, so an example from another tool is easy to translate.

```go
// api/v1alpha1/team.go
schema.Field(&s.Members, schema.Min(1), schema.Max(100))
```

`Min` and `Max` mean different things for different types. On a number, they are the lowest and the highest value. On a string, they are the shortest and the longest length. On a slice, they are the fewest and the most items.

<a name="defaults"></a>
### Defaults

`schema.Default` gives the value that the API server writes when the user leaves the field out. Your reconcile never sees an empty field.

```go
// api/v1alpha1/team.go
schema.Field(&q.Memory, schema.Default("8Gi"))
```

Write the default in the form that fits the field. A `resource.Quantity` takes a string such as `"8Gi"`. A `metav1.Duration` takes a string such as `"30s"`. A number takes a number. A map field takes a map of the same key and value types.

```go
// api/v1alpha1/team.go
schema.Field(&s.Labels, schema.Default(map[string]string{"tier": "gold"}))
```

The CRD carries the map as the default of the field. `build` refuses a map whose key or value type does not fit.

A field that has a default is not required. Add `schema.Required()` to the same field when you want both.

<a name="rules-that-compare-fields"></a>
### Rules that compare fields

A rule on one field cannot look at another field. For that, write a CEL rule. CEL is the expression language of the Kubernetes API server.

Put `schema.CEL` in `schema.For`, next to the fields. The first argument is the expression, and the second is the message the user sees.

```go
// api/v1alpha1/team.go
func (t *Team) Rules() schema.Rules {
	return schema.For(t,
		schema.CEL(`self.metadata.name.size() <= 57 && self.metadata.name.matches('`+label+`')`, "The name must be a DNS label of at most 57 characters."),
		schema.CEL("!has(self.spec.allowFrom) || !(self.metadata.name in self.spec.allowFrom)", "A team cannot allow itself."),
	)
}
```

In the expression, `self` is the object that the `Rules` method belongs to. Use `oldSelf` to compare with the stored object. A rule that uses `oldSelf` runs on updates only.

The method above belongs to the kind itself, so it puts a rule on the whole object. Then `self` includes `metadata`, and a rule may compare the name with a field of the spec. The API server reports a failure of such a rule at the path `metadata`. A `Rules` method on `TeamSpec` puts a rule on the spec only.

<a name="rules-for-nested-fields"></a>
## Rules for nested fields

Give a nested struct its own `Rules` method. The framework calls `Rules` on every struct it meets, so the rules follow the type wherever you use it. This also works behind a pointer.

```go
// api/v1alpha1/team.go
type TeamSpec struct {
	Quota Quota `json:"quota,omitzero"`
}

func (q *Quota) Rules() schema.Rules {
	return schema.For(q,
		schema.Field(&q.CPU, schema.Default("4")),
		schema.Field(&q.Memory, schema.Default("8Gi")),
	)
}
```

A user who writes no `quota:` at all still gets `cpu: "4"` and `memory: 8Gi`. The framework gives each parent of a defaulted field a default of its own.

Do not set `schema.Default` on an object whose fields have defaults. `build` fails and tells you to remove it.

<a name="rules-for-list-items"></a>
## Rules for list items

Use `schema.Each` for the items of a slice. It takes a pointer to the slice and a function that returns the rules of one item.

```go
// api/v1alpha1/team.go
type TeamSpec struct {
	Grants []Grant `json:"grants,omitempty"`
}

type Grant struct {
	Group string `json:"group"`
	Role  string `json:"role"`
}

func (s *TeamSpec) Rules() schema.Rules {
	return schema.For(s,
		schema.Field(&s.Grants, schema.Max(10)),
		schema.Each(&s.Grants, func(g *Grant) schema.Rules {
			return schema.For(g, schema.Field(&g.Role, schema.In("view", "edit")))
		}),
	)
}
```

`schema.Max(10)` on the slice limits the number of grants. The `Each` function limits what a grant may hold. `Each` may also nest in another `Each`.

<a name="changing-a-field-after-creation"></a>
## Changing a field after creation

Some fields must not change once the object exists. The cost center of a team is one, because the bills of the past stay with it. Add `schema.Immutable()` and the API server refuses any update that changes the field.

```go
// api/v1alpha1/team.go
schema.Field(&s.CostCenter, schema.Pattern(`^cc-[0-9]{4}$`), schema.Immutable())
```

The message is `costCenter is immutable`. The rule runs on updates, so a user may still choose the value at creation.

To limit a change instead of forbidding it, use a CEL rule with `oldSelf`. This one stops a team from losing more than half of its members at once:

```go
// api/v1alpha1/team.go
schema.CEL("self.members.size() * 2 >= oldSelf.members.size()", "a team cannot lose more than half of its members at once")
```

<a name="deprecating-a-field"></a>
## Deprecating a field

Mark a field as deprecated when you replace it. The message goes first in the description of the field, so `kubectl explain` shows it.

```go
// api/v1alpha1/team.go
schema.Field(&s.AllowFrom, schema.Deprecated("use spec.ingressFrom"))
```

The message must say what to use instead. An empty message fails `build`. To learn how to replace a field without a new version, read [API Versions](versions.md).

<a name="when-a-rule-is-wrong"></a>
## When a rule is wrong

The framework checks every rule against the type of its field. Three examples: `schema.Pattern` on a number, `schema.Max(1.5)` on a string, or a default of the wrong type. Each is a mistake in your code, not in the user's file.

`capstan build` fails with the kind, the path of the field and the reason. The tests fail too, because `operatortest` builds the same CRDs when it boots.

```text
Team: Team.Spec: replicas: Pattern("^[0-9]+$") needs a string, field is int32
```

A CEL rule is checked the same way. `operatortest` compiles every `schema.CEL` rule with the compiler of the API server, and applies the cost limits of the API server. A misspelled field or a rule that costs too much fails `go test` before the API server starts. The error names the kind, the place of the rule and the compiler message:

```text
Team: spec x-kubernetes-validations[0] "self.membres.size() >= 1": 1:5: undefined field 'membres'
```

A pointer that does not point into the spec makes `schema.Field` panic with the name of the spec. This happens when you pass a copy of a field.

<a name="available-rules"></a>
## Available rules

| Rule | Fits | What the API server does |
|---|---|---|
| `schema.Required()` | any field | Refuses an object that leaves the field out |
| `schema.Default(value)` | any field | Writes the value when the field is absent. A map field takes a map |
| `schema.Min(n)` | number, string, slice | Refuses a value below `n`, a string shorter than `n`, or fewer than `n` items |
| `schema.Max(n)` | number, string, slice | Refuses a value above `n`, a string longer than `n`, or more than `n` items |
| `schema.In(values...)` | any field | Refuses a value that is not in the list |
| `schema.Pattern(re)` | string | Refuses a string that does not match the regular expression |
| `schema.Semver()` | string | Refuses a string that is not a semantic version. Narrow it with `RequireVPrefix()`, `NoPrerelease()`, `NoBuild()`, `Prerelease(re)` and `Build(re)` |
| `schema.Immutable()` | any field | Refuses an update that changes the field |
| `schema.Deprecated(message)` | any field | Puts the message first in the description |
| `schema.CEL(rule, message)` | the whole object | Refuses an object for which the expression is false |
| `schema.Each(&slice, fn)` | slice of structs | Applies the rules of `fn` to each item |

`schema.Min` and `schema.Max` on a string or a slice need a whole number that is zero or more.

A field has one pattern: `schema.Pattern` and `schema.Semver` cannot share a field.

<a name="versions"></a>
### Versions

`schema.Semver()` accepts a semantic version 2.0.0 with an optional leading `v`: `1.30.2`, `v1.30.2`, `v1.30.2-k3s1` or `v2.0.0-rc.1+b5`. It refuses leading zeros, `1.2` and `1.2.3.4`. Chain methods narrow it, and the API server gets one combined `pattern`.

```go
// api/v1alpha1/cluster.go
schema.Field(&s.Version, schema.Semver())
schema.Field(&s.KubernetesVersion, schema.Semver().RequireVPrefix().NoPrerelease().NoBuild())
schema.Field(&s.K3sVersion, schema.Semver().RequireVPrefix().Prerelease(`k3s[0-9]+`).NoBuild())
schema.Field(&s.K0sVersion, schema.Semver().RequireVPrefix().NoPrerelease().Build(`k0s\.[0-9]+`))
```

| Method | Effect |
|---|---|
| `RequireVPrefix()` | The leading `v` is mandatory |
| `NoPrerelease()` | Refuses `-rc.1` |
| `NoBuild()` | Refuses `+b5` |
| `Prerelease(re)` | Needs a pre-release part and replaces its identifiers by `re` |
| `Build(re)` | Needs a build part and replaces its identifiers by `re` |

`capstan build` fails when `Semver` is on a field that is not a string, when `NoPrerelease` and `Prerelease` meet on one field, when `NoBuild` and `Build` meet on one field, when the regular expression of `Prerelease` or `Build` is empty, does not compile, or holds `^` or `$` anywhere (write `\$` for a literal dollar), and when a field has a second pattern rule (`Pattern` and `Semver` in any mix).

For any other version shape, use `schema.Pattern`.

<a name="testing-rules"></a>
## Testing rules

The API server enforces the rules, so test them against a real API server. Each test gets its own server and its own namespace.

Use `AssertCreateRejected` and `AssertUpdateRejected`. Both take a piece of the error message, and both fail the test when the object is accepted.

```go
// tests/feature/schema_test.go
package feature_test

import (
	"testing"

	"team-operator/api/v1alpha1"
	"team-operator/tests"
	"team-operator/tests/factory"
)

func TestATeamWithoutMembersIsRejected(t *testing.T) {
	cluster := tests.New(t)

	cluster.AssertCreateRejected(factory.Team(func(team *v1alpha1.Team) { team.Spec.Members = nil }), "members")
	cluster.AssertCreateRejected(factory.Team(func(team *v1alpha1.Team) { team.Spec.Members = []string{} }), "members")
}

func TestChangingTheCostCenterIsRejectedByTheAPIServer(t *testing.T) {
	cluster := tests.New(t)
	cluster.Create(factory.Team(func(team *v1alpha1.Team) { team.Spec.CostCenter = "cc-1001" }))

	cluster.AssertUpdateRejected[v1alpha1.Team]("alpha", "costCenter is immutable", func(team *v1alpha1.Team) {
		team.Spec.CostCenter = "cc-2002"
	})
}

func TestLosingMostOfTheMembersAtOnceIsRejectedByTheAPIServer(t *testing.T) {
	cluster := tests.New(t)
	cluster.Create(factory.Team(func(team *v1alpha1.Team) {
		team.Spec.Members = []string{"ada@acme.io", "grace@acme.io", "linus@acme.io"}
	}))

	cluster.AssertUpdateRejected[v1alpha1.Team]("alpha", "cannot lose more than half", func(team *v1alpha1.Team) {
		team.Spec.Members = []string{"ada@acme.io"}
	})
}
```

The first test is [`tests/feature/schema_test.go`](https://github.com/capstan-operator/examples/blob/0.x/team-operator/tests/feature/schema_test.go) of the example.

To test a default, create an object with only its required fields and read it back with `cluster.Get`. The Team example does this in `TestAQuotaLeftOutDefaultsToFourCPUsAndEightGiOfMemory`, as [Resources](resources.md#testing-resources) shows.

To learn more, check out the guide's section on [declaring the spec](resources.md#declaring-the-spec).
