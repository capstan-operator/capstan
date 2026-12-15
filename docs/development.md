# Development

- [Introduction](#introduction)
- [Running your operator locally](#running-your-operator-locally)
    - [The cluster](#the-cluster)
    - [What happens when you save a file](#what-happens-when-you-save-a-file)
    - [Ports](#ports)
    - [Webhooks in a local run](#webhooks-in-a-local-run)
    - [Asking why an object is not ready](#asking-why-an-object-is-not-ready)
    - [Stopping](#stopping)
    - [Verification commands](#verification-commands)
- [Developing with AI agents](#developing-with-ai-agents)
    - [Project instructions and skills](#project-instructions-and-skills)
    - [Version-matched framework documentation](#version-matched-framework-documentation)

<a name="introduction"></a>
## Introduction

Daily work on an operator uses three tools. `capstan dev` runs the operator against a local cluster. The Go toolchain builds and tests it. An AI coding agent may write and check code beside you.

This guide covers the local loop, and the instructions and skills that every new operator holds for an agent.

<a name="running-your-operator-locally"></a>
## Running your operator locally

An operator needs a cluster to talk to. `capstan dev` installs your CRDs in a cluster you give it and keeps your code running against it:

```shell
capstan dev
```

The command never makes or deletes a cluster. Use any cluster you can reach. The starter holds a `kind.yaml` for a local [kind](https://kind.sigs.k8s.io) cluster, which needs Docker:

```shell
kind create cluster --name team-operator --config kind.yaml --kubeconfig bin/kubeconfig
KUBECONFIG=bin/kubeconfig capstan dev
```

<a name="the-cluster"></a>
### The cluster

The command picks the kubeconfig in this order:

1. The `--kubeconfig` flag.
2. The `KUBECONFIG` environment variable.
3. `~/.kube/config`.

It uses the current context of that file. The `--context` flag picks another one. On start, it prints one line:

```text
cluster: kind-kind (https://127.0.0.1:52000)
```

The command writes the chosen context alone to `bin/dev/kubeconfig`, and the operator and `install` use that file. Git ignores `bin/`. Pass the file to `kubectl` when you look at the cluster:

```shell
kubectl --kubeconfig bin/dev/kubeconfig get teams
```

```text
NAME    READY   NAMESPACE    AGE
alpha   True    team-alpha   5s
```

When the server is not local, the command asks before it does anything:

```text
Apply CRDs to work (https://api.example.com)? [y/N]
```

A server is local when its host is `localhost`, `127.0.0.1`, `::1`, `host.docker.internal` or ends in `.orb.local`, or when the context name starts with `kind-`. Without a terminal, the command stops with exit code 1 and names `--yes`. Pass `--yes` to skip the question:

```shell
capstan dev --context work --yes
```

<a name="what-happens-when-you-save-a-file"></a>
### What happens when you save a file

The command builds your operator, applies your CRDs, and then watches your files. Saving a `.go` file, `go.mod` or `go.sum` rebuilds the operator, applies the CRDs again and restarts the operator. A new field in your `Spec` is then in the cluster before the new process starts.

`capstan dev` rebuilds with `air`, and `air` reads `.air.toml` in the project root. The starter holds that file. Without it, the command stops and says to copy it from a new project.

The operator runs `run --local`. With `--local`, leader election is off, so a local run takes no lock in the cluster.

The framework reads its settings from the process environment. It does not load a `.env` file. Set a variable in your shell before you start the command:

```shell
LOG_LEVEL=debug capstan dev
```

See [Configuration](configuration.md#environment-configuration).

<a name="ports"></a>
### Ports

Four flags set the ports of the local operator:

| Flag | Default | Serves |
|---|---|---|
| `--metrics-port` | 8080 | Prometheus metrics |
| `--health-port` | 0 (off) | `/healthz` and `/readyz` |
| `--webhook-port` | 9443 | The webhook server, `0` for off |
| `--debug-port` | A free port, `0` for off | `/debug/explain` on `127.0.0.1` |

```shell
capstan dev --metrics-port=9090 --health-port=8081
```

`capstan dev` writes the debug port to `bin/dev/health`, so `capstan explain` finds the local operator.

The operator checks that each port is free before it starts. A port in use gives an error that names the flag to change.

<a name="webhooks-in-a-local-run"></a>
### Webhooks in a local run

On a kind cluster, `capstan dev` runs your webhooks, your `Validate` and `Mutate` handlers and the conversion of your API versions. The operator stays on your machine. The API server of the cluster calls it there.

The command does this at start:

1. It asks the operator if it has webhooks. When it has none, the command does nothing more.
2. It looks for a host name that the kind node can reach. It tries `host.docker.internal` first, which works on Docker Desktop and OrbStack. It tries the gateway of the `kind` Docker network next, which works on Linux. It checks each one from inside the node.
3. It makes a certificate for that host name in `bin/dev/webhooks/`, and it keeps the certificate while the host name stays the same.
4. It installs the webhook configurations and the CRDs with the address `https://<host>:<webhook-port>/<path>` and the certificate, in place of a Service.

```text
webhooks: https://host.docker.internal:9443 (reached from work-control-plane)
```

The operator serves the webhooks on `--webhook-port` with that certificate. A file save installs them again with the new build. If neither host name works, the command stops and names what it tried. Pass `--webhook-port=0` to run without webhooks.

When you stop the command, it deletes the webhook configurations and points the CRDs back at the Service. With the command stopped, no webhook runs, so a validating webhook refuses nothing: deletes and other requests pass, unlike on a deployed operator, where the webhook fails closed. A later [deploy](deployment.md) starts clean. If the command is killed, run it again and stop it to clean up.

The command runs webhooks only on a kind cluster. On another cluster, the command prints `webhooks: off, <context> is not a kind cluster` and the operator serves no webhooks. The command finds the node with the Docker CLI, so Podman is not supported.

<a name="asking-why-an-object-is-not-ready"></a>
### Asking why an object is not ready

While `capstan dev` runs, ask the local operator why an object is in its state:

```shell
capstan explain team/alpha
```

The command prints what the last reconcile read, applied and pruned, and how it computed `Ready`. See [Debugging](debugging.md).

<a name="stopping"></a>
### Stopping

Ctrl-C stops the operator. The cluster stays. To remove a kind cluster, run `kind delete cluster --kubeconfig bin/kubeconfig`.

<a name="verification-commands"></a>
### Verification commands

Before you open a pull request, run the tests and the Go checks:

```shell
go test ./...
gofmt -w .
go vet ./...
capstan build --out=deploy --check
```

`go test ./...` starts a real API server for the feature tests, so it needs no cluster. See [Testing](testing.md). To run one test, pass a package and a filter, such as `go test ./tests/feature -run TestATeam`. Go caches passing runs. Pass `-count=1` to run them again after a change in the environment:

```shell
go test -count=1 ./...
```

`capstan build --out=deploy --check` writes nothing. It fails when `deploy/` no longer matches your code. See [Deployment](deployment.md#building-the-manifests).

<a name="developing-with-ai-agents"></a>
## Developing with AI agents

An operator has a fixed layout, explicit lists and fast tests. That gives an AI coding agent the context to write idiomatic code. Every new operator holds instructions and skills that tell the agent where code goes, how to test it, and where to read the framework source.

<a name="project-instructions-and-skills"></a>
### Project instructions and skills

The root of every new operator holds two files and a directory:

- `AGENTS.md` gives the agent the layout, the commands and the conventions of your operator.
- `CLAUDE.md` imports `AGENTS.md`, so tools that read either file get the same text.
- `.agents/skills/` holds four [Agent Skills](https://agentskills.io) that the agent loads when it works on one area.

| Skill | It covers |
|---|---|
| `writing-operators` | Finding the framework source, resources, `Rules()`, reconciles, results, services and settings |
| `testing-operators` | `operatortest`, factories, reconcile tests, cluster tests and assertions |
| `webhooks-and-versions` | `Validate` and `Mutate` webhooks, webhooks on built-in kinds, new API versions, conversion and `migrate` |
| `upgrading-go-operator` | Moving to a new release of the framework. See [Upgrading](upgrading.md) |

Update `AGENTS.md` and the skills as your operator grows. Add your domain words, the clients on `Services` and the conventions of your team, so each agent session follows them.

<a name="version-matched-framework-documentation"></a>
### Version-matched framework documentation

The framework changes fast. An agent that relies on memory or a web search may guess a signature that no longer exists. The `github.com/capstan-operator/capstan` module holds the guides for the exact version you use, in its `docs/` folder.

The `writing-operators` skill has a script that prints where the module lives:

```shell
.agents/skills/writing-operators/scripts/framework-path.sh
```

The agent reads `docs/documentation.md` in that folder, then opens the guide for the feature it works on. Run the script yourself when you want to browse the same guides offline.

To learn more about the files an agent edits, check out the [Directory Structure](structure.md) guide.
