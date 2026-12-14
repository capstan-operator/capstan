package terminal

import (
	"io"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"golang.org/x/term"
)

// Columns returns how many columns wide w's terminal is, or 0 when w isn't
// a terminal.
func Columns(w io.Writer) int {
	file, ok := terminalFile(w)
	if !ok {
		return 0
	}
	width, _, err := term.GetSize(int(file.Fd()))
	if err != nil {
		return 0
	}

	return width
}

// Boxed returns rows in a table with a border, its header ruled off from
// the rows, each line ending in a newline. With a width, cells wrap to fit it.
func Boxed(headers []string, rows [][]string, width int) string {
	if len(headers) == 0 {
		return ""
	}
	fitted := make([][]string, len(rows))
	for i, row := range rows {
		fitted[i] = row[:min(len(row), len(headers))]
	}
	t := table.New().
		Border(lipgloss.NormalBorder()).
		Headers(headers...).
		Rows(fitted...).
		StyleFunc(func(int, int) lipgloss.Style { return lipgloss.NewStyle().Padding(0, 1) })
	if width > 0 && lipgloss.Width(t.String()) > width {
		t = t.Width(width)
	}

	return t.String() + "\n"
}
