# Polling

- [Introduction](#introduction)
- [Polling a whole controller](#polling-a-whole-controller)
- [Polling one object](#polling-one-object)
- [Retrying after an error](#retrying-after-an-error)
    - [Backoff](#backoff)
    - [Choosing the delay yourself](#choosing-the-delay-yourself)
- [Waiting for something to finish](#waiting-for-something-to-finish)
- [Choosing a delay](#choosing-a-delay)
- [Testing polling](#testing-polling)

<a name="introduction"></a>
## Introduction

A controller runs when something changes: the subject, an object it owns or an object it watches. Some truth does not live in the cluster. A DNSRecord may exist and still not answer, because the provider publishes it a few minutes later. No object changes when it does, so no event runs the reconcile.

For this, the reconcile asks to run again after a delay. You may ask for it on a whole controller with `Every`, or for one object with `RequeueAfter` on the result. The framework also retries a reconcile that is not ready, with a growing delay.

```go
// controllers/dnsrecord/reconcile.go
package dnsrecord

import (
	"slices"
	"time"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/httpclient"

	"dns-operator/api/v1"
)

type answer struct {
	Values []string `json:"values"`
}

func Reconcile(r *operator.Request, rec *v1.DNSRecord) *operator.Result {
	res, err := httpclient.Get(r, "https://dns.acme.io/v1/records/"+rec.Spec.Name)
	if err != nil {
		return operator.NotReady("LookupFailed", err)
	}
	got, err := res.JSON[answer]()
	if err != nil {
		return operator.NotReady("LookupFailed", err)
	}
	if !slices.Contains(got.Values, rec.Spec.Value) {
		return operator.NotReady("Propagating", "%s does not answer %s yet", rec.Spec.Name, rec.Spec.Value).
			RequeueAfter(30 * time.Second)
	}

	return operator.Apply().
		Ready("Propagated", "%s answers %s", rec.Spec.Name, rec.Spec.Value).
		RequeueAfter(time.Duration(rec.Spec.TTL) * time.Second)
}
```

This reconcile asks the DNS provider for the record. It asks again in 30 seconds while the record does not answer, and after the TTL of the record once it does. Faking the provider in tests is in [faking HTTP calls](testing.md#faking-http-calls).

<a name="polling-a-whole-controller"></a>
## Polling a whole controller

`Every` runs the reconcile again, for each object of the kind, after each run:

```go
// controllers/controllers.go
c.Reconcile(dnsrecord.Reconcile).
	Every(5 * time.Minute)
```

Use it when the truth of every object lives outside the cluster, such as a DNS zone. The delay counts from the end of a run. A change to an object still runs the reconcile at once.

<a name="polling-one-object"></a>
## Polling one object

`RequeueAfter` on a result asks for one more run of this object after a delay. Use it when the delay depends on the object, or when only some runs need it:

```go
// controllers/dnsrecord/reconcile.go
return operator.Apply().Ready("Propagated", "%s answers %s", rec.Spec.Name, rec.Spec.Value).
	RequeueAfter(time.Duration(rec.Spec.TTL) * time.Second)
```

A `RequeueAfter` wins over `Every`, over the retry of a `NotReady` and over everything else. A delay of zero or less asks for none. `operator.RequeueAfter(d)` alone writes nothing but the status. See [coming back later](results.md#coming-back-later).

<a name="retrying-after-an-error"></a>
## Retrying after an error

The delay after a run that is not ready depends on how it ended:

| The run ends with | The next run |
|---|---|
| `RequeueAfter(d)` | After `d`, whatever else it says |
| `NotReady` with an error | After a backoff |
| `NotReady` with a format | At the next change |
| `Fail` with an error that carries no condition | After a backoff |
| `Fail` with an error that carries a condition and `RetryAfter` | After that delay |
| `Fail` with an error that carries a condition and no `RetryAfter` | At the next change |
| Ready, with `Every` on the controller | After the delay of `Every` |
| Ready, without `Every` | At the next change |

With `Every` on the controller, a run that is not ready and has no delay of its own retries after a backoff.

<a name="backoff"></a>
### Backoff

A backoff doubles the delay after each failed run of an object, from 5 milliseconds to 1000 seconds. A run that succeeds starts it again from the beginning. The backoff is per object, so one broken DNSRecord does not slow the others.

A `NotReady` with an error is the form for a problem that may go away by itself, such as a connection that failed. A `NotReady` with a format is the form for a state that only a change fixes. An example is a record type that the provider does not support.

<a name="choosing-the-delay-yourself"></a>
### Choosing the delay yourself

When you know when to try again, say it. A provider that answers `429` tells you how long to wait. Build the error with `RetryAfter` and return it with `Fail`:

```go
// controllers/dnsrecord/reconcile.go
return operator.Fail(operator.NotReadyError("ProviderBusy", "%s", err).Wrap(err).RetryAfter(time.Minute))
```

See [error handling](errors.md) for the errors that carry a condition.

<a name="waiting-for-something-to-finish"></a>
## Waiting for something to finish

A reconcile may wait for a change outside the cluster, such as a record that spreads through the DNS servers. It writes the state, asks to run again, and checks the state next time. The request says how long the object has waited:

```go
// controllers/dnsrecord/reconcile.go
if waited := r.ReadyDuration("Propagating"); waited > time.Hour {
	return operator.NotReady("PropagationStuck", "%s has not answered %s for %s", rec.Spec.Name, rec.Spec.Value, date.DurationForHumans(waited)).Warn()
}

return operator.NotReady("Propagating", "%s does not answer %s yet", rec.Spec.Name, rec.Spec.Value).RequeueAfter(30 * time.Second)
```

`r.ReadyDuration(reason)` returns how long `Ready` has been false since it last turned false, when its current reason is `reason`, or zero. It reads the clock of the [application](time.md), so tests move it.

<a name="choosing-a-delay"></a>
## Choosing a delay

Each run reads the cache and may call an outside system. A short delay on many objects makes many calls.

- Poll no faster than the outside system needs. A zone that changes once a day needs an hour, not a second.
- Set a delay that is a setting in your [services](services.md), so you change it without a new build.
- Keep `Every` for kinds whose truth lives outside the cluster. A kind that only reads other objects needs a [watch](controllers.md#watching-what-you-read) instead.

<a name="testing-polling"></a>
## Testing polling

A reconcile test without a cluster reads the delay from the outcome:

```go
// controllers/dnsrecord/reconcile_test.go
func TestItAsksAgainInThirtySecondsWhileTheRecordDoesNotAnswer(t *testing.T) {
	client, fake := operatortest.HTTP(t)
	fake.Respond("dns.acme.io/v1/records/*", httpclienttest.JSON(map[string]any{"values": []string{}}))

	outcome := operatortest.Reconcile(t, dnsrecord.Reconcile, factory.DNSRecord(), operatortest.WithHTTP(client))

	if got := outcome.RequeueAfter(); got != 30*time.Second {
		t.Errorf("RequeueAfter() = %s, want 30s", got)
	}
}
```

`Every` belongs to the controller, not to the result, so `outcome` does not show it. A cluster test that waits for a second run needs a short delay. Read the delay from your [services](services.md), and set it short in the test with `operatortest.Env`.

To learn more, check out the controllers guide's section on [polling an outside system](controllers.md#polling-an-outside-system).
