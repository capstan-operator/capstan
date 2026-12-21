# Vetting

- [Introduction](#introduction)
- [Running the check](#running-the-check)
- [Available rules](#available-rules)
- [Using the rules in your editor and your CI](#using-the-rules-in-your-editor-and-your-ci)
- [Testing the rules](#testing-the-rules)

<a name="introduction"></a>
## Introduction

Capstan expects things from your code that the compiler cannot check. A handler writes through the `*operator.Result` it returns, reads the clock from the request, and reads objects through the request. When code breaks one of these rules, nothing fails until runtime, or never.

`capstan vet` checks these rules in your project and prints each mistake with the fix:

```shell
capstan vet ./...
```

```
controllers/team/reconcile.go:48:2: capstan/writes: r.Client().Update in a handler: return the object with operator.Apply instead
controllers/team/expiry.go:22:9: capstan/clock: time.Now in a handler: use date.Now(r)
```

A handler is any function whose first parameter is `*operator.Request`. This is the signature that `c.Reconcile`, `c.Validate`, `c.Mutate` and `c.Finalize` take. The closures inside a handler are part of it.

<a name="running-the-check"></a>
## Running the check

Pass package patterns to check some of the packages. They default to `./...`:

```shell
capstan vet

capstan vet ./controllers/...
```

Each line has the file, the line, the column, the rule and the fix. The exit code is 1 when a rule is broken, so a CI step fails. Code that does not compile stops the check with the compiler error.

<a name="available-rules"></a>
## Available rules

| Rule | In a handler, it reports | Fix |
|---|---|---|
| `capstan/writes` | `Create`, `Update`, `Patch`, `Delete` and `DeleteAllOf` on a client, the status writer included | Return the objects with `operator.Apply`, `operator.Patch` or `operator.Delete`. Set the status on the subject |
| `capstan/clock` | `time.Now`, `time.Since`, `time.Until`, `time.Sleep`, `time.After` and `time.Tick` | Use `date.Now(r)`, or return `operator.RequeueAfter(d)` |
| `capstan/reads` | `client.New`, `kubernetes.NewForConfig` and `GetAPIReader` | Read with `r.Get` or `r.List` |
| `capstan/goroutines` | A `go` statement | Run the work in the handler, or return `operator.RequeueAfter(d)` |
| `capstan/secrets` | A value read from a `corev1.Secret` (`Data` or `StringData`) as a direct argument of `fmt.Errorf`, `errors.New`, an event or a condition message | Name the key, never print the value |

The `secrets` rule checks the whole package, not only handlers. It follows a value only when it is a direct argument: `string(secret.Data["password"])` is reported, and a value copied into a variable first is not.

<a name="using-the-rules-in-your-editor-and-your-ci"></a>
## Using the rules in your editor and your CI

The rules are `go/analysis` analyzers in the `vet` package. `vet.Analyzers()` returns all of them, so your own `go vet -vettool` binary or your `golangci-lint` setup can load them:

```go
// cmd/vet/main.go
package main

import (
	"golang.org/x/tools/go/analysis/multichecker"

	"github.com/capstan-operator/capstan/vet"
)

func main() {
	multichecker.Main(vet.Analyzers()...)
}
```

<a name="testing-the-rules"></a>
## Testing the rules

Run `capstan vet` in the same CI job as `capstan test`. A project that breaks no rule prints nothing and exits with 0.

To learn more, check out the [testing guide](testing.md).
