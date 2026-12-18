# Upgrade log

Each release lists its breaking changes here, oldest release first. Your agent applies every section newer than your starting version.

## v0.1.16

### The controllers function is named `All`

**Search for:** `func Controllers(` in `controllers/controllers.go` and `controllers.Controllers` in `bootstrap/app.go`.

```go
// before
func Controllers(c *operator.Router, cfg *operator.Config) {}
Controllers: controllers.Controllers,
// after
func All(c *operator.Router, cfg *operator.Config) {}
Controllers: controllers.All,
```

The `Controllers` field of `operator.Options` keeps its name. `capstan make:resource` refuses a file that still has `func Controllers`, and tells you to rename it.

### `NotReady` takes an error, `NotReadyf` takes a format

**Search for:** `NotReady(` calls with a string message.

```go
// before
operator.NotReady("Frozen", "nothing is applied")
operator.NotReady("Failed", err)
// after
operator.NotReadyf("Frozen", "nothing is applied")
operator.NotReady("Failed", err)
```

The same split applies to the method: `result.NotReady(reason, err)` and `result.NotReadyf(reason, format, args...)`. A call with an error does not change.

### `Ready` after `NotReady` fails the test

**Search for:** a chain or an `if` where `.Ready(` runs on a result that already has `NotReady`.

```go
// before
return operator.Apply(sts).NotReadyf("Waiting", "not yet").Ready("Done", "ok")
// after
return operator.Apply(sts).NotReadyf("Waiting", "not yet")
```

`NotReady` always won, and `Ready` was ignored without a word. Now `operatortest.Reconcile` and a cluster run fail with `Ready("Done") after NotReady("Waiting") is ignored, NotReady wins: return early instead`. In production, the operator logs the same text once per controller, at warn level.

## v0.1.17

### `Columns()` is the full list of columns

**Search for:** `Columns()`.

```go
// before
func (*Team) Columns() []operator.Column {
	return []operator.Column{{Name: "Namespace", JSONPath: ".status.namespace"}}
}
// after
func (*Team) Columns() []operator.Column {
	return []operator.Column{
		operator.ReadyColumn(),
		{Name: "Namespace", JSONPath: ".status.namespace"},
		operator.AgeColumn(),
	}
}
```

The framework no longer adds `Ready` and `Age` around the columns of a kind that has `Columns()`. A kind without `Columns()` does not change. Use `operator.ReadyReason(name)` or `operator.ReadyMessage(name)` to show the reason or the message of the `Ready` condition.

## Next release

### Duration fields have `format: duration` in the CRD

**Search for:** fields of type `metav1.Duration` or `time.Duration` in your `Spec`.

The generated CRD gains `format: duration` on each of these fields:

```yaml
# before
timeout:
  type: string
# after
timeout:
  type: string
  format: duration
```

The API server now rejects a value that is not a duration, such as `soon`, when you apply the object. Before, it stored the value and the operator failed to read it.

What to do:

1. Run `capstan build` and commit the CRDs and `api/<version>/schema.json`. The breaking-change check accepts the new format.
2. Apply the CRDs again with `kubectl apply --server-side -f deploy/crds`.
3. Look for stored objects that hold an invalid duration. The API server refuses to update them until you fix the value.

`capstan apply` uses the format: it asks a duration as text and refuses `5 minutes`, and accepts `5m`.
