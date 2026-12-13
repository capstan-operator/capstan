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

`operator new website-operator` creates this tree:

```text
website-operator/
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
├── Dockerfile
├── .gitignore
├── .env.example
└── go.mod
```

The starter has no resource. Run `operator make:resource Website --group=web.acme.io --short=site` to add one. It writes the files below, and adds one line to `controllers/controllers.go`:

```text
website-operator/
├── api/
│   └── v1/
│       ├── groupversion.go
│       └── website.go
├── controllers/
│   └── website/
│       ├── reconcile.go
│       └── reconcile_test.go
└── tests/
    ├── factory/
    │   └── website.go
    └── feature/
        └── website_test.go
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

	"website-operator/bootstrap"
)

func main() {
	operator.Run(bootstrap.Options())
}
```

The `Dockerfile` builds the binary and runs `/operator run`. `.gitignore` lists `deploy/`, `.env` and `/bin/`, so the generated manifests stay out of the repository. `.env.example` lists the variables that `services.New` reads.

The starter also holds `AGENTS.md` and a `.agents/skills` directory. They teach an AI coding agent how this operator works. See [Development](development.md).

<a name="bootstrap-and-services"></a>
## Bootstrap and services

`bootstrap/app.go` holds `Options()`, the whole operator as data: its name, its API group, and the lists of controllers, commands and tasks. Tests call the same function. See [Configuration](configuration.md#describing-the-operator).

`services/services.go` holds `Services`, `New` and `From`. It is where your operator builds the clients and the settings that every reconcile shares. See [Services](services.md).

You rarely edit `bootstrap/app.go`. A new controller goes into `controllers/controllers.go`, and a new command goes into `commands/commands.go`.

<a name="the-api-directory"></a>
## The api directory

`api/<version>/` holds the Go types of your kinds. Each version has a `groupversion.go` with the group and the version, and one file per kind:

```text
website-operator/
└── api/
    └── v1/
        ├── groupversion.go
        ├── website.go
        └── websitesettings.go
```

A kind file holds the resource, its spec and status types, and its `Rules()`. See [Resources](resources.md) and [Schema Rules](rules.md).

A second version lives in `api/v2/`, next to a `conversion.go` in `api/v1/`. See [API Versions](versions.md).

<a name="the-controllers-directory"></a>
## The controllers directory

`controllers/controllers.go` lists everything the operator does. Read it first when you meet an operator for the first time:

```go
// controllers/controllers.go
package controllers

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"

	"website-operator/controllers/website"
)

func Controllers(c *operator.Router, cfg *operator.Config) {
	c.Reconcile(website.Reconcile).
		Owns[appsv1.Deployment]().
		Owns[corev1.Service]().
		Owns[corev1.ConfigMap]()
	c.Mutate(website.PinImage)
	c.Validate(website.RequireHost)
}
```

The list is explicit. The framework discovers nothing by scanning your code.

`controllers/<kind>/` holds the code for one kind. The reconcile, its webhooks and the functions that build its objects each get a file:

```text
controllers/website/reconcile.go
controllers/website/deployment.go
controllers/website/service.go
controllers/website/mutate.go
controllers/website/validate.go
```

A webhook on a built-in kind gets a directory of its own, such as `controllers/sidecar/inject.go`, and one line in `controllers.go`. See [Controllers](controllers.md) and [Webhooks](webhooks.md).

<a name="the-commands-directory"></a>
## The commands directory

`commands/commands.go` holds `All`, the list of your own console commands. The built-in commands, such as `run` and `build`, need no entry. `commands/schedule.go` holds `Schedule`, the tasks that run on a timer. See [Console](console.md).

<a name="the-tests-directory"></a>
## The tests directory

`tests/tests.go` holds `tests.New(t)`, which boots the operator from `bootstrap.Options()` against a test cluster. `tests/feature/` holds the tests that use it. `tests/factory/` holds one function for each kind, such as `factory.Website()`, that returns a valid object:

```go
// tests/feature/about_test.go
func TestAboutPrintsTheNameAndTheGroup(t *testing.T) {
	cluster := tests.New(t)

	cluster.Operator().Command("about").
		AssertSuccess().
		AssertRow("Name", "website-operator")
}
```

A test of one reconcile lives next to the code it tests, in `controllers/website/reconcile_test.go`. See [Testing](testing.md).

<a name="the-deploy-directory"></a>
## The deploy directory

`operator build` writes `deploy/`. It holds the CRDs, the RBAC rules and the webhook configurations. The directory is not in the starter, and Git ignores it.

> [!WARNING]
> Never edit a file in `deploy/` by hand. The next `operator build` overwrites it. Change the Go code, then run `operator build` again.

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
| Where do I add a second API version? | `api/v2/`, and `api/v1/conversion.go` |
| Where do I write a test of one reconcile? | Next to the reconcile, in `controllers/<kind>/` |
| Where do I write a test of the whole operator? | `tests/feature/` |

To learn more, check out the [Resources](resources.md) guide.
