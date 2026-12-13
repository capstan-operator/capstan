# Installation

- [Introduction](#introduction)
- [Creating an operator](#creating-an-operator)
    - [Installing the CLI](#installing-the-cli)
    - [Updating the CLI](#updating-the-cli)
    - [Creating your operator](#creating-your-operator)
    - [Adding your first resource](#adding-your-first-resource)
    - [Running the operator](#running-the-operator)
- [Running without the CLI](#running-without-the-cli)
- [Compared with other frameworks](#compared-with-other-frameworks)
- [Next steps](#next-steps)

<a name="introduction"></a>
## Introduction

Capstan is a Kubernetes operator framework for people and coding agents. It is written for people, and clear enough for agents.

An operator is a program that watches your own kinds of object and keeps the cluster in line with them. Capstan gives you that program as a Go module. You write the kinds and the reconcile functions. The framework runs the watches, the queue, the leader election, the status and the manifests.

> [!WARNING]
> The framework is in beta. A release before 1.0 may change an API or a default. Read [Upgrading](upgrading.md) before you move to a new release.

The framework builds on `controller-runtime`, `k8s.io/api` and `kstatus`, and it uses the real Kubernetes types. You do not need to know kubebuilder. You do need Go and a working knowledge of Kubernetes objects.

<a name="creating-an-operator"></a>
## Creating an operator

Before you start, install Go 1.27 or later, Git and Docker. Run `go version` to check your Go release. Docker is for [kind](https://kind.sigs.k8s.io), which makes a local cluster for `capstan dev`. Install `kind` too, for example with `brew install kind`.

<a name="installing-the-cli"></a>
### Installing the CLI

The `capstan` CLI creates new operators and runs their commands. Install it with one command:

```shell
curl -fsSL https://capstan-operator.github.io/install.sh | sh
```

The script downloads the release for your system (macOS or Linux, `amd64` or `arm64`), checks its sha256 sum and installs the binary in `~/.local/bin`. Two environment variables change this:

| Variable | Default | Effect |
| --- | --- | --- |
| `CAPSTAN_VERSION` | latest release | Pins a release, for example `v0.1.0`. |
| `CAPSTAN_INSTALL_DIR` | `~/.local/bin` | The directory for the binary. |

```shell
curl -fsSL https://capstan-operator.github.io/install.sh | CAPSTAN_VERSION=v0.1.0 sh
```

You can also install it with Go:

```shell
go install github.com/capstan-operator/capstan/cmd/capstan@latest
```

Run `capstan --help` to check the install.

> [!NOTE]
> `OPERATOR_CLI_SOURCE` is only for developing the framework itself. When it names a folder that holds `framework/` and `operator/`, `capstan new` copies the starter from that folder and points `go.mod` at the local framework. Leave it unset to use the latest starter and the latest release.

<a name="updating-the-cli"></a>
### Updating the CLI

Once a day, `capstan` checks for a newer release. When there is one, it prints a line on stderr, in yellow when stderr is a terminal:

```text
Update available: v0.1.0 -> v0.2.0. Run "capstan self-update".
```

The check never slows a command. It reads a cache in your user cache folder, and it asks GitHub at most once every 24 hours, for no longer than one second. A failed check prints nothing.

Run `capstan self-update` to install the latest release:

```shell
capstan self-update
```

A binary installed with `go install` updates with `go install`. Any other binary downloads the archive for your system from the latest release, checks its sha256 sum and replaces itself. The folder of the binary must be writable. The command says so when the binary is already up to date.

Two environment variables switch the notice off:

| Variable | Effect |
| --- | --- |
| `CAPSTAN_NO_UPDATE_CHECK` | When set, `capstan` never checks for a release. |
| `CI` | When set, `capstan` never checks for a release. |

Set `NO_COLOR` to print the notice without colour.

<a name="creating-your-operator"></a>
### Creating your operator

Run `capstan new` with the name of your project:

```shell
capstan new website-operator
cd website-operator
```

The CLI downloads the latest starter into the new folder and requires the latest framework release. It then runs `go mod tidy` and builds the project, and prints one line for each step. The folder must not exist, or it must be empty.

The starter module is named `app`, so imports of your own packages start with `app/`. Set `Name` and `Group` in `bootstrap/app.go` to your own values. See [Configuration](configuration.md#describing-the-operator).

The starter has no resource, but its tests pass. Run them to check your setup:

```shell
go test ./...
```

The starter also holds `AGENTS.md` and a `.agents/skills` directory for your AI coding agent. See [Development](development.md#developing-with-ai-agents).

<a name="adding-your-first-resource"></a>
### Adding your first resource

`capstan make:resource` writes a kind, a reconcile function, a factory and two tests. It adds one line to `controllers/controllers.go`:

```shell
capstan make:resource Website --group=web.acme.io --short=site
go test ./...
```

You run this command once for each kind. Then you edit the spec and the reconcile. See [Resources](resources.md) and [Reconciling](reconciling.md).

<a name="running-the-operator"></a>
### Running the operator

`capstan dev` installs your CRDs in a cluster and runs the operator against it. It rebuilds when you save a Go file. It does not make a cluster. The starter holds a `kind.yaml` for that:

```shell
kind create cluster --name website-operator --config kind.yaml --kubeconfig bin/kubeconfig
KUBECONFIG=bin/kubeconfig capstan dev
```

Open a second terminal and apply an object:

```shell
kubectl --kubeconfig bin/kubeconfig apply -f - <<'YAML'
apiVersion: web.acme.io/v1
kind: Website
metadata:
  name: docs
spec:
  replicas: 1
YAML
```

Press Ctrl-C to stop the operator. The cluster stays. See [Development](development.md#running-your-operator-locally).

<a name="running-without-the-cli"></a>
## Running without the CLI

The CLI only forwards a command to your own binary. When it is not installed, call the binary through Go. Run this from the project folder:

```shell
go run . about
```

Every `capstan <command>` in these pages works as `go run . <command>`. The commands `new`, `dev` and `self-update` are the exception. They belong to the CLI.

<a name="compared-with-other-frameworks"></a>
## Compared with other frameworks

Capstan uses `controller-runtime` and real Kubernetes types, like kubebuilder and the Go mode of Operator SDK. Instead of comment markers and generated deepcopy code, Capstan derives the schema from Go `Rules()` checked by the compiler. Your reconcile returns the desired objects, and Capstan applies them with server-side apply, sets owner references, and prunes. It also computes `Ready` with `kstatus`, tracks declared reads, rotates its own webhook certificates, and compiles CEL rules in `go test`.

Other tools fit different models and languages:

| Framework | Language or model | Compared with Capstan |
|---|---|---|
| kubebuilder, Operator SDK | Go (and Ansible or Helm in Operator SDK) | Uses `controller-runtime` with comment markers and `controller-gen` in Go; Capstan uses `Rules()` and returned desired state |
| Kopf | Python | Handler functions with decorators; Capstan targets Go teams |
| kube-rs | Rust | Derives schemas from Rust structs; Capstan targets Go teams |
| Java Operator SDK | Java | Reconcilers and dependent resources, close to returning desired objects; Capstan targets Go teams |
| KubeOps | C# (.NET) | Derives schemas from C# classes and attributes; Capstan targets Go teams |
| metacontroller | Any language via webhook | Returns desired children over JSON webhooks; Capstan runs typed Go in-process with API server tests |
| shell-operator | Shell, Python scripts | Event-driven scripts; Capstan gives typed Go objects, desired state, computed status, and tests |
| kro | No code (`ResourceGraphDefinition`) | Creates a CRD and controller without code; better when an API only groups existing resources |
| Crossplane | No-code compositions (functions optional) | Composes managed resources; better when an API only groups existing resources |
| multicluster-runtime | Go (`controller-runtime`) | Runs the same reconcile per cluster; Capstan applies from one hub subject to member clusters with combined `Ready` |

Choose kro or Crossplane when your API only groups existing resources without custom code. Choose Kopf, kube-rs, Java Operator SDK, or KubeOps when your team works in those languages. Capstan fits Go operators that call outside APIs, run pod commands, read pod logs, or compute status across objects.

Capstan has no stable release yet. All the frameworks above have years of releases and users.

<a name="next-steps"></a>
## Next steps

Read [Development](development.md) for the daily loop, and [Directory Structure](structure.md) for where each file goes. When you are ready to ship, read [Deployment](deployment.md).
