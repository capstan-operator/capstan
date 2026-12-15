package ui

import (
	"fmt"
	"strings"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/terminal"
)

const minCommandsTable = 40

var commandHeaders = []string{"Group", "Command", "Description"}

func Commands(c *console.Console, rows [][]string) {
	out := c.Stdout()
	text := RenderCommands(rows, terminal.Detect(out), terminal.Columns(out))
	c.Line(strings.TrimSuffix(text, "\n"))
}

func RenderCommands(rows [][]string, colors terminal.Colors, width int) string {
	if width == 0 || width >= minCommandsTable {
		return Render(commandHeaders, rows, colors, width)
	}
	name := 0
	for _, row := range rows {
		name = max(name, len(row[1]))
	}
	var b strings.Builder
	for _, row := range rows {
		fmt.Fprintf(&b, "%-*s  %s\n", name, row[1], row[2])
	}

	return b.String()
}
