# OpenTelemetry

- [Introduction](#introduction)
- [Turning it on](#turning-it-on)
- [What the operator traces](#what-the-operator-traces)
- [Adding your own spans](#adding-your-own-spans)
- [The trace id in logs](#the-trace-id-in-logs)
- [When no collector runs](#when-no-collector-runs)
- [Trying it locally](#trying-it-locally)
- [In a cluster](#in-a-cluster)
- [Testing spans](#testing-spans)

<a name="introduction"></a>
## Introduction

Metrics tell you that reconciles got slow. Logs tell you what happened to one object. Neither tells you where the time went inside one reconcile. A trace does. It shows each step of the reconcile as a span, with the time it took, and the calls to the API server and to other services below it.

The framework exports traces with OpenTelemetry. It is off until you set one variable. You write no code to get a span for each reconcile.

```shell
OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4317 capstan dev
```

<a name="turning-it-on"></a>
## Turning it on

Set `OTEL_EXPORTER_OTLP_ENDPOINT`. Without it, tracing is off, no tracer is installed, and every span is a no-op that costs almost nothing. `capstan about` shows the state in the `Tracing` row.

The framework reads the standard OpenTelemetry variables:

| Variable | Default | What it does |
|---|---|---|
| `OTEL_EXPORTER_OTLP_ENDPOINT` | none | The collector. Tracing is on when this is set |
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | the value above | An endpoint for traces only |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `grpc` | `grpc` or `http/protobuf`. Any other value stops the operator at start |
| `OTEL_EXPORTER_OTLP_HEADERS` | none | Headers sent with each export, such as an API key |
| `OTEL_SERVICE_NAME` | `Options.Name` | The `service.name` of the spans |
| `OTEL_RESOURCE_ATTRIBUTES` | none | More attributes on every span, as `key=value` pairs |
| `OTEL_TRACES_SAMPLER` | `parentbased_always_on` | The sampler. `OTEL_TRACES_SAMPLER_ARG` sets its ratio |
| `OTEL_SDK_DISABLED` | `false` | Set it to `true` to keep tracing off whatever the endpoint |

The variables of the exporter that are not in this table, such as the certificate and timeout variables, work too. The framework batches the spans and sends the last ones when the operator stops.

Each span also carries the resource of the operator:

| Attribute | Value |
|---|---|
| `service.name` | `OTEL_SERVICE_NAME`, else `Options.Name` |
| `service.version` | The version of the main module, when the binary knows it |
| `service.instance.id` | A random UUID that changes on every start, so you can filter one run. `OTEL_RESOURCE_ATTRIBUTES` overrides it |
| `k8s.pod.name` | `POD_NAME`, when set |
| `k8s.namespace.name` | `POD_NAMESPACE`, when set |

<a name="what-the-operator-traces"></a>
## What the operator traces

| Span | Attributes |
|---|---|
| `reconcile <Kind>` | `kind`, `namespace`, `name`, `generation`, `result`, `requeue_after` |
| `get <Kind>`, `list <Kind>` | `kind`, `namespace`, `name`, `member` |
| `apply <Kind>`, `patch <Kind>` | `kind`, `namespace`, `name`, `mode`, `member` |
| `prune <Kind>`, `delete <Kind>` | `kind`, `namespace`, `name`, `member` |
| `status <Kind>` | `kind`, `namespace`, `name` |
| `finalizer <Kind>` | `kind`, `namespace`, `name`, `action` (`add` or `remove`), `member` |
| `event <Reason>` | `reason`, `type` |
| `exec`, `logs` | `namespace`, `pod`, `container` |
| `command <name>` | `command` |
| `schedule <name>` | `task` |
| `webhook <path>` | `path`, `http.response.status_code`, `webhook.allowed`, `webhook.reason` (when denied), `webhook.patched` (mutation only) |
| `GET`, `POST` and the other methods | The attributes of the [HTTP client](services.md#reusable-http-clients) |

The reconcile span is the root. The reads, writes and calls of that reconcile are its children, and so are the spans that you add. `result` is `ok`, `requeue` or `error`. `requeue_after` is set when the reconcile asks to run again, such as `30s`. A failed reconcile marks its span with the status `Error` and the message of the error. An error from your handler goes through the redaction of [Error Handling](errors.md#keeping-secrets-out-of-messages) first.

A `get` or a `list` is a read of the cluster. A read from the cache is fast, and you see it as a short span. A denied object is not a failure, so the span keeps its status and says `webhook.allowed=false` with the message in `webhook.reason`. A mutating webhook sets `webhook.patched` to whether it changed the object. The `webhook` span continues the trace of the caller when the request has a `traceparent` header. The API server sends none, so a webhook call starts a trace of its own.

The HTTP client makes a client span for each attempt, below the span of the context you pass. Pass the request, as in `httpclient.Get(r, url)`, and the call lands inside the reconcile. A call with a context that holds no span makes no span.

<a name="adding-your-own-spans"></a>
## Adding your own spans

Call `tracing.Start` with the request. It returns a context and a span. End the span when the step ends:

```go
// controllers/tenant/reconcile.go
ctx, span := tracing.Start(r, "ResolveQuota", "tenant", tenant.Name)
defer span.End()

quota, err := services.From(ctx).Quota.For(ctx, tenant.Spec.Plan)
```

The span is a child of the reconcile span. A call that you make with the new context, such as an HTTP request, is a child of your span. Give the attributes as pairs of a key and a value, as with `slog`.

Use `defer span.End()` so that every return ends the span. When tracing is off, `tracing.Start` returns the context unchanged and a span that records nothing, so you do not check whether it is on.

<a name="the-trace-id-in-logs"></a>
## The trace id in logs

A log line written with the context of a span carries `trace_id` and `span_id`. Search the logs for the id of a trace that you found in your tracing tool, or open the trace from a line.

```go
// controllers/tenant/reconcile.go
slog.InfoContext(r, "namespace provisioned", "objects", len(objects))
```

```text
level=INFO msg="namespace provisioned" kind=Tenant namespace=platform name=acme trace_id=4bf92f3577b34da6a3ce929d0e0e4736 span_id=00f067aa0ba902b7 objects=3
```

The request is a context of the reconcile span, so the line carries both ids. A line written with a context that holds no span has neither.

<a name="when-no-collector-runs"></a>
## When no collector runs

The starter image sets the endpoint for you, and a cluster often has no collector. This is normal. The operator never fails and never waits for an export. A reconcile ends at the same time with a collector or without one.

The warning comes when an export fails, not when the collector goes away. An open gRPC connection to a collector pod can keep working after its Service is removed, so the warning can come late. The operator writes one warning and stays quiet until an export works again:

```text
level=WARN msg="cannot export traces, unset OTEL_EXPORTER_OTLP_ENDPOINT to turn tracing off or run a collector at the endpoint" endpoint=http://otel-collector:4317 protocol=grpc err="..."
```

When the collector comes back, the operator writes one more line. It can come minutes later, because the exporter backs off between its tries:

```text
level=INFO msg="trace export recovered" endpoint=http://otel-collector:4317 protocol=grpc
```

To remove the warning, unset the variable or run a collector at the endpoint.

A long-running operator never waits for the collector. A short command, such as `capstan about` or a console command, sends its spans when it exits. When the endpoint is set but nothing answers, that exit waits up to 3 seconds.

<a name="trying-it-locally"></a>
## Trying it locally

Jaeger takes OTLP and shows the traces in a browser. Start Jaeger v2. It takes OTLP over gRPC on port 4317 and over HTTP on port 4318 with no setting, and it serves the interface on port 16686:

```shell
docker run --rm --name jaeger -p 16686:16686 -p 4317:4317 -p 4318:4318 \
  jaegertracing/jaeger:latest
```

Run the operator with the endpoint of the container:

```shell
OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4317 capstan dev
```

Create an object, then open `http://localhost:16686`. Pick the service that has the name of your operator and look at the `reconcile` traces. Port 4318 takes `http/protobuf`: set `OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf` and the endpoint `http://localhost:4318`.

<a name="in-a-cluster"></a>
## In a cluster

Set the variables in the `env` of the Deployment. Set `POD_NAME` and `POD_NAMESPACE` with the field reference, so that each span names its pod:

```yaml
# manifests/operator.yaml
env:
  - name: OTEL_EXPORTER_OTLP_ENDPOINT
    value: http://otel-collector.observability:4317
  - name: POD_NAME
    valueFrom:
      fieldRef:
        fieldPath: metadata.name
  - name: POD_NAMESPACE
    valueFrom:
      fieldRef:
        fieldPath: metadata.namespace
```

The image of the starter sets `OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4317`. The name `otel-collector` resolves to a Service of that name in the namespace of the operator. To use another collector, set the variable in the `env`: the `env` of the Deployment wins over the image. To turn tracing off, set `OTEL_SDK_DISABLED` to `true`, or give the variable an empty value.

<a name="testing-spans"></a>
## Testing spans

Tracing is off in a test, because no test sets the endpoint. `tracing.Start` returns a span that records nothing, so code with spans of its own runs the same in a test.

Test the effect of the work, as [Logging](logging.md#testing-logs) says. A span is for a person who looks at a trace, and a test that matches span names breaks when you rename a step.

To learn more, check out the guide's section on [Metrics](metrics.md#introduction).
