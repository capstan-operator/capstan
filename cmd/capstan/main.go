package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 || args[0] != "self-update" {
		checkForUpdate(os.Stderr)
	}
	os.Exit(run(args))
}

type exitStatus struct {
	code int
	err  error
}

func (e *exitStatus) Error() string { return e.err.Error() }

func (e *exitStatus) Unwrap() error { return e.err }

func stdio() *console.Console { return console.New(os.Stdin, os.Stdout, os.Stderr) }

func fail(err error) {
	diag.Render(os.Stderr, err, diag.Color(os.Stderr))
}

func run(args []string) int {
	var code int
	root := newRoot(&code)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		if exit, ok := errors.AsType[*exitStatus](err); ok {
			fail(exit.err)
			return exit.code
		}
		fail(err)
		return 1
	}

	return code
}

func execute(cmd *cobra.Command, args []string) error {
	root := &cobra.Command{Use: "capstan", SilenceErrors: true, SilenceUsage: true}
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return diag.Usage(err.Error(), usageOf(cmd))
	})
	root.AddCommand(cmd)
	root.SetArgs(append([]string{cmd.Name()}, args...))

	return root.Execute()
}

func newRoot(code *int) *cobra.Command {
	root := &cobra.Command{
		Use:                "capstan",
		Short:              "Capstan CLI",
		Long:               projectHelp,
		SilenceErrors:      true,
		SilenceUsage:       true,
		DisableFlagParsing: true,
		Args:               cobra.ArbitraryArgs,
	}
	root.SetOut(os.Stdout)
	root.SetErr(os.Stderr)
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return diag.Usage(err.Error(), usageOf(cmd))
	})
	root.RunE = func(cmd *cobra.Command, args []string) error {
		*code = dispatch(cmd, args)

		return nil
	}
	root.AddCommand(
		&cobra.Command{
			Use:   "new <name>",
			Short: "Create a new operator project",
			Args:  cobra.ArbitraryArgs,
			Run:   func(_ *cobra.Command, args []string) { *code = newProject(args) },
		},
		devCommand(code),
		&cobra.Command{
			Use:   "self-update",
			Short: "Update capstan to the latest release",
			Args:  cobra.ArbitraryArgs,
			Run:   func(_ *cobra.Command, args []string) { *code = selfUpdate(args) },
		},
		&cobra.Command{
			Use:   "version",
			Short: "Print the CLI version",
			Args:  cobra.ArbitraryArgs,
			Run:   func(*cobra.Command, []string) { *code = printVersion() },
		},
		&cobra.Command{
			Use:   "list",
			Short: "List the commands of the CLI and of the project",
			Args:  cobra.ArbitraryArgs,
			Run:   func(cmd *cobra.Command, _ []string) { *code = list(cmd.Root()) },
		},
	)

	return root
}

func devCommand(code *int) *cobra.Command {
	var opts devOptions

	return newDevCommand(&opts, func() { *code = runDevCommand(opts) })
}

func dispatch(root *cobra.Command, args []string) int {
	switch {
	case len(args) == 0:
		return list(root)
	case args[0] == "-h" || args[0] == "--help":
		root.Help()
		return 0
	case args[0] == "--version":
		return printVersion()
	case args[0] == "--":
		return forward(args[1:])
	}

	return forward(args)
}

func usageOf(cmd *cobra.Command) string {
	return cmd.UseLine()
}

func list(root *cobra.Command) int {
	if _, err := findRoot(); err != nil {
		root.Help()
		stdio().Line("\nThe commands of your project, including your own, appear when you run capstan inside a project.")
		return 0
	}
	long := root.Long
	root.Long = ""
	root.Help()
	root.Long = long
	stdio().NewLine()

	return forward(nil)
}

var projectHelp = strings.TrimSpace(fmt.Sprintf(`
Run a command of the current project with "capstan <command> ...".

Project commands:
%s
Every command other than "new", "dev", "self-update", "version" and "completion" goes to the project's own binary.
Run "capstan about" inside a project for its details.`, projectCommands))

const projectCommands = `  about                   Show the operator name, group and kinds
  make:resource <Kind>    Add a resource, its reconcile, factory and tests
  make:settings <Name>    Add settings an admin edits live
  make:version <v> <Kind> Add an API version of a resource
  build                   Write the CRDs, RBAC and webhook manifests
  migrate                 Rewrite stored objects after a new version
  run                     Run the operator
  explain [<kind>/<name>] Say why an object is in its state
  install                 Apply the CRDs to the current cluster
  schedule:list           List the scheduled tasks and their next run
`
