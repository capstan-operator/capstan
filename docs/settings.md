# Settings

- [Introduction](#introduction)
- [Reading the environment](#reading-the-environment)
    - [Reading a value from a file](#reading-a-value-from-a-file)
    - [Bad values](#bad-values)
- [Framework settings](#framework-settings)
- [Your own settings](#your-own-settings)
- [Settings you change live](#settings-you-change-live)
    - [Creating a settings kind](#creating-a-settings-kind)
    - [Reading a settings kind](#reading-a-settings-kind)
- [Choosing where a setting lives](#choosing-where-a-setting-lives)
- [Testing settings](#testing-settings)

<a name="introduction"></a>
## Introduction

An operator needs values that change from one install to the next. The address of the company directory is one. The most CPU that a new team may ask for is another. Some change with a deploy, and some an admin must change while the operator runs.

The framework gives each kind its own place. Environment variables hold endpoints and credentials, and the operator reads them once, at start. A settings kind holds values that an admin changes live, with `kubectl edit`.

```go
// services/services.go
package services

import (
	"context"

	"github.com/capstan-operator/capstan"
)

type Services struct {
	DirectoryURL string
}

func New(env *operator.Env, app *operator.App) Services {
	return Services{DirectoryURL: env.String("DIRECTORY_URL", "")}
}

func From(ctx context.Context) *Services {
	return operator.ServicesOf[*Services](ctx)
}
```

This file extends the [`services/services.go`](https://github.com/capstan-operator/examples/blob/0.x/team-operator/services/services.go) of the team-operator example, which has an empty `Services`. `New` reads the environment, and `From` gives the result to the reconcile. [Services](services.md) explains how it works.

<a name="reading-the-environment"></a>
## Reading the environment

`operator.Env` reads typed values. Each call takes the name of a variable and a fallback. The fallback is the value when the variable is unset or empty.

```go
// services/services.go
func New(env *operator.Env, app *operator.App) Services {
	return Services{
		DirectoryURL: env.String("DIRECTORY_URL", ""),
		Timeout:      env.Duration("DIRECTORY_TIMEOUT", 10*time.Second),
		Retries:      env.Int("DIRECTORY_RETRIES", 3),
		Insecure:     env.Bool("DIRECTORY_INSECURE", false),
	}
}
```

A duration is written as `30s` or `5m`. A boolean is `true` or `false`. Use `env.Lookup` when you need to know whether a variable is set.

<a name="reading-a-value-from-a-file"></a>
### Reading a value from a file

A token often comes from a file that Kubernetes mounts from a Secret. The variable then holds the path. `env.File` reads the file and trims it.

```go
// services/services.go
token := env.File("DIRECTORY_TOKEN_FILE")
```

An unset variable, a missing file and an empty file are all mistakes. Use `env.Lookup` first when the file is optional.

<a name="bad-values"></a>
### Bad values

A value that does not parse, such as `DIRECTORY_RETRIES=many`, gives the fallback. The framework also records it. When the operator starts, it stops with every mistake it found, not only the first.

```text
error: cannot start: bad environment: DIRECTORY_RETRIES is "many", want an integer
```

You never check a value for a parse error yourself. Check only the rules of your own, such as a range, in the reconcile.

<a name="framework-settings"></a>
## Framework settings

The framework reads one variable, `LOG_LEVEL`. It takes `debug`, `info`, `warn` or `error`. Without it, the level is `info`.

```shell
LOG_LEVEL=debug
```

The framework decides the rest. Leader election is on in a cluster and off in a test. The metrics and health ports are fixed.

Change a setting in code only when a variable is not enough. `Options.Configure` receives the settings before the operator starts.

```go
// bootstrap/app.go
func Options() operator.Options {
	return operator.Options{
		Name:  "team-operator",
		Group: "platform.acme.io",

		Services: operator.BuildServices(services.New),
		Configure: func(cfg *operator.Config) {
			cfg.Controllers.Concurrency = 4
		},

		Controllers: controllers.All,
	}
}
```

The `Config` that the controllers receive in `All(c, cfg)` is the same value, after `Configure` ran. To learn about concurrency, read [Controllers](controllers.md#setting-concurrency).

<a name="your-own-settings"></a>
## Your own settings

Add a field to `Services` for each setting that your reconcile needs. Read the variable in `New`, and read the field in the reconcile.

```go
// controllers/team/directory.go
func directoryURL(r *operator.Request, team *v1alpha1.Team) string {
	directory := strings.TrimRight(services.From(r).DirectoryURL, "/")

	return fmt.Sprintf("%s/teams/%s", directory, team.Name)
}
```

`services.From(r)` works with a request, a command context and a test context.

<a name="settings-you-change-live"></a>
## Settings you change live

A redeploy is slow for some values. An admin wants to change the most CPU that a team may ask for while the operator runs. For these, use a settings kind: a resource with one object that holds the values.

<a name="creating-a-settings-kind"></a>
### Creating a settings kind

Run `make:settings`. The name of the kind must end in `Settings`.

```shell
capstan make:settings TeamSettings
```

The command writes `api/<version>/teamsettings.go`, in the only API version of the project, or `api/v1` when there is none. With several versions, pass `--version=v1alpha1`. The kind is cluster-scoped and allows one object only, named `cluster`. Add your fields to its spec, with rules as for any other resource.

```go
// api/v1alpha1/teamsettings.go
// TeamSettingsSpec is the desired state of a TeamSettings.
type TeamSettingsSpec struct {
	// MaxCPU is the most CPU that a Team may ask for in its quota.
	MaxCPU resource.Quantity `json:"maxCPU,omitzero"`
}

func (s *TeamSettingsSpec) Rules() schema.Rules {
	return schema.For(s, schema.Field(&s.MaxCPU, schema.Default("16")))
}
```

`capstan build` writes `deploy/settings/cluster.yaml`. The object exists from the start, and the schema defaults fill its fields, a map field too. An admin then runs `kubectl edit teamsettings cluster`. The rules check the edit.

<a name="reading-a-settings-kind"></a>
### Reading a settings kind

Read the object with `r.Require`, as for any object. Declare the kind with `Watches`, so a change runs again every object that read it.

```go
// controllers/team/reconcile.go
settings, err := r.Require[v1alpha1.TeamSettings]("cluster")
if err != nil {
	return operator.Fail(err)
}
if team.Spec.Quota.CPU.Cmp(settings.Spec.MaxCPU) > 0 {
	return operator.NotReadyf("QuotaTooLarge", "quota.cpu %s is above the limit of %s", team.Spec.Quota.CPU.String(), settings.Spec.MaxCPU.String())
}
```

```go
// controllers/controllers.go
c.Reconcile(team.Reconcile).
	Owns[corev1.Namespace]().
	Watches[v1alpha1.TeamSettings]()
```

[Reading Objects](reading.md#requiring-an-object) explains `r.Require`. Your reconcile decides when a value counts. Read it only for a new object, or read it on every run. The reconcile above reads it on every run, so a lower limit reaches the teams that exist.

<a name="choosing-where-a-setting-lives"></a>
## Choosing where a setting lives

| Put a setting in | When | How it changes |
|---|---|---|
| The environment, read in `services.New` | Endpoints and credentials | A redeploy |
| The settings kind | Limits for new objects, intervals, feature flags | `kubectl edit`, at once |
| `Options.Configure` | A framework setting that no variable covers | A new build |

<a name="testing-settings"></a>
## Testing settings

Give a test its own variables with `operatortest.Env`. Each test builds its own `Services`, so nothing needs to be put back.

```go
// tests/feature/team_test.go
func TestTheDirectoryAddressIsWrittenInTheNamespaceAnnotation(t *testing.T) {
	cluster := tests.New(t, operatortest.Env(map[string]string{"DIRECTORY_URL": "https://directory.acme.io"}))

	cluster.Create(factory.Team())

	cluster.AssertThat[corev1.Namespace]("team-alpha", "the directory address", func(ns *corev1.Namespace) bool {
		return ns.Annotations["platform.acme.io/directory"] == "https://directory.acme.io/teams/alpha"
	})
}
```

A unit test gives the services itself, with `operatortest.WithServices(&services.Services{DirectoryURL: "https://directory.acme.io"})`. A bad variable fails `tests.New` with the same message as the operator.

The settings object is not created in a test cluster. Create it with `cluster.Create(&v1alpha1.TeamSettings{Name: "cluster"})`, and the schema fills the defaults.

To learn more, check out the guide's section on [Using services](services.md#using-services).
