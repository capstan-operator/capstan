# Error Handling

- [Introduction](#introduction)
- [Choosing how to fail](#choosing-how-to-fail)
- [Stopping with a condition](#stopping-with-a-condition)
- [Retrying with backoff](#retrying-with-backoff)
- [Errors that carry a condition](#errors-that-carry-a-condition)
    - [Building a condition error](#building-a-condition-error)
    - [Writing your own error type](#writing-your-own-error-type)
- [Missing objects](#missing-objects)
- [Objects someone else owns](#objects-someone-else-owns)
- [Keeping secrets out of messages](#keeping-secrets-out-of-messages)
- [Testing errors](#testing-errors)

<a name="introduction"></a>
## Introduction

Things go wrong in an operator. A Secret is missing. An outside API returns a 403. A user picks a value that cannot work. Each failure needs two answers: what must the user know, and when must the operator try again?

The framework lets an error carry both. An error may say what condition to write, and how long to wait. An error that says nothing is retried with backoff.

```go
// controllers/certificate/reconcile.go
account, err := r.Require[corev1.Secret](cert.Spec.AccountSecret)
if err != nil {
	return operator.Fail(err)
}
```

`r.Require` returns an error that carries a condition. `operator.Fail` writes it, so the user sees `SecretMissing` in `kubectl get certificate`.

<a name="choosing-how-to-fail"></a>
## Choosing how to fail

| Situation | Return | The user sees | The framework |
|---|---|---|---|
| The user must fix something | `operator.NotReady(reason, format, args...)` | `Ready=False` with your message | Waits for a change |
| An outside call failed, and a retry may work | `operator.NotReady(reason, err)` | `Ready=False` with the error | Retries with backoff |
| An error that carries a condition | `operator.Fail(err)` | The condition of the error | Waits, or retries after the delay it sets |
| Something unexpected | `operator.Fail(err)` | Nothing changes | Retries with backoff, and logs the error |
| You cannot tell | `operator.Unknown(reason, format, args...)` | `Ready=Unknown` | Waits for a change |

<a name="stopping-with-a-condition"></a>
## Stopping with a condition

Use `operator.NotReady` for a failure that you understand. It writes `Ready=False` with a reason and a message, and it changes nothing else. Nothing is pruned.

```go
// controllers/certificate/reconcile.go
if len(cert.Spec.DNSNames) == 0 {
	return operator.NotReady("NoDNSNames", "spec.dnsNames is empty")
}
```

The reason is a short word in camel case, such as `NoDNSNames`. Users and scripts match on it. The message is a sentence for people.

With a format, the framework waits for a watch event. The object changes when the user fixes it, and the reconcile runs again.

<a name="retrying-with-backoff"></a>
## Retrying with backoff

When the cause may go away alone, ask for a retry. Pass an error to `operator.NotReady`. The condition shows the error, and the framework tries again with a growing delay.

```go
// controllers/certificate/reconcile.go
order, err := placeOrder(r, cert)
if err != nil {
	return operator.NotReady("OrderFailed", err)
}
```

An error that is not a condition goes to `operator.Fail`, and it retries the same way. The difference is that the user sees no condition. The framework logs the error, and the status stays as it was.

```go
// controllers/certificate/reconcile.go
if err := checkRateLimit(r, cert); err != nil {
	return operator.Fail(err)
}
```

Use `NotReady` with an error when a user needs to see the problem. Use `Fail` for a bug or a failure that you do not expect to last.

A `RequeueAfter` on the result wins over the backoff. A reconcile that succeeds resets the delay.

<a name="errors-that-carry-a-condition"></a>
## Errors that carry a condition

Deep in your code, a function knows what went wrong, but it cannot build a result. Let it return an error that carries the condition. The reconcile passes it to `operator.Fail`.

<a name="building-a-condition-error"></a>
### Building a condition error

`operator.NotReadyError` and `operator.UnknownError` build such an error. They take a reason and a format.

```go
// controllers/certificate/issuer.go
func checkIssuer(r *operator.Request, cert *v1.Certificate) error {
	issuer, err := r.Get[v1.Issuer](cert.Spec.IssuerRef)
	if err != nil {
		return err
	}
	if issuer == nil {
		return operator.NotReadyError("IssuerMissing", "issuer %s does not exist", cert.Spec.IssuerRef).
			RetryAfter(time.Minute).
			Warn()
	}

	return nil
}
```

Three calls change the error. `Wrap` keeps the cause, so `errors.Is` and `errors.As` still find it. `RetryAfter` sets how long to wait before the next run. `Warn` also records a Warning event.

```go
// controllers/certificate/reconcile.go
if err := checkIssuer(r, cert); err != nil {
	return operator.Fail(err)
}
```

`operator.Fail(nil)` changes nothing, so you may pass any error without a check.

<a name="writing-your-own-error-type"></a>
### Writing your own error type

Any error with a `Condition` method carries a condition. Give it to `operator.Fail`, and the framework writes that condition. `RequeueAfter` and `Event` methods on the error work too.

```go
// controllers/certificate/errors.go
type ACMEError struct{ Status int }

func (e *ACMEError) Error() string { return fmt.Sprintf("the ACME server returned %d", e.Status) }

func (e *ACMEError) Condition() metav1.Condition {
	return metav1.Condition{
		Type:    "Ready",
		Status:  metav1.ConditionFalse,
		Reason:  "ACMEUnavailable",
		Message: e.Error(),
	}
}
```

The framework finds the method with `errors.As`, so it also works when the error is wrapped.

<a name="missing-objects"></a>
## Missing objects

`r.Require` returns an error that carries a condition for a missing object. The reason is the kind with `Missing` added, such as `SecretMissing`, and the message is `Secret acme-account does not exist`.

Declare the kind with `Watches`, and the framework runs the reconcile again when the object appears. The user creates the Secret, and the certificate is issued. [Reading Objects](reading.md#requiring-an-object) shows `r.Require`.

<a name="objects-someone-else-owns"></a>
## Objects someone else owns

When `operator.Apply` meets an object that has the name you want, and the subject does not own it, it refuses to touch it. The reconcile fails with `operator.ErrOwnershipConflict`.

The error wraps `operator.ErrOwnershipConflict`, so `errors.Is` finds it. The framework retries with backoff. The conflict ends when the user removes or renames the other object. No condition is written, so look for the error in the logs of the operator.

<a name="keeping-secrets-out-of-messages"></a>
## Keeping secrets out of messages

An error from an outside system often holds a token or a password, and conditions and events are visible to everyone who reads the object. The framework removes secrets for you.

The framework replaces each value it read from a Secret, or wrote into a Secret, with `[redacted]`. This covers the conditions, the events, the logs and the error of the run. Values shorter than four characters are left alone.

```go
// controllers/certificate/reconcile.go
return operator.NotReady("OrderRejected", "the ACME server rejected the key %s", key)
```

```text
the ACME server rejected the key [redacted]
```

The framework also writes an error from the HTTP client without the body of the response. A 403 reads as `the request to https://acme.example/new-order returned 403 Forbidden`. The body is never in the message.

A value that came from somewhere other than a Secret, such as a key that an SDK returned, needs one call.

```go
// controllers/certificate/reconcile.go
operator.Redact(r, key)
```

`operator.Redact` panics when its context is not the request of a reconcile. [Logging](logging.md#keeping-secrets-out-of-logs) shows the same rule for logs.

<a name="testing-errors"></a>
## Testing errors

A unit test reads the result. The condition, the delay and the error are all on it.

```go
// controllers/certificate/reconcile_test.go
func TestACertificateWithoutNamesIsNotReadyNoDNSNames(t *testing.T) {
	cert := factory.Certificate(func(c *v1.Certificate) { c.Spec.DNSNames = nil })

	outcome := operatortest.Reconcile(t, certificate.Reconcile, cert, operatortest.WithServices(&services.Services{}))

	ready := outcome.Result.Readiness()
	if ready == nil || ready.Status == "True" || ready.Reason != "NoDNSNames" || ready.Message != "spec.dnsNames is empty" {
		t.Errorf("Readiness() = %+v, want reason NoDNSNames and message %q", ready, "spec.dnsNames is empty")
	}
}
```

A failure that retries has `outcome.Result.Err()` set and no readiness. A condition error with `RetryAfter` shows its delay in `outcome.RequeueAfter()`.

To see what a user sees, assert the condition in a feature test with `cluster.AssertReady` or `cluster.AssertNotReady`. To check that a secret stays hidden, read the message of the condition with `cluster.AssertThat` and look for `[redacted]`.

To learn more, check out the guide's section on [Results and Status](results.md#overriding-ready).
