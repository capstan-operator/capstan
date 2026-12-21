# Console

- [Introduction](#introduction)
- [Writing commands](#writing-commands)
    - [Arguments and options](#arguments-and-options)
    - [Exit status](#exit-status)
- [Registering commands](#registering-commands)
- [Writing output](#writing-output)
- [Asking questions](#asking-questions)
- [Scheduling tasks](#scheduling-tasks)
- [Available commands](#available-commands)
- [Testing commands](#testing-commands)

<a name="introduction"></a>
## Introduction

Some jobs do not belong in a reconcile. You may want to list the members of a team, check a connection before a deploy, or report over-quota teams every week. Console commands do these jobs from the binary of your operator, with the same [services](services.md) and settings as the controllers.

Run a command with the `capstan` command in your project. It builds your operator, then runs the command you name. With no name, or with `list`, it prints a title, the usage and the commands of the CLI as a name column and a description column, then the project commands under their own heading, including your own. Outside a project, it prints only the commands of the CLI and says that project commands appear inside a project:

```text
Capstan CLI v0.1.10

Usage: capstan <COMMAND> [ARGS]...

Commands:
  dev          Run the operator against a cluster
  new <name>   Create a project
  self-update  Update capstan to the latest release
```

`capstan --help` prints the usage of the CLI, and `capstan <command> --help` prints the flags and examples of one command:

```shell
capstan
capstan list
capstan about
capstan build --out=deploy
```

The CLI forwards the name and the arguments to your own binary, so the binary takes the same ones. The image of the starter runs `run` as its entry point.

Every command receives a context that carries your application. `services.From(ctx)` returns your own services, and `date.Now(ctx)` reads the [clock](time.md). A command has no subject and no request, so it does not read objects from the cache.

<a name="writing-commands"></a>
## Writing commands

A command is a type with three methods. `Name` is what you type, `Description` is what the list shows, and `Run` does the work. This command lists the members of a team in the company directory of the [team-operator example](https://github.com/capstan-operator/examples/tree/0.x/team-operator):

```go
// commands/team_members.go
package commands

import (
	"context"
	"flag"

	"github.com/capstan-operator/capstan/console"

	"team-operator/services"
)

type TeamMembers struct{}

func (TeamMembers) Name() string        { return "team:members" }
func (TeamMembers) Description() string { return "List the members of a team in the directory" }

func (TeamMembers) Run(ctx context.Context, c *console.Console) error {
	flags := flag.NewFlagSet("team:members", flag.ContinueOnError)
	team := flags.String("team", "", "Team to list")
	limit := flags.Int("limit", 100, "Members to list")
	if err := flags.Parse(c.Args); err != nil {
		return err
	}

	members, err := services.From(ctx).Members(ctx, *team)
	if err != nil {
		return err
	}
	if len(members) > *limit {
		members = members[:*limit]
	}

	c.Linef("%s: %d members", *team, len(members))

	return nil
}
```

Then run it:

```shell
capstan team:members --team=alpha
```

```text
alpha: 2 members
```

`make:command` does not exist yet, so you write the file by hand. Keep one command in each file of the `commands` package.

<a name="arguments-and-options"></a>
### Arguments and options

The framework does not parse the command line for you. It puts everything after the command name in `c.Args`. Use a `flag.FlagSet` for options, as the example does. After `flags.Parse`, `flags.Args()` holds the values that are not options.

Build the flag set inside `Run`, not in a field. Then each run starts from the defaults you declared.

<a name="exit-status"></a>
### Exit status

A command that returns `nil` exits with status 0. A command that returns an error prints it and exits with status 1.

To choose the status, return `console.Exit`. It prints nothing, so write your message first:

```go
// commands/team_members.go
if *team == "" {
	c.Error("--team is required")

	return console.Exit(2)
}
```

<a name="registering-commands"></a>
## Registering commands

Add each command to `commands.All`. It is the list that `bootstrap/app.go` passes to the operator:

```go
// commands/commands.go
package commands

import "github.com/capstan-operator/capstan"

var All = []operator.Command{
	TeamMembers{},
}
```

The built-in commands need no entry. Ten commands belong to the `capstan` CLI and not to your binary: `capstan new`, `capstan dev`, `capstan fmt`, `capstan test`, `capstan vet`, `capstan self-update`, `capstan version`, `capstan list`, `capstan completion` and `capstan help`. To run a command of your project that has one of these names, write `capstan -- <command>`.

`capstan completion bash`, `zsh` or `fish` prints the completion script of the CLI for that shell. It completes the commands of the CLI, not the commands of your project.

Every command of the CLI and every built-in command takes `--help`, and prints its flags. Your own commands receive `--help` like any other argument.

<a name="writing-output"></a>
## Writing output

`c.Line` and `c.Linef` write a result to standard output. `c.Table` writes rows under headers. Use these for what a script may read:

```go
// commands/team_members.go
c.Table([]string{"Member", "Joined"}, [][]string{
	{"ada@acme.io", "2026-09-01"},
	{"grace@acme.io", "2026-10-12"},
})
```

The status helpers write to standard error, so a script that pipes standard output gets only the result. Each has a form that takes a format, such as `c.Successf`:

| Call | Use |
|---|---|
| `c.Info` | A step in progress |
| `c.Success` | A step that finished |
| `c.Warn` | A problem that does not stop the command |
| `c.Error` | A problem that does |

`c.Markup` writes styled text, with tags such as `<fg=red>`. Pass dynamic text through `console.Escape` first.

<a name="asking-questions"></a>
## Asking questions

`c.Confirm` asks a yes or no question. `c.Ask` and `c.Secret` read a line, and `c.Choice` picks one value from a list:

```go
// commands/team_members.go
proceed, err := c.Confirm(ctx, "Read the members of "+*team+" from the directory?", false)
if err != nil {
	return err
}
```

A prompt needs a terminal. Without one, it uses its default answer, or it returns an error when it has none. A command that runs in a pipeline must not depend on an answer.

<a name="scheduling-tasks"></a>
## Scheduling tasks

A task is a function that runs on a timer inside the operator. List the tasks in `commands/schedule.go`. `bootstrap/app.go` passes the function to the operator as `Schedule`:

```go
// commands/schedule.go
package commands

import (
	"context"

	"github.com/capstan-operator/capstan/schedule"

	"team-operator/services"
)

func Schedule(ctx context.Context, s *schedule.Schedule) {
	s.Call("report-over-quota", reportOverQuota).Cron("0 7 * * 1").WithoutOverlapping()
}

func reportOverQuota(ctx context.Context) error {
	return services.From(ctx).ReportOverQuota(ctx)
}
```

The expression is in UTC. The framework runs due tasks at each minute, and only on the leader replica, so two replicas never run the same task. `WithoutOverlapping` skips a run while the last one is still going. Task names must be unique, and a bad expression stops the operator at start. See [services in commands and tasks](services.md#in-commands-and-scheduled-tasks).

Besides `Cron`, a task has helpers such as `EveryFiveMinutes`, `Hourly`, `DailyAt` and `Weekdays`. `Between`, `When` and `Skip` limit when it runs. `capstan schedule:list` shows each task with its next run, and `yes` under `Without overlap` for a task that skips a run while the last one is going:

```shell
capstan schedule:list
```

<a name="available-commands"></a>
## Available commands

| Command | What it does |
|---|---|
| `about` | Shows the name, the group, the ports, the framework version and the kinds |
| `build` | Writes the CRDs, the RBAC, the Deployment and the webhook configurations to `deploy/`, and checks for [breaking changes](versions.md#catching-breaking-changes) |
| `explain` | Says [why an object](debugging.md#explaining-an-object) is in its state |
| `install` | Applies the CRDs to the cluster in your kubeconfig |
| `make:resource` | Writes a [resource](resources.md) with its controller, factory and test |
| `make:settings` | Writes a [settings kind](settings.md) |
| `make:version` | [Adds a version](versions.md#adding-a-version) of a kind |
| `migrate` | [Rewrites stored objects](versions.md#rewriting-stored-objects) in the stored version |
| `run` | Runs the controllers until the process stops |
| `schedule:list` | Lists the scheduled tasks and their next run |

`install` takes these flags:

| Flag | Use |
|---|---|
| `--print` | Writes the manifests to standard output and applies nothing |
| `--webhook-url` | Points the webhooks at this URL in place of the Service, for an operator that runs outside the cluster |
| `--webhook-cert-dir` | The folder of the certificate that the process behind `--webhook-url` serves |
| `--remove-webhooks` | Deletes the webhook configurations and points the CRDs back at the Service |
| `--has-webhooks` | Prints `true` or `false` for whether the operator has webhooks |

`explain` takes a kind and a name, and these flags:

| Flag | Use |
|---|---|
| `-n`, `--namespace` | The namespace of the object |
| `-o`, `--output` | `text` or `json` |
| `--pod` | The operator pod to ask |
| `--operator-namespace` | The namespace of the operator pods |
| `--debug-port` | The debug port of the operator |
| `--kubeconfig`, `--context` | The cluster to use |

See [Debugging](debugging.md) for what each flag does.

<a name="testing-commands"></a>
## Testing commands

`cluster.Operator().Command` runs a command in the test application and captures its output and status:

```go
// tests/feature/team_members_test.go
package feature_test

import (
	"strings"
	"testing"

	"github.com/capstan-operator/capstan/httpclienttest"
	"github.com/capstan-operator/capstan/operatortest"

	"team-operator/tests"
)

func TestTheTeamMembersCommandCountsTheMembersOfTheTeam(t *testing.T) {
	client, fake := operatortest.HTTP(t)
	fake.Respond("directory.acme.io/*", httpclienttest.JSON([]string{"ada@acme.io", "grace@acme.io"}))
	cluster := tests.New(t, operatortest.Env(map[string]string{"DIRECTORY_URL": "https://directory.acme.io"}), operatortest.WithHTTP(client))

	out := cluster.Operator().Command("team:members", "--team=alpha").AssertSuccess()

	if !strings.Contains(out.Stdout, "alpha: 2 members") {
		t.Errorf("out.Stdout = %q, want it to contain %q", out.Stdout, "alpha: 2 members")
	}
}

func TestTheTeamMembersCommandExitsWithStatus2WithoutATeam(t *testing.T) {
	cluster := tests.New(t)

	if got := cluster.Operator().Command("team:members").Code; got != 2 {
		t.Errorf("Command(%q).Code = %d, want 2", "team:members", got)
	}
}
```

The result has `Code`, `Stdout` and `Stderr`. `AssertSuccess` fails the test unless the status is 0. `AssertRow` checks a row of a table that the command wrote to standard output:

```go
// tests/feature/about_test.go
cluster.Operator().Command("about").AssertSuccess().AssertRow("Name", "team-operator")
```

To learn more, check out the testing guide's section on [testing the whole operator](testing.md#testing-the-whole-operator).
