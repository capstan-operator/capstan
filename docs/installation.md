# Installation

- [Introduction](#introduction)
- [Creating an operator](#creating-an-operator)
    - [Before you start](#before-you-start)
    - [New to Go?](#new-to-go)
    - [Installing the CLI](#installing-the-cli)
    - [Updating the CLI](#updating-the-cli)
    - [Creating your operator](#creating-your-operator)
    - [Adding your first resource](#adding-your-first-resource)
    - [Making it greet](#making-it-greet)
    - [Running the operator](#running-the-operator)
    - [Changing the greeting](#changing-the-greeting)
- [Running without the CLI](#running-without-the-cli)
- [Compared with other frameworks](#compared-with-other-frameworks)
- [Next steps](#next-steps)

<a name="introduction"></a>
## Introduction

Capstan is a Kubernetes operator framework for people and coding agents. It is written for people, and clear enough for agents.

An operator is a program that watches your own kinds of object and keeps the cluster in line with them. Capstan gives you that program as a Go module. You write the kinds and the reconcile functions. The framework runs the watches, the queue, the leader election, the status and the manifests.

> [!WARNING]
> The framework is in beta. A release before 1.0 may change an API or a default. Read [Upgrading](upgrading.md) before you move to a new release.

The framework builds on `controller-runtime`, `k8s.io/api` and `kstatus`, and it uses the real Kubernetes types. You do not need to know kubebuilder. Go must be installed, but you do not need to know Go well: see [New to Go?](#new-to-go). You do need a working knowledge of Kubernetes objects.

<a name="creating-an-operator"></a>
## Creating an operator

<a name="before-you-start"></a>
### Before you start

Install these tools first. Capstan does not install them for you.

| Tool | Why | macOS | Linux | Check |
| --- | --- | --- | --- | --- |
| Go | Capstan operators are Go modules. | `brew install go`, or the installer from [go.dev/dl](https://go.dev/dl) | The steps from [go.dev/doc/install](https://go.dev/doc/install) (below) | `go version` |
| Git | Go downloads modules with it. | `brew install git` | Your package manager, for example `sudo apt install git` | `git --version` |
| Docker | [kind](https://kind.sigs.k8s.io) runs the local cluster in it. | [Docker Desktop](https://docs.docker.com/desktop/), or OrbStack | [Docker Engine](https://docs.docker.com/engine/install/) | `docker version` |
| kind | It makes the local cluster for `capstan dev`. | `brew install kind` | The steps from [kind.sigs.k8s.io](https://kind.sigs.k8s.io/docs/user/quick-start/#installation) | `kind version` |

On Linux, download the archive for your system from [go.dev/dl](https://go.dev/dl), then remove any old install and unpack the new one:

```shell
sudo rm -rf /usr/local/go && sudo tar -C /usr/local -xzf go1.27.0.linux-amd64.tar.gz
export PATH=$PATH:/usr/local/go/bin
```

Put the `export` line in `$HOME/.profile` to keep it. Change the file name to the one you downloaded.

`go version` must show Go 1.27 or later.

<a name="new-to-go"></a>
### New to Go?

You do not need to know Go before you start. If you know another language, you can follow these docs. The [Tour of Go](https://go.dev/tour) teaches what Capstan uses: packages and imports, structs, functions and methods, pointers (`*`) and errors. The examples in these docs are complete, so you can copy them as they are.

<a name="installing-the-cli"></a>
### Installing the CLI

The `capstan` CLI creates new operators and runs their commands. Install it with one command:

```shell
curl -fsSL https://capstan-operator.github.io/install.sh | sh
```

The script downloads the release for your system (macOS or Linux, `amd64` or `arm64`), checks its sha256 sum and installs the binary in `~/.local/bin`. Two environment variables change this:

| Variable | Default | Effect |
| --- | --- | --- |
| `CAPSTAN_VERSION` | latest release | Pins a release tag from the [releases page](https://github.com/capstan-operator/capstan/releases). |
| `CAPSTAN_INSTALL_DIR` | `~/.local/bin` | The directory for the binary. |

On macOS or Linux with [Homebrew](https://brew.sh):

```shell
brew install --cask capstan-operator/tap/capstan
```

You can also install it with Go:

```shell
go install github.com/capstan-operator/capstan/cmd/capstan@latest
```

Run `capstan version` or `capstan --version` to check the install. Both print the installed release.

> [!NOTE]
> `OPERATOR_CLI_SOURCE` is only for developing the framework itself. When it names a folder that holds `framework/` and `operator/`, `capstan new` copies the starter from that folder and points `go.mod` at the local framework. The `replace` line holds a path on your machine, so `docker build` cannot read it and `go mod download` fails in the starter `Dockerfile`. Build the image only from a project made without `OPERATOR_CLI_SOURCE`. Leave it unset to use the latest starter and the latest release.

<a name="updating-the-cli"></a>
### Updating the CLI

`capstan new`, `capstan list` and `capstan` alone check for a newer release before they start their work. No other command checks. When there is a newer release, `capstan` prints a line on stderr, in yellow when stderr is a terminal:

```text
Update available: v0.1.8 -> v0.1.9. Run "capstan self-update".
```

In a terminal, `capstan` then asks whether to update. The default is no:

```text
▲  Update available: v0.1.8 -> v0.1.9. Run "capstan self-update".
│
◆  Update now? ───────────────────────────────────────────────────╮
│  ○ Yes / ● No                                                   │
├─────────────────────────────────────────────────────────────────╯
```

`capstan list` and `capstan` alone print the same line and ask the same question without the frame.

Answer `y` to run the same update as `capstan self-update`. After the update, `capstan list` carries on. `capstan new` stops and asks you to run `capstan new <name>` again, because the running binary is the old one. Any other answer carries on without an update.

Without a terminal, `capstan` only prints the line.

The check never slows a command. It reads a cache in your user cache folder, and it asks GitHub at most once every 24 hours, for no longer than one second. A failed check prints nothing.

Run `capstan self-update` to install the latest release:

```shell
capstan self-update
```

The command prints each step:

```text
Checking the latest release...
Latest release: v0.1.9
Downloading capstan v0.1.9
Verifying the checksum... ok
Updated capstan from v0.1.8 to v0.1.9.
```

A binary installed with `go install` updates with `go install`. A binary installed with Homebrew updates with `brew upgrade --cask capstan-operator/tap/capstan`. Any other binary downloads the archive for your system from the latest release, checks its sha256 sum and replaces itself. The folder of the binary must be writable. The command says so when the binary is already up to date.

Two environment variables switch the notice off:

| Variable | Effect |
| --- | --- |
| `CAPSTAN_NO_UPDATE_CHECK` | When set to any value, `capstan` makes no request, prints nothing and asks nothing. |
| `CI` | When set, `capstan` prints nothing and asks nothing. |

Set `NO_COLOR` to print the notice without colour.

<a name="creating-your-operator"></a>
### Creating your operator

Run `capstan new` with the name of your project:

```shell
capstan new hello-world
cd hello-world
```

The CLI checks the name and the folder first, then that `go` is on your `PATH`. If it is not, the command stops with `Go is not installed` and a link to [Before you start](#before-you-start). The name is the folder, the kind cluster name and part of the default module path and group, so it must be a DNS label: lowercase letters, digits and `-`, 63 characters at most. The folder must not exist, or it must be empty. The command refuses to run inside another capstan project, so run it from a folder outside one. In a terminal, it then asks four questions. Each question is a box on a gray rail. The box is `◆` while you answer, `▲` when the answer is invalid, and `✔` when it is done, with the answer kept inside. `Ctrl+C` shows `✘` and `Canceled.`, shows the cursor again and exits with 130. The module path and the API group show a dim placeholder until you type:

```text
◆  Go module path ────────────────────────────────────────────────╮
│  github.com/capstan-operator/hello-world                        │
├─────────────────────────────────────────────────────────────────╯
│
◆  API group ─────────────────────────────────────────────────────╮
│  hello-world.capstan-operator.github.io                         │
├─────────────────────────────────────────────────────────────────╯
```

The placeholder is a hint. An empty answer takes the default of the table below. The module path is a name for your code. It is most often the URL of its Git repository, and the default is fine to start.

| Question | Flag | Default | What it does |
| --- | --- | --- | --- |
| Go module path | `--module` | `github.com/capstan-operator/<name>` | Sets the `module` line in `go.mod` and every import of the starter module `app` in the `.go` files. |
| API group | `--group` | `<name>.capstan-operator.github.io` | Sets `Group` in `bootstrap/app.go`. It is a lowercase DNS domain with at least one dot. |
| First resource kind | `--resource` | none | Runs [`capstan make:resource`](#adding-your-first-resource) for the kind with the group. An empty answer skips it, and the box shows a dim `Skipped`. |
| Create the kind cluster | `--kind` | no | Runs `kind create cluster --name <name> --config kind.yaml --kubeconfig bin/kubeconfig`. It needs `kind` on your `PATH`. |

An invalid answer shows what is wrong and how to fix it, and asks again. A flag skips its question. A flag with an invalid value stops the command before it copies anything.

Without a terminal on standard input or output, or with `CI` set, `capstan new` never asks. It uses the flags, and the defaults for the rest: no resource and no cluster:

```shell
capstan new hello-world --module=github.com/acme/hello-world --group=hello.acme.io --resource=Greeting --kind
```

The CLI then downloads the latest starter into the new folder and requires the latest framework release. It sets the module path, `Name` and `Group`, creates the resource, runs `go mod tidy`, builds the project and creates the cluster. It prints one line for each step, with the time it took: milliseconds with one decimal under one second, else seconds with two decimals. This run made a resource and no cluster:

```text
Downloading starter  2.96s
Requiring capstan latest  11.78s
Setting the module path  4.0ms
Creating resource Greeting  2.1ms
Resolving modules  104.3ms
Building  8.43s
```

In a terminal, `capstan new` draws one gray rail down the left edge. It opens with `╭` and the banner, hangs every question and step off the rail, and closes with `╰`. A step that runs for more than a second shows a cyan spinner, then `✔`, the label and the time. The CLI closes the rail before the next steps, so each command is alone on its line with nothing before it. You can select it and paste it. The next steps leave out what the CLI already did. With the defaults, it did not create a resource or a cluster, so the list shows both:

```text
✔  Created hello-world
╰

Next steps
cd hello-world
capstan make:resource Widget --group=hello-world.capstan-operator.github.io
kind create cluster --name hello-world --config kind.yaml \
  --kubeconfig bin/kubeconfig
KUBECONFIG=bin/kubeconfig capstan dev
capstan test
```

A long command breaks before a flag, with a trailing `\`, so you can still paste it. The rail uses the 16 ANSI colors of your terminal theme. `capstan fmt`, `capstan dev` and `capstan test` draw the same rail in a terminal, and so does the update question of `capstan list`. When the output is not a terminal, or when `CI` or `NO_COLOR` is set, or `TERM` is `dumb`, there is no rail, no spinner and no color, and the next steps are plain lines:

```text
Created hello-world.

Next steps:
cd hello-world
capstan make:resource Widget --group=hello-world.capstan-operator.github.io
```

The banner shows on the rail in `capstan new` only. It does not show when `CAPSTAN_NO_BANNER` is set, or when the terminal is too narrow. Set `CAPSTAN_NO_BANNER` to any value to turn it off.

Your own packages import from the module path you chose. If the group is not one you own, change `Group` in `bootstrap/app.go`. See [Configuration](configuration.md#describing-the-operator).

```go
// bootstrap/app.go
Name:  "hello-world",
Group: "hello-world.capstan-operator.github.io",
```

The starter has no resource, but its tests pass. Run them to check your setup:

```shell
go test ./...
```

The starter also holds `.air.toml` for `capstan dev`, `AGENTS.md` and a `.agents/skills` directory for your AI coding agent. See [Development](development.md#developing-with-ai-agents).

<a name="adding-your-first-resource"></a>
### Adding your first resource

The operator you build here greets people. A `Greeting` has a name in `spec.greet`, and the operator writes `Hello <name>` in `status.message`.

`capstan make:resource` writes a kind, a reconcile function, a factory and two tests. It adds one line to `controllers/controllers.go` and one line to `Resources` in `bootstrap/app.go`:

```shell
capstan make:resource Greeting --group=hello.example.com --short=greet --version=v1alpha1 --field=greet
```

```text
created api/v1alpha1/groupversion.go
created api/v1alpha1/greeting.go
created controllers/greeting/reconcile.go
created controllers/greeting/reconcile_test.go
created tests/factory/greeting.go
created tests/feature/greeting_test.go
updated controllers/controllers.go
updated bootstrap/app.go
Next: run capstan build
```

`--field` names the spec field. The reconcile copies it into `status.message`, sets `Ready`, and `kubectl get` shows the message in a column. It applies no object, so it pulls no image. You run this command once for each kind. See [Resources](resources.md) and [Reconciling](reconciling.md).

<a name="making-it-greet"></a>
### Making it greet

Open `controllers/greeting/reconcile.go`. The reconcile copies the spec field as it is. Make it write a greeting:

```go
// controllers/greeting/reconcile.go
func Reconcile(r *operator.Request, greeting *v1alpha1.Greeting) *operator.Result {
	greeting.Status.Message = "Hello " + greeting.Spec.Greet

	return operator.Apply().Ready("Reconciled", "the message is in the status")
}
```

`r` is the request: it reads the cluster for you. `greeting` is a pointer (`*`) to the object being reconciled, so the function reads it and sets its status. The framework writes the status back. The function returns a result that says what the framework must do next.

The reconcile changes the status in memory. The framework writes it when it differs from what it read. `operator.Apply()` with no objects applies nothing, and `Ready` says the greeting is done.

The tests still expect the old message. The factory gives `spec.greet` the value `world`, so change what they expect:

```go
// controllers/greeting/reconcile_test.go
if subject.Status.Message != "Hello world" || ready == nil || ready.Status != "True" {
	t.Errorf("Status.Message = %q, Readiness() = %+v, want Hello world and ready", subject.Status.Message, ready)
}
```

```go
// tests/feature/greeting_test.go
return o.Status.Message == "Hello world"
```

```shell
go test ./...
```

<a name="running-the-operator"></a>
### Running the operator

`capstan dev` installs your CRDs in a cluster and runs the operator against it. It rebuilds when you save a Go file. It does not make a cluster. The starter holds a `kind.yaml` for that:

```shell
kind create cluster --name hello-world --config kind.yaml --kubeconfig bin/kubeconfig
KUBECONFIG=bin/kubeconfig capstan dev
```

Open a second terminal and apply a greeting. `capstan apply` checks the fields against the schema, applies the object and waits for `Ready`. See [Trying Your Operator](trying.md):

```shell
KUBECONFIG=bin/kubeconfig capstan apply Greeting jing --set greet="Jing Yang"
```

```text
✔  Applied Greeting default/jing  18ms
│
✔  Ready  257ms
```

```shell
kubectl --kubeconfig bin/kubeconfig get greetings
```

```text
NAME   READY   MESSAGE           AGE
jing   True    Hello Jing Yang   4s
```

`kubectl describe` shows the status that the framework wrote:

```shell
kubectl --kubeconfig bin/kubeconfig describe greeting jing
```

```text
Spec:
  Greet:  Jing Yang
Status:
  Conditions:
    Last Transition Time:  2026-12-13T19:35:41Z
    Message:               the message is in the status
    Observed Generation:   1
    Reason:                Reconciled
    Status:                True
    Type:                  Ready
  Message:                 Hello Jing Yang
  Observed Generation:     1
```

<a name="changing-the-greeting"></a>
### Changing the greeting

Change `greet`. The operator runs again and updates the message:

```shell
KUBECONFIG=bin/kubeconfig capstan apply Greeting jing --set greet="Ada Lovelace"
kubectl --kubeconfig bin/kubeconfig get greetings
```

```text
NAME   READY   MESSAGE              AGE
jing   True    Hello Ada Lovelace   7s
```

Ask the operator why an object is in its state with `capstan explain`:

```shell
KUBECONFIG=bin/kubeconfig capstan explain greeting/jing
```

```text
source: the local operator of the dev command, on localhost:57272
Greeting default/jing                        Ready=True  Reconciled  (9s ago)
  generation 2, observed 2, last reconcile 4s ago, took 11ms, next on the next change
Ready
  Reconciled: the message is in the status, set by the handler (kstatus said Ready)
Errors
  none in the last 2 reconciles
```

Press Ctrl-C to stop the operator. The cluster stays. Delete it with `kind delete cluster --name hello-world`. See [Development](development.md#running-your-operator-locally).

<a name="running-without-the-cli"></a>
## Running without the CLI

The CLI only forwards a command to your own binary. When it is not installed, call the binary through Go. Run this from the project folder:

```shell
go run . about
```

Every `capstan <command>` in these pages works as `go run . <command>`. The commands `new`, `dev`, `fmt`, `test`, `version`, `self-update`, `list`, `completion` and `help` are the exception. They belong to the CLI.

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
