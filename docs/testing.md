# Testing

- [Introduction](#introduction)
- [Writing tests](#writing-tests)
    - [Running tests](#running-tests)
- [Configuring your tests](#configuring-your-tests)
- [Building objects with factories](#building-objects-with-factories)
- [Testing a reconcile without a cluster](#testing-a-reconcile-without-a-cluster)
- [Testing the whole operator](#testing-the-whole-operator)
    - [Creating and changing objects](#creating-and-changing-objects)
    - [Waiting for the operator](#waiting-for-the-operator)
    - [Testing webhooks and rules](#testing-webhooks-and-rules)
    - [Testing commands](#testing-commands)
    - [Testing member clusters](#testing-member-clusters)
- [Faking outside systems](#faking-outside-systems)
    - [Faking HTTP calls](#faking-http-calls)
    - [Faking commands in pods](#faking-commands-in-pods)
    - [Faking pod logs](#faking-pod-logs)
    - [Moving the clock](#moving-the-clock)
    - [Asserting metrics](#asserting-metrics)
- [Snapshot testing](#snapshot-testing)
- [Available assertions](#available-assertions)
- [Available options](#available-options)

<a name="introduction"></a>
## Introduction

An operator acts on a cluster, so a test needs a cluster. A test that fakes the Kubernetes client checks your fakes, not your operator. The framework starts a real API server for you instead.

`tests.New` boots your operator against that API server and returns a cluster handle. You create an object, and the operator reconciles it as it does in production. Then you assert what the cluster holds:

```go
// tests/feature/team_test.go
package feature_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	"team-operator/tests"
	"team-operator/tests/factory"
)

func TestATeamCreatesItsNamespace(t *testing.T) {
	cluster := tests.New(t)

	cluster.Create(factory.Team())

	cluster.AssertExists[corev1.Namespace]("team-alpha")
}
```

`factory.Team()` builds a valid Team named `alpha`. `cluster.Create` stores it, and `AssertExists` waits for the Namespace that the reconcile applies. Most of your tests look like this one, because a test that goes through the API server checks your rules, webhooks and controllers together. The tests on this page come from the [team-operator example](https://github.com/capstan-operator/examples/tree/0.x/team-operator), with a few extensions.

<a name="writing-tests"></a>
## Writing tests

Operator tests are ordinary Go tests, so you run them with the tools you already use. The tests of the whole operator live in `tests/feature`, in the `feature_test` package. Tests of one piece of code, such as a reconcile function, sit beside the code.

Each test builds its own operator with `tests.New`, which `tests/tests.go` defines:

```go
// tests/tests.go
package tests

import (
	"testing"

	"github.com/capstan-operator/capstan/operatortest"

	"team-operator/bootstrap"
)

func New(t testing.TB, with ...operatortest.Option) *operatortest.Cluster {
	return operatortest.New(t, bootstrap.Options(), with...)
}
```

`operatortest.New` builds the operator from [`bootstrap.Options`](structure.md#bootstrap-and-services), as `main.go` does. Here `tests.New` adds nothing. An operator that calls an outside system swaps that client for a fake here, so no test reaches the network. The tests share one API server for the whole package, and each test gets a namespace of its own. Cluster-scoped objects that a test creates are deleted when the test ends. Tests may run in parallel with `t.Parallel()`.

When an assertion fails, it reports the failure with what it saw last, and it stops the test.

<a name="running-tests"></a>
### Running tests

Run your tests with Go's test runner:

```shell
go test ./...

go test ./tests/feature -run Team
```

The API server and etcd come from the Kubernetes test binaries. Set `KUBEBUILDER_ASSETS` to a folder that holds them. When it is not set, the framework downloads the binaries that match your `k8s.io/api` version once, and keeps them for the next run. The first run needs network access.

`capstan test` runs `go test` for you and does that download first. It prints one line for each package as it finishes, then a table with the tests that passed, failed and were skipped in each package and the time each package took, and the five slowest tests. When a test fails, it prints the output of the failing tests only. A build error is shown with the message of the compiler. The exit code is the one of `go test`.

```shell
capstan test

capstan test ./tests/feature --filter Team

capstan test --coverage --parallel 2

capstan test ./... -- -race -count=1
```

`--filter` is `go test -run`, `--parallel` is `go test -p` and `--coverage` adds the coverage of each package to the table. Package patterns come first and default to `./...`. Everything after `--` goes to `go test` unchanged. A project that does not import `operatortest` in a test file does not need the Kubernetes test binaries, so `capstan test` does not download them.

<a name="configuring-your-tests"></a>
## Configuring your tests

Options change the operator for one test. Pass them to `tests.New`:

```go
// tests/feature/team_test.go
cluster := tests.New(t, operatortest.Timeout(30*time.Second))
```

`operatortest.Timeout` sets how long an assertion waits. `operatortest.Env` sets environment variables for the test, so `services.New` reads them as it reads them in production. Keep what every test needs in `tests.New`, so each test names only what it changes. See [available options](#available-options) for the others.

<a name="building-objects-with-factories"></a>
## Building objects with factories

A factory returns a valid object and takes functions that change it. `make:resource` writes one for each kind in `tests/factory`:

```go
// tests/factory/team.go
package factory

import "team-operator/api/v1alpha1"

func Team(modify ...func(*v1alpha1.Team)) *v1alpha1.Team {
	team := &v1alpha1.Team{
		Name: "alpha",
		Spec: v1alpha1.TeamSpec{Members: []string{"ada@acme.io"}},
	}

	for _, m := range modify {
		m(team)
	}

	return team
}
```

A test changes only what it is about: `factory.Team(func(team *v1alpha1.Team) { team.Spec.AllowFrom = []string{"beta"} })`. A test that cannot read its object at a glance has hidden its subject.

<a name="testing-a-reconcile-without-a-cluster"></a>
## Testing a reconcile without a cluster

A reconcile is a function from a request and a subject to a result. `operatortest.Reconcile` runs it without a cluster, and it returns the outcome. It is fast, so use it for each branch of the reconcile:

```go
// controllers/team/reconcile_test.go
package team_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"

	"github.com/capstan-operator/capstan/operatortest"

	"team-operator/api/v1alpha1"
	"team-operator/controllers/team"
	"team-operator/tests/factory"
)

func reconcile(t *testing.T, modify ...func(*v1alpha1.Team)) (*v1alpha1.Team, *operatortest.Outcome) {
	t.Helper()
	subject := factory.Team(modify...)

	return subject, operatortest.Reconcile(t, team.Reconcile, subject)
}

func TestItAppliesANamespaceARoleBindingAQuotaAndANetworkPolicyForTheTeam(t *testing.T) {
	_, outcome := reconcile(t)

	outcome.Applied[corev1.Namespace]("team-alpha")
	outcome.Applied[rbacv1.RoleBinding]("members")
	outcome.Applied[corev1.ResourceQuota]("limits")
	outcome.Applied[networkingv1.NetworkPolicy]("ingress")
}
```

The `reconcile` helper builds the team and runs the function, so a test names only what it changes. The framework completes the result as it does before it applies: names, namespaces and labels are filled. `Applied[T](name)` returns the object of that kind and name, and it fails the test when there is none. `Patched[T](name)` does the same for patched objects.

The outcome answers the questions a result can ask:

| Method | Returns |
|---|---|
| `outcome.Applied[T](name)` | The applied object of that kind and name |
| `outcome.AppliedTo[T](member, name)` | The object of that kind and name applied to that member cluster |
| `outcome.Patched[T](name)` | The patched object of that kind and name |
| `outcome.Pruned[T]()` | The names of the existing owned objects that the result deletes |
| `outcome.RequeueAfter()` | The delay the result asked for, or zero |
| `outcome.AssertReady(reason)` | The result sets `Ready` to true with that reason |
| `outcome.AssertNotReady(reason)` | The result sets `Ready` to false with that reason |
| `outcome.Released()` | Whether a finalizer asked to remove the finalizer |
| `outcome.Events()` | The events recorded on the result |
| `outcome.AssertSnapshot()` | Matches every applied object as YAML against the test snapshot |
| `outcome.Result` | The result itself, with `Applied()`, `Readiness()` and more |

To give the reconcile objects that exist, use `operatortest.WithOwned` for the objects the subject owns and `operatortest.WithObjects` for the objects it reads. See [testing results](results.md#testing-results) and [testing reads](reading.md#testing-reads).

<a name="testing-the-whole-operator"></a>
## Testing the whole operator

<a name="creating-and-changing-objects"></a>
### Creating and changing objects

`cluster.Create` stores an object. An object with no namespace goes to the namespace of the test. `Update` reads an object, applies your change and writes it back, and it retries on a conflict. `UpdateStatus` does the same for the status. `Delete` removes an object:

```go
// tests/feature/team_test.go
cluster.Create(factory.Team())
cluster.Update[v1alpha1.Team]("alpha", func(team *v1alpha1.Team) { team.Spec.Quota.CPU = resource.MustParse("2") })
cluster.Delete[v1alpha1.Team]("alpha")
```

`cluster.Get[T](name)` returns the object once it exists. `cluster.GetIn[T](namespace, name)` does the same in another namespace.

<a name="waiting-for-the-operator"></a>
### Waiting for the operator

The operator works while your test runs. An assertion that looks at the cluster therefore waits: it checks every 50 milliseconds, and it fails the test when the timeout passes. The default timeout is 10 seconds. Change it with `operatortest.Timeout`.

`AssertThat` waits until a function holds for the object. The second argument names what you wait for, and the failure message repeats it:

```go
// tests/feature/team_test.go
cluster.AssertThat[v1alpha1.Team]("alpha", "its namespace in the status", func(team *v1alpha1.Team) bool {
	return team.Status.Namespace == "team-alpha"
})
cluster.AssertReady[v1alpha1.Team]("alpha", "Ready")
```

`AssertReady` and `AssertNotReady` wait until the `Ready` condition is True or False with the reason you name. Use `AssertCondition` for any other condition:

```go
// tests/feature/team_test.go
cluster.AssertNotReady[v1alpha1.Team]("beta", "QuotaExceeded")
```

`AssertReconciled` waits until the operator has handled the latest change to the spec. It waits for `status.observedGeneration` to equal `metadata.generation`. Use it between an update and the next step, so the test never sleeps:

```go
// tests/feature/team_test.go
cluster.Update[v1alpha1.Team]("alpha", func(team *v1alpha1.Team) { team.Spec.Members = 5 })
cluster.AssertReconciled[v1alpha1.Team]("alpha")
```

`AssertMissing` waits until an object is gone. `cluster.Operator().AssertNoMetric(name)` waits until the metric has no series left, for example after `Delete` on every series. The assertions never sleep for a fixed time, so a test does not slow down when the operator is fast.

<a name="testing-webhooks-and-rules"></a>
### Testing webhooks and rules

The test API server runs your `Rules()`, your CEL rules and your webhooks. `AssertCreateRejected` creates an object and fails the test unless the API server refuses it with a message that contains your text. `AssertUpdateRejected` does the same for a change to an object that exists:

```go
// tests/feature/schema_test.go
team := factory.Team(func(team *v1alpha1.Team) { team.Spec.Members = nil })
cluster.AssertCreateRejected(team, "members")

cluster.AssertUpdateRejected[v1alpha1.Team]("alpha", "cannot go down", func(team *v1alpha1.Team) {
	team.Spec.Quota.CPU = resource.MustParse("1")
})
```

`AssertDeleteRejected` does the same for a delete that a `Validate` handler refuses with `OnDelete`. The same assertions work for a rule and for a webhook, because both run in the API server. See [testing rules](rules.md#testing-rules) and [testing webhooks](webhooks.md#testing-webhooks).

`operatortest.New` compiles every `schema.CEL` rule with the API server compiler during `go test`. It adds nothing to the operator binary. An invalid rule fails `go test` before the server starts. The error names the kind, path, rule and column.

<a name="testing-commands"></a>
### Testing commands

`cluster.Operator().Command` runs a console command in the test application. `AssertSuccess` checks the status, and `AssertRow` checks a row of a table that the command printed:

```go
// tests/feature/about_test.go
tests.New(t).Operator().Command("about").AssertSuccess().AssertRow("Name", "team-operator")
```

See [testing commands](console.md#testing-commands).

<a name="testing-member-clusters"></a>
### Testing member clusters

`operatortest.WithMember(name)` starts an API server for a member cluster and registers it with the operator. `cluster.Member(name)` returns a handle for that member with the same assertions as `cluster`. See [testing members](multicluster.md#testing-members).

<a name="faking-outside-systems"></a>
## Faking outside systems

<a name="faking-http-calls"></a>
### Faking HTTP calls

A reconcile that calls an outside system uses the HTTP client of the application. Take a Team that is removed from the company directory when it is deleted. `operatortest.HTTP` returns a client whose requests a fake answers, and the fake. Give the client to the cluster with `WithHTTP`:

```go
// tests/feature/directory_test.go
client, fake := operatortest.HTTP(t)
fake.Respond("directory.acme.io/v1/*", httpclienttest.Status(204))
cluster := tests.New(t, operatortest.Env(map[string]string{"DIRECTORY_URL": "https://directory.acme.io/v1"}), operatortest.WithHTTP(client))

cluster.Create(factory.Team())
cluster.Delete[v1alpha1.Team]("alpha")

cluster.AssertMissing[v1alpha1.Team]("alpha")
fake.AssertSentCount(1)
```

A request that no pattern matches fails with `httpclient.ErrNotFaked`, so a test never reaches the real network by accident. The fake also has `AssertSent`, `AssertNotSent` and `AssertNothingSent`. See [services](services.md#testing-with-services) for faking a service.

<a name="faking-commands-in-pods"></a>
### Faking commands in pods

`cluster.Pod(name).Answers(command, output)` answers `r.Exec` for that pod in a cluster test. `operatortest.WithExec` does the same for `operatortest.Reconcile`. See [testing commands in pods](exec.md#testing-commands-in-pods).

<a name="faking-pod-logs"></a>
### Faking pod logs

`cluster.Pod(name).Logs(output)` answers `r.Logs` in a cluster test, because the test API server has no kubelet. `operatortest.WithLogs(pod, output)` does the same for `operatortest.Reconcile`. See [testing reads](reading.md#testing-reads).

<a name="moving-the-clock"></a>
### Moving the clock

`cluster.FreezeTime()` stops the clock of the operator, `cluster.Travel(d)` moves it forward and `cluster.TravelTo(t)` stops it at a time. Each move queues a reconcile of every subject. `operatortest.WithNow(t)` does it for `operatortest.Reconcile`. See [testing with time](time.md#testing-with-time).

<a name="asserting-metrics"></a>
### Asserting metrics

`cluster.Operator().AssertMetric(name, value)` waits until a metric that you registered reaches a value. See [testing metrics](metrics.md#testing-metrics).

<a name="snapshot-testing"></a>
## Snapshot testing

Snapshot assertions check rendered Kubernetes manifests and terminal output against saved `.snap` files under `__snapshots__`, powered by `go-snaps`.

Use `operatortest.AssertYAML` to snapshot one or more Kubernetes objects from a reconcile test. It fills `apiVersion` and `kind` from the scheme and strips empty `creationTimestamp` and `status` fields:

```go
// controllers/team/reconcile_test.go
func TestItRendersTheQuota(t *testing.T) {
	_, outcome := reconcile(t)

	quota := outcome.Applied[corev1.ResourceQuota]("limits")
	operatortest.AssertYAML(t, quota)
}
```

Use `outcome.AssertSnapshot()` to snapshot every object that `operator.Apply` produced in one call:

```go
func TestItAppliesAllObjects(t *testing.T) {
	_, outcome := reconcile(t)

	outcome.AssertSnapshot()
}
```

Use `output.AssertSnapshot()` or `operatortest.AssertSnapshot` for multi-line command output and text:

```go
tests.New(t).Operator().Command("about").AssertSuccess().AssertSnapshot()
```

Run `go test` with `UPDATE_SNAPS=true` after an intentional change, then review the diff in `__snapshots__`:

```shell
UPDATE_SNAPS=true go test ./...
git diff __snapshots__
```

Keep snapshots for deterministic outputs such as rendered manifests and console tables. Avoid snapshotting live objects read back from the API server, because fields like `uid`, `resourceVersion` and timestamps change on every run.

<a name="available-assertions"></a>
## Available assertions

| Call | Passes when |
|---|---|
| `cluster.AssertExists[T](name)` | The object exists |
| `cluster.AssertMissing[T](name)` | The object is gone |
| `cluster.AssertMissingIn[T](namespace, name)` | The object is gone from that namespace |
| `cluster.AssertThat[T](name, what, check)` | `check` holds for the object |
| `cluster.AssertReady[T](name, reason)` | The `Ready` condition is True with that reason |
| `cluster.AssertNotReady[T](name, reason)` | The `Ready` condition is False with that reason |
| `cluster.AssertReconciled[T](name)` | `status.observedGeneration` equals `metadata.generation` |
| `cluster.AssertCondition[T](name, type, status, reasons...)` | The condition has that status, and one of the reasons if you name any |
| `cluster.AssertEvent(name, type, reason)` | An event of that type and reason exists for the object |
| `cluster.Operator().AssertMetric(name, value)` | The metric reaches the value |
| `cluster.Operator().AssertNoMetric(name)` | The metric has no series |
| `cluster.AssertCreateRejected(obj, text)` | The API server refuses to create the object with a message that contains the text |
| `cluster.AssertUpdateRejected[T](name, text, change)` | The API server refuses the change |
| `cluster.AssertDeleteRejected[T](name, text, opts...)` | The API server refuses the delete, as the user of `operatortest.By` if you pass it |
| `cluster.AssertEventMessage(name, type, reason, text)` | An event of that type and reason with a message that contains the text exists for the object |
| `output.AssertSuccess()` | The command exited with status 0 |
| `output.AssertRow(key, value)` | A table row holds the key and the value |
| `output.AssertSnapshot()` | The command stdout matches the saved snapshot |
| `operatortest.AssertSnapshot(t, values...)` | The values match the saved snapshot |
| `operatortest.AssertYAML(t, objs...)` | The rendered Kubernetes YAML matches the saved snapshot |
| `operatortest.AssertRoundTrip[Hub](t, opts, obj)` | The object survives a [conversion](versions.md#testing-versions) to the hub version and back |
| `cluster.Member(name)` | Returns a handle for a registered member cluster with the same assertions, `Create`, `Update`, `UpdateStatus` and `Delete` |

<a name="available-options"></a>
## Available options

| Option | Effect |
|---|---|
| `operatortest.Env(vars)` | Sets environment variables for the test |
| `operatortest.Timeout(d)` | Sets how long an assertion waits, for `operatortest.New` |
| `operatortest.WithHTTP(client)` | Gives the application the HTTP client of a fake |
| `operatortest.WithNow(t)` | Stops the clock at a time |
| `operatortest.WithExec(command, output)` | Answers `r.Exec` for a command |
| `operatortest.WithLogs(pod, output)` | Answers `r.Logs` for a pod, for `operatortest.Reconcile` |
| `operatortest.WithMember(name)` | Starts and registers a member cluster API server, for `operatortest.New` |
| `operatortest.WithServices(services...)` | Sets the services that `services.From` returns |
| `operatortest.WithContext(ctx)` | Sets the base context |
| `operatortest.WithOwned(objs...)` | Sets the objects the subject owns, for `operatortest.Reconcile` |
| `operatortest.WithObjects(objs...)` | Sets the objects the reconcile reads, for `operatortest.Reconcile` |

`operatortest.New` takes an `operatortest.Option` and `operatortest.Reconcile` takes an `operatortest.ReconcileOption`, so the compiler refuses an option that the function would ignore. `Env`, `WithServices`, `WithContext`, `WithHTTP`, `WithNow`, `WithExec`, `WithLogs` and `WithMemberLogs` fit both. A helper that forwards options to `operatortest.Reconcile` takes `...operatortest.ReconcileOption`.

To learn more, check out the services guide's section on [testing with services](services.md#testing-with-services).
