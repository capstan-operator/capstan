# Directory Structure

- [Introduction](#introduction)
- [The root directory](#the-root-directory)
- [Bootstrap and services](#bootstrap-and-services)
- [The api directory](#the-api-directory)
- [The controllers directory](#the-controllers-directory)
- [The commands directory](#the-commands-directory)
- [The tests directory](#the-tests-directory)
- [The deploy directory](#the-deploy-directory)
- [Where each thing goes](#where-each-thing-goes)

<a name="introduction"></a>
## Introduction

A new operator has a handful of files. The structure is meant to stay the same as the operator grows, so you always know where a thing lives.

`capstan new team-operator` creates this tree:

```text
team-operator/
├── main.go
├── bootstrap/
│   └── app.go
├── controllers/
│   └── controllers.go
├── services/
│   └── services.go
├── commands/
│   ├── commands.go
│   └── schedule.go
├── tests/
│   ├── tests.go
│   └── feature/
│       └── about_test.go
├── .agents/
│   └── skills/
├── .github/
│   └── workflows/
│       └── ci.yml
├── AGENTS.md
├── CLAUDE.md
├── Dockerfile
├── kind.yaml
├── .air.toml
├── .golangci.yml
├── .gitignore
├── .env.example
├── LICENSE.md
├── README.md
└── go.mod
```

The starter has no resource. Run `capstan make:resource Team --group=platform.acme.io --version=v1alpha1 --short=tm` to add one. It writes the files below, and adds one line to `controllers/controllers.go` and one to `Resources` in `bootstrap/app.go`:

```text
team-operator/
├── api/
│   └── v1alpha1/
│       ├── groupversion.go
│       └── team.go
├── controllers/
│   └── team/
│       ├── reconcile.go
│       └── reconcile_test.go
└── tests/
    ├── factory/
    │   └── team.go
    └── feature/
        └── team_test.go
```

You edit the spec and the reconcile. You never run the command again for that kind.

<a name="the-root-directory"></a>
## The root directory

`main.go` is one line of logic. It hands `bootstrap.Options()` to `operator.Run`:

```go
// main.go
package main

import (
	"github.com/capstan-operator/capstan"

	"team-operator/bootstrap"
)

func main() {
	operator.Run(bootstrap.Options())
}
```

The `Dockerfile` builds the binary and runs `/operator run`. `.gitignore` lists `deploy/`, `.env`, `/bin/`, `go.work` and `go.work.sum`, so the generated manifests stay out of the repository. `.env.example` lists the variables that `services.New` reads.

`kind.yaml` describes a local [kind](https://kind.sigs.k8s.io) cluster. `.air.toml` tells `capstan dev` which files to watch. `.golangci.yml` is the config of `capstan fmt`, and `.github/workflows/ci.yml` runs the tests and the lint.

`AGENTS.md`, `CLAUDE.md` and the `.agents/skills` directory teach an AI coding agent how this operator works. See [Development](development.md).

<a name="bootstrap-and-services"></a>
## Bootstrap and services

`bootstrap/app.go` holds `Options()`, the whole operator as data: its name, its API group, and the lists of resources, controllers, commands and tasks. Tests call the same function. See [Configuration](configuration.md#describing-the-operator).

`services/services.go` holds `Services`, `New` and `From`. It is where your operator builds the clients and the settings that every reconcile shares. See [Services](services.md).

You rarely edit `bootstrap/app.go`. `make:resource` adds each new kind to `Resources`. A new controller goes into `controllers/controllers.go`, and a new command goes into `commands/commands.go`.

<a name="the-api-directory"></a>
## The api directory

`api/<version>/` holds the Go types of your kinds. Each version has a `groupversion.go` with the group and the version, and one file per kind:

```text
team-operator/
└── api/
    └── v1alpha1/
        ├── groupversion.go
        ├── team.go
        └── teamsettings.go
```

A kind file holds the resource, its spec and status types, and its `Rules()`. See [Resources](resources.md) and [Schema Rules](rules.md).

A second version lives in `api/v1/`, next to a `<kind>_conversion.go` in `api/v1alpha1/`. See [API Versions](versions.md).

<a name="the-controllers-directory"></a>
## The controllers directory

`controllers/controllers.go` lists everything the operator does. Read it first when you meet an operator for the first time:

```go
// controllers/controllers.go
package controllers

import (
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"

	"github.com/capstan-operator/capstan"

	"team-operator/controllers/team"
)

func All(c *operator.Router, cfg *operator.Config) {
	c.Reconcile(team.Reconcile).
		Owns[corev1.Namespace]().
		Owns[rbacv1.RoleBinding]().
		Owns[corev1.ResourceQuota]().
		Owns[networkingv1.NetworkPolicy]()
	c.Mutate(team.LowercaseMembers)
	c.Validate(team.RejectDuplicateMembers)
}
```

The list is explicit. The framework discovers nothing by scanning your code.

`controllers/<kind>/` holds the code for one kind. The reconcile, its webhooks and the functions that build its objects each get a file:

```text
controllers/team/reconcile.go
controllers/team/namespace.go
controllers/team/rolebinding.go
controllers/team/quota.go
controllers/team/policy.go
controllers/team/mutate.go
controllers/team/validate.go
```

A webhook on a built-in kind gets a directory of its own, such as `controllers/sidecar/inject.go`, and one line in `controllers.go`. See [Controllers](controllers.md) and [Webhooks](webhooks.md).

The [team-operator example](https://github.com/capstan-operator/examples/tree/0.x/team-operator) has this layout. Its `controllers/team/` holds the files that build the four objects of a team.

<a name="the-commands-directory"></a>
## The commands directory

`commands/commands.go` holds `All`, the list of your own console commands. The built-in commands, such as `run` and `build`, need no entry. `commands/schedule.go` holds `Schedule`, the tasks that run on a timer. See [Console](console.md).

<a name="the-tests-directory"></a>
## The tests directory

`tests/tests.go` holds `tests.New(t)`, which boots the operator from `bootstrap.Options()` against a test cluster. `tests/feature/` holds the tests that use it. `tests/factory/` holds one function for each kind, such as `factory.Team()`, that returns a valid object:

```go
// tests/feature/about_test.go
func TestAboutPrintsTheNameAndTheGroup(t *testing.T) {
	cluster := tests.New(t)

	cluster.Operator().Command("about").
		AssertSuccess().
		AssertRow("Name", "team-operator")
}
```

A test of one reconcile lives next to the code it tests, in `controllers/team/reconcile_test.go`. See [Testing](testing.md).

<a name="the-deploy-directory"></a>
## The deploy directory

`capstan build` writes `deploy/`. It holds the CRDs, the RBAC rules and the webhook configurations. The directory is not in the starter, and Git ignores it.

> [!WARNING]
> Never edit a file in `deploy/` by hand. The next `capstan build` overwrites it. Change the Go code, then run `capstan build` again.

See [Deployment](deployment.md).

<a name="where-each-thing-goes"></a>
## Where each thing goes

| Question | Answer |
|---|---|
| Where do I see everything the operator does? | `controllers/controllers.go` |
| Where is the code for one kind? | `controllers/<kind>/` |
| Where do I add a webhook on a built-in kind? | Its own directory under `controllers/`, and one line in `controllers.go` |
| Where do I build an outside client? | `services/services.go` |
| Where do I add a console command? | `commands/commands.go` |
| Where do I add a second API version? | `api/v1/`, and `api/v1alpha1/<kind>_conversion.go` |
| Where do I write a test of one reconcile? | Next to the reconcile, in `controllers/<kind>/` |
| Where do I write a test of the whole operator? | `tests/feature/` |

To learn more, check out the [Resources](resources.md) guide.
