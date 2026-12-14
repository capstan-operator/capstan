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

An operator needs values that change from one install to the next. The address of a backup repository is one. The retention that a new backup gets is another. Some change with a deploy, and some an admin must change while the operator runs.

The framework gives each kind its own place. Environment variables hold endpoints and credentials, and the operator reads them once, at start. A settings kind holds values that an admin changes live, with `kubectl edit`.

```go
// services/services.go
package services

import (
	"context"

	"github.com/capstan-operator/capstan"
)

type Services struct {
	Repository string
}

func New(env *operator.Env, app *operator.App) Services {
	return Services{Repository: env.String("BACKUP_REPOSITORY", "")}
}

func From(ctx context.Context) *Services {
	return operator.ServicesOf[*Services](ctx)
}
```

This file is the Backup example. `New` reads the environment, and `From` gives the result to the reconcile. [Services](services.md) explains how it works.

<a name="reading-the-environment"></a>
## Reading the environment

`operator.Env` reads typed values. Each call takes the name of a variable and a fallback. The fallback is the value when the variable is unset or empty.

```go
// services/services.go
func New(env *operator.Env, app *operator.App) Services {
	return Services{
		Repository: env.String("BACKUP_REPOSITORY", ""),
		Timeout:    env.Duration("BACKUP_TIMEOUT", 10*time.Second),
		Retries:    env.Int("BACKUP_RETRIES", 3),
		Insecure:   env.Bool("BACKUP_INSECURE", false),
	}
}
```

A duration is written as `30s` or `5m`. A boolean is `true` or `false`. Use `env.Lookup` when you need to know whether a variable is set.

<a name="reading-a-value-from-a-file"></a>
### Reading a value from a file

A token often comes from a file that Kubernetes mounts from a Secret. The variable then holds the path. `env.File` reads the file and trims it.

```go
// services/services.go
token := env.File("BACKUP_TOKEN_FILE")
```

An unset variable, a missing file and an empty file are all mistakes. Use `env.Lookup` first when the file is optional.

<a name="bad-values"></a>
### Bad values

A value that does not parse, such as `BACKUP_RETRIES=many`, gives the fallback. The framework also records it. When the operator starts, it stops with every mistake it found, not only the first.

```text
cannot start: bad environment: BACKUP_RETRIES is "many", want an integer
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
		Name:  "backup-operator",
		Group: "backup.acme.io",

		Services: operator.BuildServices(services.New),
		Configure: func(cfg *operator.Config) {
			cfg.Controllers.Concurrency = 4
		},

		Controllers: controllers.Controllers,
	}
}
```

The `Config` that the controllers receive in `Controllers(c, cfg)` is the same value, after `Configure` ran. To learn about concurrency, read [Controllers](controllers.md#setting-concurrency).

<a name="your-own-settings"></a>
## Your own settings

Add a field to `Services` for each setting that your reconcile needs. Read the variable in `New`, and read the field in the reconcile.

```go
// controllers/backup/repository.go
func repositoryURL(r *operator.Request, b *v1.Backup) string {
	repository := strings.TrimRight(services.From(r).Repository, "/")

	return fmt.Sprintf("%s/%s", repository, b.Name)
}
```

`services.From(r)` works with a request, a command context and a test context.

<a name="settings-you-change-live"></a>
## Settings you change live

A redeploy is slow for some values. An admin wants to change the retention of new backups while the operator runs. For these, use a settings kind: a resource with one object that holds the values.

<a name="creating-a-settings-kind"></a>
### Creating a settings kind

Run `make:settings`. The name of the kind must end in `Settings`.

```shell
capstan make:settings BackupSettings
```

The command writes `api/<version>/backupsettings.go`, in the only API version of the project, or `api/v1` when there is none. With several versions, pass `--version=v1`. The kind is cluster-scoped and allows one object only, named `cluster`. Add your fields to its spec, with rules as for any other resource.

```go
// api/v1/backupsettings.go
// BackupSettingsSpec is the desired state of a BackupSettings.
type BackupSettingsSpec struct {
	// RetentionDays is how long a new Backup keeps its archives when it names no retention.
	RetentionDays int32 `json:"retentionDays,omitempty"`
}

func (s *BackupSettingsSpec) Rules() schema.Rules {
	return schema.For(s, schema.Field(&s.RetentionDays, schema.Min(1), schema.Default(30)))
}
```

`capstan build` writes `deploy/settings/cluster.yaml`. The object exists from the start, and the schema defaults fill its fields. An admin then runs `kubectl edit backupsettings cluster`. The rules check the edit.

<a name="reading-a-settings-kind"></a>
### Reading a settings kind

Read the object with `r.Require`, as for any object. Declare the kind with `Watches`, so a change runs again every object that read it.

```go
// controllers/backup/reconcile.go
settings, err := r.Require[v1.BackupSettings]("cluster")
if err != nil {
	return operator.Fail(err)
}
```

```go
// controllers/controllers.go
c.Reconcile(backup.Reconcile).
	Owns[batchv1.CronJob]().
	Watches[v1.BackupSettings]()
```

[Reading Objects](reading.md#requiring-an-object) explains `r.Require`. Your reconcile decides when a value counts. Read it only for a new object, or read it on every run.

<a name="choosing-where-a-setting-lives"></a>
## Choosing where a setting lives

| Put a setting in | When | How it changes |
|---|---|---|
| The environment, read in `services.New` | Endpoints and credentials | A redeploy |
| The settings kind | Retention for new objects, intervals, feature flags | `kubectl edit`, at once |
| `Options.Configure` | A framework setting that no variable covers | A new build |

<a name="testing-settings"></a>
## Testing settings

Give a test its own variables with `operatortest.Env`. Each test builds its own `Services`, so nothing needs to be put back.

```go
// tests/feature/backup_test.go
func TestARepositoryPrefixesTheArchivePath(t *testing.T) {
	cluster := tests.New(t, operatortest.Env(map[string]string{"BACKUP_REPOSITORY": "s3://acme-backups"}))

	cluster.Create(factory.Backup())

	cluster.AssertThat[corev1.ConfigMap]("nightly", "the repository path", func(c *corev1.ConfigMap) bool {
		return c.Data["repository"] == "s3://acme-backups/nightly"
	})
}
```

A unit test gives the services itself, with `operatortest.WithServices(&services.Services{Repository: "s3://acme-backups"})`. A bad variable fails `tests.New` with the same message as the operator.

The settings object is not created in a test cluster. Create it with `cluster.Create(&v1.BackupSettings{Name: "cluster"})`, and the schema fills the defaults.

To learn more, check out the guide's section on [Using services](services.md#using-services).
