package ui

import (
	"strings"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/terminal"
)

const commandGap = 2

func Commands(c *console.Console, heading string, rows [][]string) {
	out := c.Stdout()
	text := RenderCommands(heading, rows, terminal.Detect(out) != terminal.Plain)
	c.Line(strings.TrimSuffix(text, "\n"))
}

func RenderCommands(heading string, rows [][]string, colors bool) string {
	name := 0
	for _, row := range rows {
		name = max(name, len(row[0]))
	}
	var b strings.Builder
	b.WriteString(Bold(heading, colors) + "\n")
	for _, row := range rows {
		b.WriteString("  " + Signature(row[0], colors) + strings.Repeat(" ", name-len(row[0])+commandGap) + row[1] + "\n")
	}

	return b.String()
}

func Signature(use string, colors bool) string {
	head, rest, found := strings.Cut(use, " ")
	if !found {
		return Accent.Paint(head, colors)
	}

	return Accent.Paint(head, colors) + " " + Dim.Paint(rest, colors)
}
