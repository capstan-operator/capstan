# Upgrade log

Each release lists its breaking changes here, oldest release first. Your agent applies every section newer than your starting version.

## v0.1.11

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
NotReadyf("Frozen", "nothing is applied")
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

## v0.1.18

### `Options.Requires` declares a kind of another project

**Search for:** a `KindOf` line in `Resources` for a kind whose CRD another project ships, and a copy of that CRD in your `deploy/` folder.

```go
// before
Resources: []operator.Kind{
	operator.KindOf(v1.GroupVersion, &v1.VirtualCluster{}),
	operator.KindOf(k3k.GroupVersion, &k3k.Cluster{}),
},
// after
Resources: []operator.Kind{
	operator.KindOf(v1.GroupVersion, &v1.VirtualCluster{}),
},
Requires: []operator.Kind{
	operator.KindOf(k3k.GroupVersion, &k3k.Cluster{}),
},
```

A required kind joins the scheme, so `Owns`, `Reads`, `Apply` and the generated RBAC work as for your own kinds. The framework writes no CRD for it. At start, `run` and `dev` fail when the cluster does not serve it. A type in both `Resources` and `Requires` is an error.

What to do:

1. Move the `KindOf` line from `Resources` to `Requires`.
2. Delete the CRD of that kind from your `deploy/` folder, then run `capstan build`.
3. Install the CRD of the other project in the cluster before you start the operator.
### `operator.InAllNamespaces()` lists every namespace

**Search for:** a `List` from a namespaced subject that must see other namespaces, done today with a second client or an index on a cluster-scoped copy.

`r.List[v1.Site](nil, operator.InAllNamespaces())` reads every namespace from the cache. `ListBy` and `ListKind` take it too. `Get`, `Require`, `Exists` and `GetKind` return an error with it.

What to do: replace the workaround with the option. Nothing changes for a read without it.

## v0.1.19

### `operatortest` installs required kinds of protected groups

**Search for:** a `Requires` kind whose group is `k8s.io`, `kubernetes.io` or ends in `.k8s.io` or `.kubernetes.io`, such as `gateway.networking.k8s.io`.

Before, `operatortest.New` failed with `protected groups must have approval annotation` when it installed the test CRD for such a kind. Now the test CRD carries `api-approved.kubernetes.io` and the test starts.

What to do: remove any workaround, such as a test CRD you installed yourself. Nothing changes for other groups, and the real CRD is still the one of the other project.

### `schema.Default` takes a map for a map field

**Search for:** a map field, such as `map[string]string`, that you fill in `Reconcile` because `schema.Default` refused the value.

`schema.Field(&s.Labels, schema.Default(map[string]string{"tier": "gold"}))` is valid. The CRD carries the map as the default of the field, and the API server fills it in, also for the object of a settings kind. `build` refuses a map whose key or value type does not fit the field.

What to do: move the default from the reconcile to `Rules()`, then run `capstan build` and apply the CRDs again.

## v0.1.20

### Two pattern rules on one field are a build error

**Search for:** a `schema.Field` with two `schema.Pattern` rules.

Before, the second `schema.Pattern` replaced the first without a message. Now `capstan build` and the tests fail with `pattern declared twice`. `schema.Semver()` counts as a pattern rule.

What to do: join the two expressions into one `schema.Pattern`. For a version field, use `schema.Semver()` instead.

### `Patch` uses one field manager per subject

**Search for:** `.Patch(` in a controller, on an object that more than one subject patches.

Each subject now server-side applies with its own field manager, `<name>/<group>/<kind>/<namespace>/<subject>`, so two subjects, also of two kinds with one namespace and name, that patch different keys of one shared object keep each other's keys. A core kind has no group, so its manager is `<name>/<kind>/<namespace>/<subject>`. Keys written by an earlier release stay owned by the old shared manager. A key that no subject sends any more is therefore never removed.

What to do: nothing, unless a subject stopped sending a key before this upgrade. Remove such a key by hand once, with `kubectl edit` or a patch.

### The framework no longer writes the status of a subject it does not own

