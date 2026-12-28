# Capstan

A Kubernetes operator framework for people and coding agents, built on `controller-runtime`.

- [Homepage](https://capstan-operator.github.io/)
- [Documentation](https://capstan-operator.github.io/docs/)
- [Go package reference](https://pkg.go.dev/github.com/capstan-operator/capstan)
- [Releases](https://github.com/capstan-operator/capstan/releases)

## Install

Requires Go 1.27 or later.

```sh
go install github.com/capstan-operator/capstan/cmd/capstan@latest
```

## Develop

Install [mise](https://mise.jdx.dev/), then run:

```sh
mise install
```

This installs Go, golangci-lint and pre-commit, and sets up the git hooks. Commits run the format, vet, tidy and lint checks. Pushes run the tests.

## License

MIT. See [LICENSE.md](LICENSE.md). Mirrored packages carry their upstream notice in [LICENSE.laravel.md](LICENSE.laravel.md).
