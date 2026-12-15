package operator

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
)

type builtin interface {
	Command
	command(ctx context.Context, c *console.Console) *cobra.Command
}

func newRoot(ctx context.Context, c *console.Console, commands []Command) *cobra.Command {
	root := &cobra.Command{
		Use:           "capstan",
		Short:         "Operator commands",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return diag.UnknownCommand(args[0], cmd.SuggestionsFor(args[0]))
			}

			return nil
		},
		RunE: func(*cobra.Command, []string) error {
			listCommands(c, commands)

			return nil
		},
	}
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetOut(c.Stdout())
	root.SetErr(c.Stderr())
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return diag.Usage(err.Error(), usageOf(cmd))
	})
	if _, named := find(commands, "list"); !named {
		root.AddCommand(&cobra.Command{
			Use:   "list",
			Short: "List the commands",
			Args:  noArgs,
			RunE: func(*cobra.Command, []string) error {
				listCommands(c, commands)

				return nil
			},
		})
	}
	for _, cmd := range commands {
		root.AddCommand(cobraOf(ctx, c, cmd))
	}
	root.InitDefaultHelpCmd()
	for _, cmd := range root.Commands() {
		if cmd.Name() == "help" {
			cmd.Short = "Show the help of a command"
		}
	}

	return root
}

func cobraOf(ctx context.Context, c *console.Console, cmd Command) *cobra.Command {
	if b, ok := cmd.(builtin); ok {
		return b.command(ctx, c)
	}

	return &cobra.Command{
		Use:                cmd.Name(),
		Short:              cmd.Description(),
		DisableFlagParsing: true,
		Args:               cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			c.Args = args

			return cmd.Run(ctx, c)
		},
	}
}

func runBuiltin(ctx context.Context, c *console.Console, b builtin) error {
	root := newRoot(ctx, c, nil)
	root.AddCommand(b.command(ctx, c))
	root.SetArgs(append([]string{b.Name()}, c.Args...))

	return root.ExecuteContext(ctx)
}

func parseOnly(cmd *cobra.Command, args []string) error {
	cmd.RunE = func(*cobra.Command, []string) error { return nil }

	return executeUnder(cmd, args)
}

func executeUnder(cmd *cobra.Command, args []string) error {
	root := &cobra.Command{Use: "app", SilenceErrors: true, SilenceUsage: true}
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return diag.Usage(err.Error(), usageOf(cmd))
	})
	root.AddCommand(cmd)
	root.SetArgs(append([]string{cmd.Name()}, args...))

	return root.Execute()
}

func usageOf(cmd *cobra.Command) string {
	line := cmd.UseLine()
	if cmd.HasParent() {
		line = strings.TrimPrefix(line, cmd.Root().Name()+" ")
	}

	return line
}

func noArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return diag.Usage(fmt.Sprintf("unexpected argument %q", args[0]), usageOf(cmd))
	}

	return nil
}

func exactArgs(count int, message string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) != count {
			return diag.Usage(message, usageOf(cmd))
		}

		return nil
	}
}

func withoutFlags(ctx context.Context, c *console.Console, cmd Command, run func(context.Context, *console.Console) error) *cobra.Command {
	return &cobra.Command{
		Use:   cmd.Name(),
		Short: cmd.Description(),
		Args:  noArgs,
		RunE: func(*cobra.Command, []string) error {
			return run(ctx, c)
		},
	}
}
