# Upgrading

- [Introduction](#introduction)
- [How upgrades work](#how-upgrades-work)
- [Running an upgrade](#running-an-upgrade)
- [Adding the upgrade skill to an existing operator](#adding-the-upgrade-skill-to-an-existing-operator)
- [Rolling out the new release](#rolling-out-the-new-release)

<a name="introduction"></a>
## Introduction

> [!WARNING]
> The framework is in beta. A release before 1.0 may change an API or a default.

Your AI coding agent does the upgrade. Every release ships its own documentation inside the `github.com/capstan-operator/capstan` module, with an upgrade log for each release. Every new operator holds an `upgrading-go-operator` [Agent Skill](development.md#project-instructions-and-skills) that bumps the module, fixes your code and checks your tests.

<a name="how-upgrades-work"></a>
## How upgrades work

Two pieces work together:

- **The upgrade log, `docs/upgrade.md`.** Each release lists its breaking changes there, oldest release first. An entry says what to search for, shows the code before and after, and names each changed default. The file ships inside the module, so your agent reads the notes of the release you install and not its training data.
- **The `upgrading-go-operator` skill.** The starter holds it in `.agents/skills/upgrading-go-operator/SKILL.md`, and `AGENTS.md` lists it.

The log lists only the changes that the compiler cannot show, such as a change in a generated CRD. For the rest, the skill tells your agent to rely on the compiler, `go vet` and your tests. They show each API that changed.

Because the log is in order, you can jump over several releases in one pass. Your agent applies every section newer than your starting version, from oldest to newest.

<a name="running-an-upgrade"></a>
## Running an upgrade

Ask your coding agent:

```text
Upgrade the operator framework to the latest version.
```

You may also name a release. Following the skill, your agent will:

1. Record the version of the `github.com/capstan-operator/capstan` module you use.
2. Bump the module and run `go mod tidy`. When `go.mod` or `go.work` points at a local checkout of the framework, the agent updates that checkout and does not overwrite the path.
3. Read `docs/upgrade.md` in the installed module, when it exists.
4. Run `go build ./...`, fix each error, and update the skill examples that changed.
5. Review changed defaults against `bootstrap/app.go`, `.env.example` and your Deployment: environment keys, ports, replicas and leader election.
6. Run `capstan build --out=deploy` and read `git diff deploy`.
7. Run `gofmt`, `go vet ./...`, `go test -count=1 ./...`, `capstan build --out=deploy --check` and `go run . about`.

The agent ends with a summary. It names the versions, the files it changed and the results of the checks. Read the summary and the diff before you merge.

<a name="adding-the-upgrade-skill-to-an-existing-operator"></a>
## Adding the upgrade skill to an existing operator

An operator created before the skill existed does not hold it. Copy the folder `operator/.agents/skills/upgrading-go-operator` from the framework repository into the same path of your project. Add this line under the skills list in `AGENTS.md`:

```text
- `upgrading-go-operator`: Upgrading the `github.com/capstan-operator/capstan` module and applying its upgrade notes.
```

Commit the skill. Later upgrades then need only the short prompt above.

<a name="rolling-out-the-new-release"></a>
## Rolling out the new release

A release may add a field to a CRD or a rule to the RBAC. The new image needs them, so apply the CRDs before you roll out the image:

```shell
capstan build --out=deploy
kubectl apply --server-side -f deploy/crds
```

The guard in `build` fails when your API loses a field that the released schema had. Fix the cause. Never edit `api/<version>/schema.json` to silence it.

To learn more about the manifests, check out the [Deployment](deployment.md) guide's section on [building the manifests](deployment.md#building-the-manifests).
