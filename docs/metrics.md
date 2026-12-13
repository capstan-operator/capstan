# Metrics

- [Introduction](#introduction)
- [Counting events](#counting-events)
- [Setting a current value](#setting-a-current-value)
- [Timing work](#timing-work)
- [Choosing labels](#choosing-labels)
- [Available metrics](#available-metrics)
- [Testing metrics](#testing-metrics)

<a name="introduction"></a>
## Introduction

Logs and events tell you what happened to one object. Metrics tell you how often something happens and how long it takes. You need them to see an issuer that gets slow, or a Certificate that nobody renews.

The framework already exports the metrics of controller-runtime, such as the length of each work queue and the duration of each reconcile. You add your own with three functions: `operator.Counter`, `operator.Gauge` and `operator.Histogram`. Each registers a metric on the same registry, so the metrics port serves yours with the others.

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
	issues.With(cert.Spec.Issuer).Inc()
	cert.Status.NotAfter = metav1.NewTime(notAfter)

	return operator.Apply(tlsSecret(cert))
}
```

A metric is a package variable. Register it once, at the top of the file that uses it. The framework serves the registry at `/metrics` on port 8080. Pass `run --metrics-port` to move it, or `--metrics-port=0` to turn it off. Your Prometheus scrapes it as it scrapes any other target.

> [!NOTE]
> Registering the same name, help and labels twice returns the same metric. Registering a name again with another type or other labels panics at start.

<a name="counting-events"></a>
## Counting events

A counter only goes up. `operator.Counter` takes a name, a help text and the names of the labels. `With` takes one value for each label, in the same order, and `Inc` adds one:

```go
// controllers/certificate/reconcile.go
issues.With(cert.Spec.Issuer).Inc()
```

`Add` adds any positive number. Use a counter for things you count: requests, retries, failures. Name it with a unit or a noun and end it with `_total`.

<a name="setting-a-current-value"></a>
## Setting a current value

A gauge goes up and down. Use it for a value that changes, such as the seconds until a certificate expires:

```go
// controllers/certificate/reconcile.go
var expiry = operator.Gauge("certificate_expiry_seconds", "Seconds until the Certificate checked last expires.", "issuer")

expiry.With(cert.Spec.Issuer).Set(time.Until(notAfter).Seconds())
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
duration.Since(start, cert.Spec.Issuer)
```

`With(...).Observe(seconds)` does the same when you hold the number already.

<a name="choosing-labels"></a>
## Choosing labels

Each combination of label values is a series that Prometheus stores. A label with many values, such as the name of a certificate, makes many series.

> [!WARNING]
> A label with an unbounded value, such as an error message, grows the memory of the operator and of Prometheus without limit. Label by issuer, namespace or result.

`With` panics when you give a different number of values than the metric has labels. A test that runs the code finds this at once.

<a name="available-metrics"></a>
## Available metrics

| Function | Type | Methods of `With(...)` |
|---|---|---|
| `operator.Counter(name, help, labels...)` | Counter | `Inc`, `Add` |
| `operator.Gauge(name, help, labels...)` | Gauge | `Set`, `Inc`, `Dec`, `Add`, `Sub` |
| `operator.Histogram(name, help, labels...)` | Histogram | `Observe`. `Since(start, values...)` is on the metric itself |

<a name="testing-metrics"></a>
## Testing metrics

`cluster.Operator().AssertMetric` polls until the metric reaches a value or the timeout passes. It adds up the series of all labels. For a counter or a histogram, it counts what happened since `tests.New` created the cluster, so one test does not see the counts of another:

```go
// tests/feature/certificate_test.go
func TestACertificateCountsItsFirstIssue(t *testing.T) {
	cluster := tests.New(t)

	cluster.Create(factory.Certificate())

	cluster.Operator().AssertMetric("certificate_issues_total", 1)
}
```

For a histogram, the value is the number of observations. For a gauge, it is the current value, and the series of earlier tests count too. Prefer a counter when you assert in a test.
