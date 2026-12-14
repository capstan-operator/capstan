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

// minColumn is the narrowest a wrapped column gets; a narrower terminal
// wraps the table lines itself.
const minColumn = 8

// Boxed returns rows in a table with a border, its header ruled off from
// the rows, each line ending in a newline. With a width, the columns after
// the first wrap to fit it, since the first identifies each row.
func Boxed(headers []string, rows [][]string, width int) string {
	if len(headers) == 0 {
		return ""
	}
	fitted := make([][]string, len(rows))
	first := lipgloss.Width(headers[0])
	for i, row := range rows {
		fitted[i] = row[:min(len(row), len(headers))]
		if len(row) > 0 {
			first = max(first, lipgloss.Width(row[0]))
		}
	}
	t := table.New().
		Border(lipgloss.NormalBorder()).
		Headers(headers...).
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
