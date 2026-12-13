# Running Commands in Pods

- [Introduction](#introduction)
- [Declaring the permission](#declaring-the-permission)
- [Running a command](#running-a-command)
    - [Choosing the pod and the container](#choosing-the-pod-and-the-container)
    - [Reading the result](#reading-the-result)
    - [Running a shell command](#running-a-shell-command)
- [What a command may not do](#what-a-command-may-not-do)
- [Testing commands in pods](#testing-commands-in-pods)
    - [Faking a command without a cluster](#faking-a-command-without-a-cluster)
    - [Faking a command in a cluster test](#faking-a-command-in-a-cluster-test)

<a name="introduction"></a>
## Introduction

Some facts live inside a container. A Database must apply its migrations before an application uses it, and only the `migrate` tool in the pod can run them. Objects in the cluster do not hold this fact, so no watch can tell the operator.

`r.Exec` runs a command in a container of a pod and returns what the command printed. The reconcile may use the answer in its result:

```go
// controllers/database/reconcile.go
package database

import (
	"strings"

	appsv1 "k8s.io/api/apps/v1"

	"github.com/capstan-operator/capstan"

	"database-operator/api/v1"
)

func Reconcile(r *operator.Request, db *v1.Database) *operator.Result {
	result := operator.Apply(service(db), statefulSet(db))

	sts := r.Owned[appsv1.StatefulSet]()
	if sts == nil {
		return result
	}
	pods, err := r.PodsOf(sts)
	if err != nil {
		return operator.Fail(err)
	}
	if len(pods) == 0 {
		return result
	}

	out, err := r.Exec(pods[0].Name, "database", "migrate", "up")
	if err != nil {
		return result.NotReady("Migrating", err)
	}
	db.Status.Migrations = strings.TrimSpace(out)

	return result
}
```

The reconcile applies the objects first. It runs the command once the StatefulSet and a pod exist. `r.PodsOf` finds the pods from the selector of the StatefulSet, so the code never rebuilds a pod name. If the command fails, it writes `Ready=False` with the reason `Migrating` and retries with a backoff. See [polling](polling.md#retrying-after-an-error) for the retry.

<a name="declaring-the-permission"></a>
## Declaring the permission

A command in a pod is a strong permission, so the controller must ask for it. Add `Execs` to the controller:

```go
// controllers/controllers.go
c.Reconcile(database.Reconcile).
	Owns[appsv1.StatefulSet]().
	Owns[corev1.Service]().
	Reads[corev1.Pod]().
	Execs()
```

`operator build` then adds `get` and `create` on `pods/exec` to the role of the operator. Without `Execs`, no role has the permission, and `r.Exec` returns an error that says so. See [declaring the kinds a controller uses](controllers.md#declaring-the-kinds-a-controller-uses).

<a name="running-a-command"></a>
## Running a command

`r.Exec` takes the name of a pod, the name of a container and the command with its arguments. It returns the standard output as a string and an error:

```go
// controllers/database/reconcile.go
out, err := r.Exec(pods[0].Name, "database", "migrate", "-path", "/migrations", "version")
```

The command is a list of arguments. The framework does not start a shell, so a quote or a space in an argument stays in the argument.

<a name="choosing-the-pod-and-the-container"></a>
### Choosing the pod and the container

The pod must be in the namespace of the subject. `r.Exec` has no way to name another namespace, so a subject without a namespace, such as a cluster-scoped kind, cannot use it.

Get the pods of a workload with `r.PodsOf` and pick one, for example by [`kube.PodReady`](helpers.md#checking-the-state-of-an-object). See [Reading the pods of a workload](reading.md#reading-the-pods-of-a-workload).

<a name="reading-the-result"></a>
### Reading the result

A command that exits with a status other than 0 returns an error. The error has the command, the pod, the cause and the standard error of the command. The standard output that the command wrote before it failed comes back too.

`r.Exec` does not return standard error when the command succeeds. If a tool writes its answer to standard error, redirect it in a [shell command](#running-a-shell-command).

<a name="running-a-shell-command"></a>
### Running a shell command

When you need a pipe or a redirect, start the shell yourself:

```go
// controllers/database/reconcile.go
out, err := r.Exec(pods[0].Name, "database", "sh", "-c", "migrate up 2>&1")
```

> [!WARNING]
> `r.Exec` runs code in a pod of your users. Keep the commands fixed in your code. Never build one from a field of the spec: a user could run any command the pod allows.

<a name="what-a-command-may-not-do"></a>
## What a command may not do

The framework refuses some calls before it contacts the cluster. Each returns an error:

| Call | Why it fails |
|---|---|
| `r.Exec` without `Execs` on the controller | The permission was not declared |
| `r.Exec` in a `Validate` or `Mutate` handler | A webhook never runs commands |
| `r.Exec` for a subject without a namespace | The pod must live in the namespace of the subject |
| `r.Exec` with no command | There is nothing to run |

The command has no terminal and no standard input. It runs until it ends or until the request ends. A reconcile that waits for a long command holds a worker, so keep commands short, and let [polling](polling.md) ask again.

<a name="testing-commands-in-pods"></a>
## Testing commands in pods

A test has no pod to run a command in, so it fakes the answer. A fake answers a command line that is, or starts with, the text you give. The line is the arguments joined with spaces. A command with no fake fails with an error that names the command, the pod and the container.

<a name="faking-a-command-without-a-cluster"></a>
### Faking a command without a cluster

Pass `operatortest.WithExec` to the `reconcile` helper of [your reconcile tests](testing.md#testing-a-reconcile-without-a-cluster):

```go
// controllers/database/reconcile_test.go
func inNamespace(db *v1.Database) { db.Namespace = "databases" }

func TestAMigrationThatCannotRunLeavesTheDatabaseNotReady(t *testing.T) {
	outcome := reconcile(t, factory.Database(inNamespace))

	if got := outcome.Result.Readiness().Reason; got != "Migrating" {
		t.Errorf("Readiness().Reason = %q, want %q", got, "Migrating")
	}
}

func TestADatabaseWhoseMigrationsRanIsRecorded(t *testing.T) {
	db := factory.Database(inNamespace)

	reconcile(t, db, operatortest.WithExec("migrate up", "applied 3 migrations"))

	if db.Status.Migrations != "applied 3 migrations" {
		t.Errorf("db.Status.Migrations = %q, want %q", db.Status.Migrations, "applied 3 migrations")
	}
}
```

The first test has no fake, so `r.Exec` fails and the reconcile is not ready. Both tests give the subject a namespace, because `r.Exec` needs one.

<a name="faking-a-command-in-a-cluster-test"></a>
### Faking a command in a cluster test

In a cluster test, call `Answers` on a pod of the cluster. The fake answers for that pod only, while the controller runs against the test API server:

```go
// tests/feature/database_test.go
func TestADatabaseRecordsTheMigrationsThatRan(t *testing.T) {
	cluster := tests.New(t)
	cluster.Pod("db-0").Answers("migrate up", "applied 3 migrations")

	cluster.Create(factory.Database())

	cluster.AssertThat[v1.Database]("db", "the migrations", func(db *v1.Database) bool {
		return db.Status.Migrations == "applied 3 migrations"
	})
}
```

To learn more, check out the request guide's section on [running commands in a pod](request.md#running-commands-in-a-pod).
