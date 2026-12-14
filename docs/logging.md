# Logging

- [Introduction](#introduction)
- [Configuration](#configuration)
- [Writing log lines](#writing-log-lines)
- [What each line carries](#what-each-line-carries)
- [Choosing a level](#choosing-a-level)
- [Logging outside a reconcile](#logging-outside-a-reconcile)
- [Keeping secrets out of logs](#keeping-secrets-out-of-logs)
- [Testing logs](#testing-logs)

<a name="introduction"></a>
## Introduction

An operator runs for months with no one watching. When a tenant is not provisioned, the logs are the first place you look. A line that says `namespace provisioned` is no help when forty tenants are reconciled at once. You need to know which object it was.

The framework uses `log/slog` from the standard library. It adds the kind, the namespace and the name of the object to every line that you write with the request. You learn no new API.

```go
// controllers/tenant/reconcile.go
slog.InfoContext(r, "namespace provisioned", "objects", len(objects))
```

```text
time=2026-12-11T10:00:00.000Z level=INFO msg="namespace provisioned" kind=Tenant namespace=platform name=acme objects=3
```

<a name="configuration"></a>
## Configuration

The only variable the framework reads is `LOG_LEVEL`. It takes `debug`, `info`, `warn` or `error`. Without it, the level is `info`.

```shell
LOG_LEVEL=debug
```

A value that is not one of these stops the operator at start. To set the level in code, use `Options.Configure`.

```go
// bootstrap/app.go
Configure: func(cfg *operator.Config) {
	cfg.Log.Level = slog.LevelDebug
},
```

`Configure` runs after the variable was read, so a value set in code replaces it. [Settings](settings.md#framework-settings) explains the order.

<a name="writing-log-lines"></a>
## Writing log lines

Use the `Context` form of each `slog` function, and pass the request as the context. The request is a `context.Context`.

```go
// controllers/tenant/quota.go
slog.InfoContext(r, "raising quota", "target", quota.Name, "cpu", tenant.Spec.CPU.String())
slog.WarnContext(r, "quota is below the usage", "target", quota.Name)
```

A call without a context, such as `slog.Info`, writes the line with no kind, namespace or name. Pass the request every time.

Give the line a short message and put the values in key and value pairs. A message that stays the same is easy to search for, and the pairs are easy to filter.

<a name="what-each-line-carries"></a>
## What each line carries

A line written with the request carries these fields.

| Field | Value |
|---|---|
| `kind` | The kind of the subject, such as `Tenant` |
| `namespace` | The namespace of the subject |
| `name` | The name of the subject |
| `trace_id` | The id of the trace, when the context has a span |
| `span_id` | The id of the span, when the context has a span |

The framework writes the lines as text on standard error. A line from your own code and a line from the framework look the same.

<a name="choosing-a-level"></a>
## Choosing a level

Use the level that tells a reader how much to care.

| Level | Use it for |
|---|---|
| `Debug` | Detail for a developer, such as a value that you computed |
| `Info` | A thing that happened, such as a quota that changed |
| `Warn` | A thing that works but is not right |
| `Error` | A thing that failed and needs a person |

Do not log an error that you return. The framework logs it when a reconcile fails. Do not log what the status or an event already says. A user who runs `kubectl describe` sees those.

<a name="logging-outside-a-reconcile"></a>
## Logging outside a reconcile

A command has no subject. Use `slog` with the context that the command gets. The lines carry no kind, namespace or name.

```go
// commands/inspect.go
func (Inspect) Run(ctx context.Context, c *console.Console) error {
	slog.InfoContext(ctx, "inspecting the tenants")

	return nil
}
```

The framework starts its logger when the operator boots, after `services.New` ran. A line written inside `services.New` uses the standard logger of Go, with its own format.

<a name="keeping-secrets-out-of-logs"></a>
## Keeping secrets out of logs

The framework replaces each value that the run read from a Secret with `[redacted]`. This covers the message of the line, its values, errors, and groups of values. Values shorter than four characters are left alone.

```go
// controllers/tenant/reconcile.go
slog.InfoContext(r, "login", "token", token, "err", err)
```

```text
level=INFO msg=login kind=Tenant namespace=platform name=acme token=[redacted] err="rejected [redacted]"
```

The rule holds only for a line that you write with the request, because the request carries the list of secrets. A line without it is not cleaned.

For a secret that did not come from a Secret object, call `operator.Redact(r, value)`. The call affects the rest of that run only. The next run starts with a clean list. [Error Handling](errors.md#keeping-secrets-out-of-messages) shows the same rule for conditions and events.

<a name="testing-logs"></a>
## Testing logs

Test what the log is about, not the line. A test that matches the text of a log breaks when you rewrite a message.

Check the effect of the work with the status and the events. Check that a secret stays out of a message by reading the condition.

```go
// tests/feature/tenant_test.go
cluster.AssertThat[v1.Tenant]("acme", "no password in the message", func(tenant *v1.Tenant) bool {
	cond := meta.FindStatusCondition(tenant.Status.Conditions, "Ready")

	return cond != nil && !strings.Contains(cond.Message, password)
})
```

To read the lines while a test runs, set the level with `operatortest.Env`. Run the test with `go test -v` to see the output.

```go
// tests/feature/tenant_test.go
cluster := tests.New(t, operatortest.Env(map[string]string{"LOG_LEVEL": "debug"}))
```

To learn more, check out the guide's section on [Recording events](results.md#recording-events).
