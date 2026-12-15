package main

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/terminal"
)

const maxBoxWidth = 80

type nextPlan struct {
	name, group, resource string
	named, grouped        bool
	cluster               bool
}

func printNextSteps(c *console.Console, plan nextPlan) {
	out := c.Stdout()
	steps := nextSteps(plan)
	c.Linef("Created %s.", plan.name)
	c.NewLine()
	if columns := terminal.Columns(out); columns > 0 {
		wrapped := wrapSteps(steps, min(columns, maxBoxWidth)-boxFrame)
		if box := boxSteps("Next steps", wrapped, terminal.Detect(out)); columns >= lipgloss.Width(box) {
			c.Line(box)
			return
		}
	}
	c.Line("Next steps:")
	for _, step := range steps {
		c.Linef("  %s", step)
	}
}

func nextSteps(plan nextPlan) []string {
	steps := []string{"cd " + plan.name}
	switch {
	case !plan.named && !plan.grouped:
		steps = append(steps, "Set Name and Group in bootstrap/app.go")
	case !plan.named:
		steps = append(steps, "Set Name in bootstrap/app.go")
	case !plan.grouped:
		steps = append(steps, "Set Group in bootstrap/app.go")
	}
	if plan.resource == "" {
		steps = append(steps, "capstan make:resource Widget --group="+plan.group)
	}
	if !plan.cluster {
		steps = append(steps, fmt.Sprintf("kind create cluster --name %s --config kind.yaml --kubeconfig bin/kubeconfig", plan.name))
	}

	return append(steps, "KUBECONFIG=bin/kubeconfig capstan dev", "capstan test")
}

func wrapSteps(steps []string, width int) []string {
	wrapped := make([]string, len(steps))
	for i, step := range steps {
		wrapped[i] = wrapCommand(step, width)
	}

	return wrapped
}

func wrapCommand(command string, width int) string {
	if lipgloss.Width(command) <= width {
		return command
	}
	units := strings.Split(command, " --")
	for i := 1; i < len(units); i++ {
		units[i] = "--" + units[i]
	}
	lines := []string{units[0]}
	for _, unit := range units[1:] {
		last := len(lines) - 1
		if lipgloss.Width(lines[last]+" "+unit)+len(continuation) <= width {
			lines[last] += " " + unit
			continue
		}
		lines[last] += continuation
		lines = append(lines, "  "+unit)
	}

	return strings.Join(lines, "\n")
}

const continuation = " \\"
