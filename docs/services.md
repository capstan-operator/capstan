# Services

- [Introduction](#introduction)
- [Building your services](#building-your-services)
    - [Reading settings](#reading-settings)
    - [Reusable HTTP clients](#reusable-http-clients)
- [Using services](#using-services)
    - [In reconciles and webhooks](#in-reconciles-and-webhooks)
    - [In commands and scheduled tasks](#in-commands-and-scheduled-tasks)
- [Using other libraries](#using-other-libraries)
    - [Opening the connection](#opening-the-connection)
    - [Using it in a reconcile](#using-it-in-a-reconcile)
    - [Faking it in tests](#faking-it-in-tests)
- [Organizing services as your operator grows](#organizing-services-as-your-operator-grows)
    - [What belongs on `Services`](#what-belongs-on-services)
    - [Avoiding import cycles](#avoiding-import-cycles)
- [Shared state and concurrency](#shared-state-and-concurrency)
- [Testing with services](#testing-with-services)

<a name="introduction"></a>
## Introduction

A DNS operator needs a few things that live outside the cluster. It may need the address of a DNS provider, the zone it manages, and a token for the provider. You read these once when the operator starts. You do not read them again in every reconcile.

Threading each value down through controllers and helper functions adds clutter to every signature. Package-level variables hide the dependency, and they make parallel tests share state.

The `services` package in `services/services.go` solves this. It defines three things. `Services` is a struct for the shared dependencies of your operator. `New` builds them from the environment. `From` reads them back:

```go
// services/services.go
package services

import (
	"context"

	"github.com/capstan-operator/capstan"
)

type Services struct{}

func New(env *operator.Env, app *operator.App) Services {
	return Services{}
}

func From(ctx context.Context) *Services {
	return operator.ServicesOf[*Services](ctx)
}
```

In `bootstrap/app.go`, the line `Services: operator.BuildServices(services.New)` registers your constructor. The framework calls `services.New` once, when the operator boots. It keeps a pointer to the value you return.

Your services live on the application, not in package-level variables. Each test builds its own `Services`, so tests can change a field without touching other tests.

<a name="building-your-services"></a>
## Building your services

When your operator talks to an outside system, add a field to `Services` and build it in `services.New`. This example gives a DNS operator the name of its zone and a client for the DNS provider:

```go
// services/services.go
package services

import (
	"context"
	"time"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/httpclient"
)

type Services struct {
	Zone string
	DNS  *httpclient.Client
}

func New(env *operator.Env, app *operator.App) Services {
	return Services{
		Zone: env.String("DNS_ZONE", ""),
		DNS: httpclient.BaseURL(env.String("DNS_URL", "")).
			Token(env.String("DNS_TOKEN", "")).
			Timeout(env.Duration("DNS_TIMEOUT", 10*time.Second)),
	}
}

func From(ctx context.Context) *Services {
	return operator.ServicesOf[*Services](ctx)
}
```

`New` receives an `*operator.App`. It gives you `app.Name()`, `app.Group()`, `app.Logger()` and `app.HTTP()`.

<a name="reading-settings"></a>
### Reading settings

`*operator.Env` reads typed values from the environment: `String`, `Int`, `Bool` and `Duration`. Each takes a name and a fallback. `File` reads the content of the file that a variable points to, which suits a token mounted from a Secret.

A bad value does not panic. `Env` returns the fallback and remembers the problem. After `services.New` returns, the framework stops the operator and prints every problem at once:

```text
error: cannot start: bad environment: DNS_TIMEOUT is "soon", want a duration such as 30s
```

An empty variable counts as unset. See [Configuration](configuration.md#your-own-settings) for where these variables come from.

<a name="reusable-http-clients"></a>
### Reusable HTTP clients

`httpclient.BaseURL(...)` and the other helpers of the package return a client that sends each request through the HTTP client of the application in its context. Build it once in `services.New` and keep it on `Services`.

Because the client resolves the application at send time, a test can swap the real client for a fake without a change in your code. See [Testing with services](#testing-with-services).

<a name="using-services"></a>
## Using services

`services.From(ctx)` returns the `*Services` that `New` built. It accepts any context that comes from the operator. It panics when the context has no application or no services of that type.

<a name="in-reconciles-and-webhooks"></a>
### In reconciles and webhooks

An `*operator.Request` is a `context.Context`, so you pass `r` straight to `From`:

```go
// controllers/dnsrecord/fqdn.go
package dnsrecord

import (
	"strings"

	"dns-operator/api/v1"
	"dns-operator/services"

	"github.com/capstan-operator/capstan"
)

func fqdn(r *operator.Request, rec *v1.DNSRecord) string {
	zone := strings.Trim(services.From(r).Zone, ".")
	if zone == "" {
		return rec.Spec.Name
	}

	return rec.Spec.Name + "." + zone
}
```

The same call works in `Validate` and `Mutate` handlers, because they receive a request too.

<a name="in-commands-and-scheduled-tasks"></a>
### In commands and scheduled tasks

A command receives a `context.Context`, and so does a task in `commands.Schedule`. Pass it to `From`:

```go
// commands/prune_records.go
package commands

import (
	"context"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/console"

	"dns-operator/services"
)

type PruneRecords struct{}

func (PruneRecords) Name() string        { return "records:prune" }
func (PruneRecords) Description() string { return "Delete records that no object owns" }

func (PruneRecords) Run(ctx context.Context, c *console.Console) error {
	_, err := services.From(ctx).DNS.Post(ctx, "/prune")

	return err
}

var _ operator.Command = PruneRecords{}
```

<a name="using-other-libraries"></a>
## Using other libraries

An operator is a normal Go program. Capstan has no database, cache, queue or mail layer. For those, import the Go library you like and keep its client on `Services`. See [Helpers](helpers.md#what-is-included) for the list of what the framework does include.

This example makes a DNS operator keep a log of each name it publishes. The log lives in Postgres, and the operator reaches it through `github.com/jackc/pgx/v5/pgxpool`.

<a name="opening-the-connection"></a>
### Opening the connection

Put the library behind a small interface in a package of its own. The reconcile then depends on the interface, and a test can replace it:

```go
// changelog/changelog.go
package changelog

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Log interface {
	Record(ctx context.Context, name string, generation int64) error
}

type Postgres struct {
	pool *pgxpool.Pool
}

func Open(ctx context.Context, url string) (*Postgres, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}

	return &Postgres{pool: pool}, nil
}

func (p *Postgres) Record(ctx context.Context, name string, generation int64) error {
	_, err := p.pool.Exec(ctx,
		"INSERT INTO dns_changes (name, generation) VALUES ($1, $2) ON CONFLICT DO NOTHING",
		name, generation)

	return err
}
```

The insert uses `ON CONFLICT DO NOTHING`, because a reconcile may run many times for one generation.

Open the pool in `services.New`, with the URL from the environment:

```go
// services/services.go
package services

import (
	"context"

	"github.com/capstan-operator/capstan"

	"dns-operator/changelog"
)

type Services struct {
	Zone    string
	Changes changelog.Log
}

func New(env *operator.Env, app *operator.App) Services {
	changes, err := changelog.Open(context.Background(), env.String("DNS_DATABASE_URL", ""))
	if err != nil {
		panic(err)
	}

	return Services{
		Zone:    env.String("DNS_ZONE", ""),
		Changes: changes,
	}
}
```

`pgxpool.New` parses the URL and does not connect at once, so a database that is down does not stop the operator from starting. A bad URL panics, and the operator stops before it serves.

The framework has no shutdown hook for services. The pool lives as long as the process, and the operating system closes its connections when the operator exits.

<a name="using-it-in-a-reconcile"></a>
### Using it in a reconcile

Read the service with `services.From(r)`, as for any other service:

```go
// controllers/dnsrecord/reconcile.go
package dnsrecord

import (
	"dns-operator/api/v1"
	"dns-operator/services"

	"github.com/capstan-operator/capstan"
)

func Reconcile(r *operator.Request, rec *v1.DNSRecord) *operator.Result {
	err := services.From(r).Changes.Record(r, rec.Name, rec.Generation)
	if err != nil {
		return operator.Fail(err)
	}

	return operator.Apply().Ready("Recorded", "%s recorded at generation %d", rec.Spec.Name, rec.Generation)
}
```

`r` is a `context.Context`, so the request cancels the query when the reconcile stops. An error requeues the object with backoff. See [Error handling](errors.md).

<a name="faking-it-in-tests"></a>
### Faking it in tests

Write a fake that implements the interface, and give it to the reconcile with `operatortest.WithServices`:

```go
// controllers/dnsrecord/reconcile_test.go
package dnsrecord_test

import (
	"context"
	"testing"

	"github.com/capstan-operator/capstan/operatortest"

	"dns-operator/controllers/dnsrecord"
	"dns-operator/services"
	"dns-operator/tests/factory"
)

type fakeLog struct {
	names []string
}

func (f *fakeLog) Record(_ context.Context, name string, _ int64) error {
	f.names = append(f.names, name)

	return nil
}

func TestItRecordsTheNameItPublishes(t *testing.T) {
	log := &fakeLog{}

	operatortest.Reconcile(t, dnsrecord.Reconcile, factory.DNSRecord(),
		operatortest.WithServices(&services.Services{Changes: log}))

	if len(log.names) != 1 {
		t.Errorf("len(log.names) = %d, want 1", len(log.names))
	}
}
```

The test needs no database. Test `changelog.Postgres` on its own, against a real Postgres, in a test of that package.

<a name="organizing-services-as-your-operator-grows"></a>
## Organizing services as your operator grows

A `Services` struct with two fields is easy to read. A struct with twenty is not. Keep `services/services.go` short, and put each client in a package of its own, such as `dnsprovider`. The struct then holds one field per package.

<a name="what-belongs-on-services"></a>
### What belongs on `Services`

Put a value on `Services` when it is built once and read by many reconciles: a client, a parsed setting, a zone name. Do not put per-object state on it. Do not store the subject or its status there.

Settings that an admin changes while the operator runs do not belong on `Services` either. Read them from a settings object. See [Settings](settings.md).

<a name="avoiding-import-cycles"></a>
### Avoiding import cycles

The `services` package imports your client packages. A client package must not import `services`, or Go reports an import cycle. Give each client package its own constructor, such as `dnsprovider.NewClient(url, token)`, and let `services.New` call it.

A controller imports `services` to call `From`. A controller package never needs to import another controller package for this.

<a name="shared-state-and-concurrency"></a>
## Shared state and concurrency

The framework runs reconciles of one controller in parallel when you raise its concurrency. Every reconcile reads the same `*Services`. Treat its fields as read-only after `New` returns.

If a service holds state that changes, such as a cache or a counter, guard it with a mutex or use `sync/atomic`. The framework does not guard it for you.

<a name="testing-with-services"></a>
## Testing with services

A test of one reconcile gives the services to `operatortest.Reconcile`:

```go
// controllers/dnsrecord/reconcile_test.go
package dnsrecord_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan/operatortest"

	"dns-operator/controllers/dnsrecord"
	"dns-operator/services"
	"dns-operator/tests/factory"
)

func TestItPublishesTheNameInsideTheZone(t *testing.T) {
	outcome := operatortest.Reconcile(t, dnsrecord.Reconcile, factory.DNSRecord(),
		operatortest.WithServices(&services.Services{Zone: "acme.io"}))

	name := outcome.Applied[corev1.ConfigMap]("www").Data["fqdn"]
	if name != "www.acme.io" {
		t.Errorf("fqdn = %q, want %q", name, "www.acme.io")
	}
}
```

A feature test that boots the whole operator reads the same environment as the binary. Set a variable with `operatortest.Env`:

```go
// tests/feature/dnsrecord_test.go
cluster := tests.New(t, operatortest.Env(map[string]string{"DNS_ZONE": "acme.io"}))
```

To change a service after boot, edit the value that `From` returns on the cluster context. Each test builds its own `Services`, so nothing needs to be restored:

```go
// tests/feature/dnsrecord_test.go
client, fake := operatortest.HTTP(t)
cluster := tests.New(t, operatortest.WithHTTP(client))
services.From(cluster.Operator().Context()).Zone = "acme.io"
fake.Respond("dns.acme.io/*", httpclienttest.JSON(map[string]any{"ok": true}))
```

`operatortest.HTTP` returns an HTTP client and a fake that answers it. A request with no stub fails the test, so a reconcile cannot call a real DNS provider by accident.

To learn more, check out the [Configuration](configuration.md) guide's section on [your own settings](configuration.md#your-own-settings).
