package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/terminal"
)

const minColumn = 8

func Table(c *console.Console, headers []string, rows [][]string) {
	out := c.Stdout()
	text := Render(headers, rows, terminal.Detect(out), terminal.Columns(out))
	c.Line(strings.TrimSuffix(text, "\n"))
}

func Render(headers []string, rows [][]string, colors terminal.Colors, width int) string {
	if len(headers) == 0 {
		return ""
	}
	painted := make([]string, len(headers))
	for i, header := range headers {
		painted[i] = terminal.Muted.Paint(header, colors)
	}
	fitted := make([][]string, len(rows))
	first := lipgloss.Width(painted[0])
	for i, row := range rows {
		fitted[i] = row[:min(len(row), len(headers))]
		if len(row) > 0 {
			first = max(first, lipgloss.Width(row[0]))
		}
	}
	t := table.New().
		Border(lipgloss.NormalBorder()).
		Headers(painted...).
		Rows(fitted...).
		StyleFunc(func(_, column int) lipgloss.Style {
			style := lipgloss.NewStyle().Padding(0, 1)
			if column == 0 {
				style = style.Width(first + 2)
			}

			return style
		})
	if width >= first+2+(len(headers)-1)*(minColumn+2)+len(headers)+1 {
		t = t.Width(width).FitContent()
	}

	return t.String() + "\n"
}