**Search for:** `c.Reconcile(` with a function whose subject is a built-in kind, such as `*appsv1.Deployment`, or a kind in `Options.Requires`.

Before, the framework wrote `observedGeneration`, `Ready` and the selector on the status of any subject. For a built-in kind or a required kind this raced with the controller that owns it: a rollout could look finished too early. Now it writes the status only on kinds in `Options.Resources`, and `capstan build` no longer grants `<resource>/status` for any other subject.

What to do: nothing, unless you read `Ready` on a built-in or required subject. Put that condition on a resource of your own, and apply the RBAC again.

### `Result.CompleteTo` takes the scope of the subject

**Search for:** `.CompleteTo(` in a test helper.

Before, `CompleteTo` read the scope of the subject from its namespace, so a namespaced subject without a namespace was refused as cluster-scoped. Now it takes `subjectNamespaced bool` after the subject, the scope of the subject kind.

What to do: pass `true` for a namespaced subject kind, `false` for a cluster-scoped one. Most code calls `operatortest.Reconcile`, which does it for you.

### `operatortest.New` and `operatortest.Reconcile` take different options

**Search for:** `operatortest.WithObjects`, `WithOwned`, `WithIndex` or `WithMemberObjects` passed to `operatortest.New` or to a helper such as `tests.New`, and a helper that takes `...operatortest.Option` and passes them to `operatortest.Reconcile`.

Before, both functions took `operatortest.Option` and each ignored the options of the other, so `operatortest.New(t, opts, operatortest.WithObjects(secret))` dropped the Secret without a message. Now `New` takes `operatortest.Option` and `Reconcile` takes `operatortest.ReconcileOption`. `Env`, `WithServices`, `WithContext`, `WithHTTP`, `WithNow`, `WithExec`, `WithLogs` and `WithMemberLogs` fit both. `Timeout`, `WithMember` and `WithExtraNamespace` fit only `New`. `WithOwned`, `WithObjects`, `WithIndex` and `WithMemberObjects` fit only `Reconcile`.

What to do: the compiler names each call that is wrong. Create the objects with `cluster.Create` instead of passing them to `New`. Change the type of a helper that forwards options to `operatortest.Reconcile` from `...operatortest.Option` to `...operatortest.ReconcileOption`.

### A faked pod answers only in the test namespace

**Search for:** `cluster.Pod(name).Answers` and `cluster.Pod(name).Logs` in a test whose subject lives in `cluster.OtherNamespace()`.

`r.Exec` and `r.Logs` read the pod in the namespace of the subject. The fake of `cluster.Pod(name)` now answers for the pod of that name in the test namespace only, as the real call would. Before, it answered for a pod of that name in any namespace.

What to do: give the subject the test namespace, or fake the pod with `operatortest.WithExec` and `operatortest.WithLogs`, which answer in any namespace.

### `NotReadyf` is gone, `NotReady` takes an error or a format

**Search for:** `NotReadyf(`.

```go
// before
return NotReadyf("Frozen", "nothing is applied")
return operator.Apply(sts).NotReadyf("Waiting", "%d pods", n)
// after
return operator.NotReady("Frozen", "nothing is applied")
return operator.Apply(sts).NotReady("Waiting", "%d pods", n)
```

`NotReady(reason, errOrFormat, args...)` is the only form, on `operator` and on a result. An error retries with backoff. A format string waits for a watch event. `RequeueAfter` overrides both. Any other argument type, or a `nil`, is reported as a misuse.

What to do: rename each `NotReadyf` to `NotReady`. A call with an error does not change.

### `Result.Readiness()` returns a `metav1.Condition`

**Search for:** `.Readiness()`, the `Readiness` type.

```go
// before
if got := result.Readiness(); got != nil && !got.Ready { ... }
// after
if got := result.Readiness(); got != nil && got.Status != metav1.ConditionTrue { ... }
```

The `Readiness` type and its `Ready` field are removed. `Readiness()` returns `*metav1.Condition`, with `Status`, `Reason` and `Message`, or `nil` when the result sets no `Ready`.

What to do: replace a read of `Ready` with a check of `Status == metav1.ConditionTrue`.
