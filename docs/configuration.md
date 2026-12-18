# Configuration

- [Introduction](#introduction)
- [Environment configuration](#environment-configuration)
    - [Variables the framework reads](#variables-the-framework-reads)
    - [Your own settings](#your-own-settings)
- [Describing the operator](#describing-the-operator)
    - [Available options](#available-options)
    - [Changing a setting in code](#changing-a-setting-in-code)
- [Ports](#ports)
- [Running locally](#running-locally)
- [Choosing where a setting lives](#choosing-where-a-setting-lives)
- [Testing with configuration](#testing-with-configuration)

<a name="introduction"></a>
## Introduction

An operator runs in more than one place. It runs on your laptop, in the tests, and in a cluster. Each place needs different values, such as a log level, a registry or a token.

The framework keeps the operator the same and changes the environment around it. The shape of the operator is data in `bootstrap/app.go`. The values come from environment variables. The values that an admin changes while the operator runs live in a settings object.

```go
// bootstrap/app.go
package bootstrap

import (
	"github.com/capstan-operator/capstan"

	"cache-operator/api/v1alpha1"
	"cache-operator/commands"
	"cache-operator/controllers"
	"cache-operator/services"
)

func Options() operator.Options {
	return operator.Options{
		Name:  "cache-operator",
		Group: "cache.acme.io",

		Resources: []operator.Kind{
			operator.KindOf(v1alpha1.GroupVersion, &v1alpha1.Cache{}),
		},

		Services: operator.BuildServices(services.New),

		Controllers: controllers.All,
		Commands:    commands.All,
	}
}
```

`main.go` and the tests both build this same `Options`. The binary and the tests then run the same operator.

<a name="environment-configuration"></a>
## Environment configuration

The framework reads variables from the process environment. It does not read a `.env` file. Set a variable in your shell when you work locally, and in the `env` of the Deployment in a cluster.

```shell
LOG_LEVEL=debug CACHE_REGISTRY=registry.acme.io capstan dev
```

<a name="variables-the-framework-reads"></a>
### Variables the framework reads

| Variable | Default | What it does |
|---|---|---|
| `LOG_LEVEL` | `info` | The lowest level of log written: `debug`, `info`, `warn` or `error` |
| `WATCH_NAMESPACE` | all namespaces | A comma-separated list of the only namespaces the operator watches |
| `WEBHOOK_SERVICE` | `Options.Name` | The name of the Service in front of the webhooks. The certificate Secret is this name followed by `-certs` |
| `POD_NAMESPACE` | the namespace of the service account | The namespace of the webhook Service, the certificate Secret, and member Secrets when using `Members` |

The framework also reads the `OTEL_*` variables of OpenTelemetry. Tracing is off until `OTEL_EXPORTER_OTLP_ENDPOINT` is set. [OpenTelemetry](opentelemetry.md#turning-it-on) lists them.

`WATCH_NAMESPACE` has no effect when a controller reconciles a cluster-scoped kind, because that kind needs the whole cluster.

An unknown value of `LOG_LEVEL` stops the operator at start. The message names the variable and the values it accepts.

<a name="your-own-settings"></a>
### Your own settings

Read your own variables in `services.New`, with `*operator.Env`. Each method takes a name and a fallback:

```go
// services/services.go
func New(env *operator.Env, app *operator.App) Services {
	return Services{
		Registry: env.String("CACHE_REGISTRY", ""),
		Timeout:  env.Duration("CACHE_TIMEOUT", 10*time.Second),
		Replicas: env.Int("DEFAULT_REPLICAS", 1),
		Debug:    env.Bool("CACHE_DEBUG", false),
	}
}
```

The framework collects every bad value and stops the operator at start with all of them. See [Services](services.md#reading-settings).

<a name="describing-the-operator"></a>
## Describing the operator

`operator.Options` is the whole operator as one value. You edit it rarely. A new controller, command or task goes into the list it belongs to, not into `Options`.

<a name="available-options"></a>
### Available options

| Field | Type | What it holds |
|---|---|---|
| `Name` | `string` | The name of the operator. The leader lock, the field manager and the generated manifests use it |
| `Group` | `string` | The API group of your kinds. `about` prints it, and `app.Group()` returns it |
| `Resources` | `[]operator.Kind` | Your kinds, one `operator.KindOf(gv, &Kind{})` each. They build the scheme and the CRDs. |
| `Requires` | `[]operator.Kind` | Kinds that another project defines, one `operator.KindOf(gv, &Kind{})` each. They join the scheme and get no CRD. See [Resources](resources.md#resources-of-another-project) |
| `Conversions` | `[]operator.Conversion` | One `operator.Converts(up, down)` for each pair of versions of a kind. See [API Versions](versions.md) |
| `Services` | `func(*Env, *App) any` | The constructor of your services. Wire it with `operator.BuildServices` |
| `Configure` | `func(*Config)` | A hook that changes the framework settings |
| `Controllers` | `func(*Router, *Config)` | The list of controllers and webhooks |
| `Commands` | `[]operator.Command` | Your own console commands |
| `Schedule` | `func(context.Context, *schedule.Schedule)` | Your recurring tasks |

<a name="changing-a-setting-in-code"></a>
### Changing a setting in code

`operator.Config` holds the settings of the framework. Use `Configure` when an environment variable is not enough:

```go
// bootstrap/app.go
Services: operator.BuildServices(services.New),
Configure: func(cfg *operator.Config) {
	cfg.Controllers.Concurrency = 4
},
```

`Controllers.Concurrency` is the number of objects a controller reconciles at once. The default is one. A controller may override it. See [Controllers](controllers.md).

`Log.Level` starts as `LOG_LEVEL`. The hook runs after the environment is read, so a value you set here wins.

`All(c, cfg)` receives the same `*operator.Config`, so a controller list may read it.

<a name="ports"></a>
## Ports

The `run` command serves four ports. Each has a flag, and `0` turns it off:

| Port | Flag | Default | Serves |
|---|---|---|---|
| Metrics | `--metrics-port` | 8080 | Prometheus metrics |
| Health | `--health-port` | 8081 | `/healthz` and `/readyz` |
| Debug | `--debug-port` | 8082 | `/debug/explain` on `127.0.0.1` only |
| Webhook | `--webhook-port` | 9443 | The admission and conversion webhooks, when the operator has any |

```shell
capstan run --metrics-port=9090 --health-port=0
```

The command checks that each port is free before it starts. A port in use gives an error that names the flag to change.

`capstan about` prints the ports and the probe paths. Your Deployment must match them. See [Deployment](deployment.md).

<a name="running-locally"></a>
## Running locally

`capstan dev` uses the cluster of your kubeconfig, installs the CRDs and runs the operator against it. It never creates a cluster. It passes `--local` to `run`.

With `--local`, leader election is off. A local run serves no port until you pass one of the port flags. Then each port you leave out keeps the default of the table above. In a cluster, leader election is on, and the lock uses `Options.Name`.

See [Development](development.md) for the rest of `capstan dev`.

<a name="choosing-where-a-setting-lives"></a>
## Choosing where a setting lives

| Put a setting in | When |
|---|---|
| An environment variable, read in `services.New` | Endpoints and credentials. A redeploy changes it |
| `Options.Configure` | A framework setting that is the same in every environment |
| A settings object | Images for new objects, intervals and flags. An admin changes it while the operator runs |

See [Settings](settings.md) for the settings object.

<a name="testing-with-configuration"></a>
## Testing with configuration

A test sets variables with `operatortest.Env`. The framework reads them when the cluster boots, and restores them when the test ends:

```go
// tests/feature/cache_test.go
func TestANewCacheIsStoredWithTheImageOfTheRegistry(t *testing.T) {
	cluster := tests.New(t, operatortest.Env(map[string]string{"CACHE_REGISTRY": "registry.acme.io"}))

	cluster.Create(factory.Cache())

	cluster.AssertThat[v1.Cache]("sessions", "the pinned image", func(c *v1.Cache) bool {
		return c.Spec.Image == "registry.acme.io/redis:7"
	})
}
```

A test cluster has leader election off and no metrics or health ports. `operatortest.Env` is the only place a test needs to touch the environment.

To learn more, check out the [Directory Structure](structure.md) guide's section on [the bootstrap folder](structure.md#bootstrap-and-services).
