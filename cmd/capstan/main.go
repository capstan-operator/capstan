package main

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/internal/terminal"
	"github.com/capstan-operator/capstan/internal/ui"
)

func main() {
	os.Exit(run(os.Args[1:]))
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
	root := newRoot(&code, args)
	if completesProjectCommand(root, args) {
		return forward(args)
	}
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

func completesProjectCommand(root *cobra.Command, args []string) bool {
	if len(args) < 2 || args[0] != cobra.ShellCompRequestCmd && args[0] != cobra.ShellCompNoDescRequestCmd {
		return false
	}
	if _, err := findRoot(); err != nil {
		return false
	}
	cmd, _, err := root.Find([]string{args[1]})

	return err == nil && cmd.GroupID == projectGroup
}

func execute(cmd *cobra.Command, args []string) error {
	root := &cobra.Command{Use: "capstan", SilenceErrors: true, SilenceUsage: true}
	root.SetFlagErrorFunc(usageFlagError)
	root.AddCommand(cmd)
	root.SetArgs(append([]string{cmd.Name()}, args...))

	return root.Execute()
}

const projectHelp = `Run a command of the current project with "capstan <command> ...".
Commands that the project adds appear when you run "capstan list" inside a project.`

const (
	cliGroup     = "cli"
	projectGroup = "project"
)

func newRoot(code *int, raw []string) *cobra.Command {
	root := &cobra.Command{
		Use:                        "capstan",
		Short:                      "Build Kubernetes operators in Go",
		Long:                       projectHelp,
		SilenceErrors:              true,
		SilenceUsage:               true,
		DisableFlagParsing:         true,
		SuggestionsMinimumDistance: 2,
		Args:                       cobra.ArbitraryArgs,
	}
	root.SetOut(os.Stdout)
	root.SetErr(os.Stderr)
	root.SetFlagErrorFunc(usageFlagError)
	root.RunE = func(cmd *cobra.Command, args []string) error {
		*code = dispatch(cmd, args)

		return nil
	}
	root.AddGroup(&cobra.Group{ID: cliGroup, Title: "CLI commands:"}, &cobra.Group{ID: projectGroup, Title: "Project commands:"})
	for _, cmd := range operator.BuiltinCommands(context.Background(), stdio()) {
		root.AddCommand(forwarded(cmd, raw, code))
	}
	root.AddCommand(
		newCommand(code),
		devCommand(code),
		fmtCommand(code),
		testCommand(code),
		vetCommand(code),
		&cobra.Command{
			GroupID: cliGroup,
			Use:     "self-update",
			Short:   "Update capstan to the latest release",
			Args:    usageArgs(cobra.NoArgs),
			Run:     func(*cobra.Command, []string) { *code = selfUpdate() },
		},
		&cobra.Command{
			GroupID: cliGroup,
			Use:     "version",
			Short:   "Print the version",
			Args:    usageArgs(cobra.NoArgs),
			Run:     func(*cobra.Command, []string) { *code = printVersion() },
		},
		&cobra.Command{
			GroupID: cliGroup,
			Use:     "list",
			Short:   "List the commands",
			Args:    usageArgs(cobra.NoArgs),
			Run:     func(cmd *cobra.Command, _ []string) { *code = list(cmd.Root()) },
		},
	)
	describeDefaults(root)

	return root
}

func describeDefaults(root *cobra.Command) {
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	for _, cmd := range root.Commands() {
		switch cmd.Name() {
		case "help":
			cmd.Short = "Show the help of a command"
		case "completion":
			cmd.Short = "Generate the shell completion script"
		}
	}
}

func devCommand(code *int) *cobra.Command {
	var opts devOptions
	cmd := newDevCommand(&opts, func() { *code = runDevCommand(opts) })
	cmd.GroupID = cliGroup

	return cmd
}

func forwarded(cmd *cobra.Command, raw []string, code *int) *cobra.Command {
	cmd.GroupID = projectGroup
	cmd.Args = cobra.ArbitraryArgs
	cmd.FParseErrWhitelist.UnknownFlags = true
	cmd.PreRun, cmd.PreRunE, cmd.PersistentPreRun, cmd.PersistentPreRunE = nil, nil, nil, nil
	cmd.RunE = nil
	cmd.Run = func(*cobra.Command, []string) { *code = forward(raw) }
	help := cmd.HelpFunc()
	cmd.SetHelpFunc(func(c *cobra.Command, args []string) {
		if _, err := findRoot(); err == nil {
			*code = forward(raw)
			return
		}
		help(c, args)
	})

	return cmd
}

func dispatch(root *cobra.Command, args []string) int {
	switch {
	case len(args) == 0:
		return list(root)
	case args[0] == "-h" || args[0] == "--help":
		_ = root.Help()
		return 0
	case args[0] == "--version":
		return printVersion()
	case args[0] == "--":
		return forward(args[1:])
	}

	if _, err := findRoot(); err != nil {
		if suggestions := cliSuggestions(root, args[0]); len(suggestions) > 0 {
			fail(diag.UnknownCommand(args[0], suggestions))
			return 1
		}
	}

	return forward(args)
}

func cliSuggestions(root *cobra.Command, word string) []string {
	var found []string
	for _, name := range root.SuggestionsFor(word) {
		if cmd, _, err := root.Find([]string{name}); err == nil && cmd.GroupID == cliGroup && name != word {
			found = append(found, name)
		}
	}

	return found
}

func usageFlagError(cmd *cobra.Command, err error) error {
	return usageExit(diag.Usage(err.Error(), usageOf(cmd)))
}

func usageArgs(check cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := check(cmd, args); err != nil {
			return usageExit(diag.Usage(err.Error(), usageOf(cmd)))
		}

		return nil
	}
}

func usageExactArgs(count int, message string) cobra.PositionalArgs {
	return usageArgs(func(cmd *cobra.Command, args []string) error {
		if cobra.ExactArgs(count)(cmd, args) != nil {
			return errors.New(message)
		}

		return nil
	})
}

func usageExit(err error) error {
	if err == nil {
		return nil
	}

	return &exitStatus{code: 2, err: err}
}

func usageOf(cmd *cobra.Command) string {
	return cmd.UseLine()
}

func list(root *cobra.Command) int {
	c := stdio()
	offerUpdate(c, interactiveTerminal(), updateNow)
	printTitle(c)
	ui.Commands(c, "Commands:", cliRows(root))
	if _, err := findRoot(); err != nil {
		c.Line("\nThe commands of your project, including your own, appear when you run capstan inside a project.")
		return 0
	}
	c.NewLine()

	return forward(nil)
}

func cliRows(root *cobra.Command) [][]string {
	var rows [][]string
	for _, cmd := range root.Commands() {
		if cmd.GroupID == cliGroup {
			rows = append(rows, []string{signature(cmd), cmd.Short})
		}
	}

	return rows
}

func signature(cmd *cobra.Command) string {
	use, _, _ := strings.Cut(cmd.Use, " [")

	return use
}

func printTitle(c *console.Console) {
	colors := terminal.Detect(c.Stdout()) != terminal.Plain
	version := installedVersion()
	if version == "" {
		version = "dev"
	}
	c.Linef("Capstan CLI %s\n", ui.Dim.Paint(version, colors))
	c.Linef("%s %s %s %s\n", ui.Bold("Usage:", colors), ui.Accent.Paint("capstan", colors), ui.Dim.Paint("<COMMAND>", colors), ui.Dim.Paint("[ARGS]...", colors))
}
