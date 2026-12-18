# Metrics

- [Introduction](#introduction)
- [Counting events](#counting-events)
- [Setting a current value](#setting-a-current-value)
- [Timing work](#timing-work)
- [Removing a series](#removing-a-series)
- [Choosing labels](#choosing-labels)
- [Available metrics](#available-metrics)
- [Testing metrics](#testing-metrics)

<a name="introduction"></a>
## Introduction

Logs and events tell you what happened to one object. Metrics tell you how often something happens and how long it takes. You need them to see an issuer that gets slow, or a Certificate that nobody renews.

The framework already exports the metrics of controller-runtime, such as the length of each work queue and the duration of each reconcile. You add your own with three functions: `operator.Counter`, `operator.Gauge` and `operator.Histogram`. Each describes a metric. The first use in an application creates it on the registry of that application, so the metrics port serves yours with the others.

```go
// controllers/certificate/reconcile.go
package certificate

import (
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan"

	"certificate-operator/api/v1"
	"certificate-operator/services"
)

const renewBefore = 30 * 24 * time.Hour

var issues = operator.Counter("certificate_issues_total", "Certificates issued or renewed.", "issuer")

func Reconcile(r *operator.Request, cert *v1.Certificate) *operator.Result {
	if !cert.Status.NotAfter.IsZero() && time.Until(cert.Status.NotAfter.Time) > renewBefore {
		return operator.RequeueAfter(time.Until(cert.Status.NotAfter.Time.Add(-renewBefore)))
	}

	notAfter, err := services.From(r).Issue(r, cert.Spec.Issuer, cert.Spec.DNSName)
	if err != nil {
		return operator.NotReady("IssueFailed", err)
	}
	issues.With(r, cert.Spec.Issuer).Inc()
	cert.Status.NotAfter = metav1.NewTime(notAfter)

	return operator.Apply(tlsSecret(cert))
}
```

A metric is a package variable. Describe it once, at the top of the file that uses it. It registers nothing until you use it. Every call takes the context of the application, and a `*operator.Request` is one. The context leads to the registry of that application, so two operators in one process never share a value. The framework serves the registry at `/metrics` on port 8080. Pass `run --metrics-port` to move it, or `--metrics-port=0` to turn it off. Your Prometheus scrapes it as it scrapes any other target.

> [!NOTE]
> Describing the same name, help and labels twice gives the same series in one application. Describing a name again with another type or other labels panics at the first use.

> [!NOTE]
> A call with a context that carries no application, such as `context.Background()`, counts on the registry of controller-runtime. The metrics port serves it, so nothing is lost, and tests of such code share it.

<a name="counting-events"></a>
## Counting events

A counter only goes up. `operator.Counter` takes a name, a help text and the names of the labels. `With` takes the context and one value for each label, in the same order, and `Inc` adds one:

```go
// controllers/certificate/reconcile.go
issues.With(r, cert.Spec.Issuer).Inc()
```

`Add` adds any positive number. Use a counter for things you count: requests, retries, failures. Name it with a unit or a noun and end it with `_total`.

<a name="setting-a-current-value"></a>
## Setting a current value

A gauge goes up and down. Use it for a value that changes, such as the seconds until a certificate expires:

```go
// controllers/certificate/reconcile.go
var expiry = operator.Gauge("certificate_expiry_seconds", "Seconds until the Certificate checked last expires.", "issuer")

expiry.With(r, cert.Spec.Issuer).Set(time.Until(notAfter).Seconds())
```

`Set` replaces the value, and `Inc`, `Dec`, `Add` and `Sub` change it. A gauge keeps its last value until you change it again.

<a name="timing-work"></a>
## Timing work

A histogram counts how long something takes, in buckets. `operator.Histogram` uses the default buckets, which cover 5 milliseconds to 10 seconds. `Since` observes the seconds that passed since a start time:

```go
// controllers/certificate/reconcile.go
var duration = operator.Histogram("certificate_issue_duration_seconds", "Time the issuer takes to sign a Certificate.", "issuer")

start := time.Now()
notAfter, err := services.From(r).Issue(r, cert.Spec.Issuer, cert.Spec.DNSName)
duration.Since(r, start, cert.Spec.Issuer)
```

`With(r, ...).Observe(seconds)` does the same when you hold the number already.

<a name="removing-a-series"></a>
## Removing a series

A series stays in the registry until you remove it. When the last Certificate of an issuer is gone, the `expiry` gauge of that issuer would show its last value for ever. `Delete` takes the same context and label values as `With`, removes the series, and returns whether it existed.

A series belongs to every object that records the same label values. Here the label is the issuer, so remove the series only when no other Certificate uses that issuer. Do it in the [finalizer](controllers.md), which runs while the object is deleted. The Certificate being deleted is still in the cache, so it counts as one. `ListBy` needs an [index](reading.md#finding-objects-by-a-field) on the issuer:

```go
// controllers/controllers.go
c.Reconcile(certificate.Reconcile).Finalize(certificate.Finalize).Index[v1.Certificate]("issuer", certificate.Issuer)
```

```go
// controllers/certificate/finalize.go
func Issuer(cert *v1.Certificate) []string {
	return []string{cert.Spec.Issuer}
}

func Finalize(r *operator.Request, cert *v1.Certificate) *operator.Result {
	same, err := r.ListBy[v1.Certificate]("issuer", cert.Spec.Issuer)
	if err != nil {
		return operator.Fail(err)
	}
	if len(same) == 1 {
		expiry.Delete(r, cert.Spec.Issuer)
	}

	return operator.Release()
}
```

`Delete` is on counters, gauges and histograms. It only touches the application that the context carries. Before the first `With`, it returns false and creates nothing.

<a name="choosing-labels"></a>
## Choosing labels

Each combination of label values is a series that Prometheus stores. A label with many values, such as the name of a certificate, makes many series.

> [!WARNING]
> A label with an unbounded value, such as an error message, grows the memory of the operator and of Prometheus without limit. Label by issuer, namespace or result.

`With` panics when you give a different number of values than the metric has labels. A test that runs the code finds this at once.

<a name="available-metrics"></a>
## Available metrics

| Function | Type | Methods of `With(ctx, ...)` |
|---|---|---|
| `operator.Counter(name, help, labels...)` | Counter | `Inc`, `Add` |
| `operator.Gauge(name, help, labels...)` | Gauge | `Set`, `Inc`, `Dec`, `Add`, `Sub` |
| `operator.Histogram(name, help, labels...)` | Histogram | `Observe`. `Since(ctx, start, values...)` is on the metric itself |

<a name="testing-metrics"></a>
## Testing metrics

`cluster.Operator().AssertMetric` polls until the metric reaches a value or the timeout passes. It adds up the series of all labels. Each cluster that `tests.New` creates has its own registry, so one test never sees the values of another, even when two clusters run at the same time:

```go
// tests/feature/certificate_test.go
func TestACertificateCountsItsFirstIssue(t *testing.T) {
	cluster := tests.New(t)

	cluster.Create(factory.Certificate())

	cluster.Operator().AssertMetric("certificate_issues_total", 1)
}
```

For a histogram, the value is the number of observations. For a gauge, it is the current value.

`cluster.Operator().AssertNoMetric` polls until the metric has no series. Use it after `Delete` on every series of a gauge, because Prometheus does not gather a gauge that has none.
