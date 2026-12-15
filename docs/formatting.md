# Formatting

- [Introduction](#introduction)
- [Running the command](#running-the-command)
- [Checking in CI](#checking-in-ci)
- [Installing golangci-lint](#installing-golangci-lint)

<a name="introduction"></a>
## Introduction

`capstan fmt` fixes and formats your project in one command. Run it from the project root, the folder that holds `go.mod`. It runs these steps in order:

1. `go fix ./...` rewrites old Go code to the current style.
2. `golangci-lint run --fix` applies the fixes of your linters.
3. `golangci-lint fmt` formats the code as your `.golangci.yml` says.
4. `golangci-lint run` lists the findings that no tool could fix.

The command prints one line for each step, with the time it took. On a terminal, a spinner shows when a step takes more than a second. It lists the remaining findings by file. It exits with status 1 when any remain, and with 0 when the project is clean.

`capstan fmt` uses the `golangci-lint` on your `PATH`. Your `.golangci.yml` must use the v2 format. With an older `golangci-lint`, the command says so and stops.

<a name="running-the-command"></a>
## Running the command

```shell
capstan fmt
```

```text
go fix  310ms
golangci-lint run --fix  4.20s
golangci-lint fmt  520ms
golangci-lint run: 1 finding left for you to fix  1.10s

controllers/team/reconcile.go
  14:2 Error return value of `os.Remove` is not checked (errcheck)
```

Without `golangci-lint` on your `PATH`, the command runs `go fix ./...` and `gofmt -w` on the Go files of the module. It skips `testdata` and `vendor`. It then prints how to install `golangci-lint`.

<a name="checking-in-ci"></a>
## Checking in CI

`capstan fmt --check` writes nothing. It prints what each step would change, and the findings. It exits with status 1 when anything would change or a finding remains:

```shell
capstan fmt --check
```

In GitHub Actions, install `capstan` and `golangci-lint`, then run the check:

```yaml
# .github/workflows/format.yml
name: Format

on:
  pull_request:

jobs:
  format:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7

      - uses: actions/setup-go@v7
        with:
          go-version-file: go.mod

      - uses: golangci/golangci-lint-action@v9
        with:
          install-only: true

      - run: go install github.com/capstan-operator/capstan/cmd/capstan@latest

      - run: capstan fmt --check
```

<a name="installing-golangci-lint"></a>
## Installing golangci-lint

```shell
brew install golangci-lint
```

On a machine without Homebrew, use the official script:

```shell
curl -sSfL https://golangci-lint.run/install.sh | sh -s -- -b $(go env GOPATH)/bin v2.16.0
```
