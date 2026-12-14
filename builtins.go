package operator

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/capstan-operator/capstan/console"
)

// BuiltinCommands returns the commands every operator has, as cobra commands with their flags and help.
func BuiltinCommands(ctx context.Context, c *console.Console) []*cobra.Command {
	var out []*cobra.Command
	for _, cmd := range commandsOf(Options{}) {
		if b, ok := cmd.(builtin); ok {
			cobraCmd := b.command(ctx, c)
			if cobraCmd.Short == "" {
				cobraCmd.Short = cmd.Description()
			}
			out = append(out, cobraCmd)
		}
	}

	return out
}
