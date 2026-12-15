package diag

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/capstan-operator/capstan/internal/terminal"
)

type Snippet struct {
	Line   int
	Text   string
	Column int
	Width  int
	Label  string
}

type Diagnostic struct {
	Message  string
	Location string
	Cause    error
	Notes    []string
	Helps    []string
	Snippet  *Snippet
}

func (d *Diagnostic) Error() string {
	if d.Cause == nil {
		return d.Message
	}

	return d.Message + ": " + d.Cause.Error()
}

func (d *Diagnostic) Unwrap() error { return d.Cause }

func Usage(message, usage string) *Diagnostic {
	name := strings.Fields(strings.TrimPrefix(usage, "capstan "))
	if len(name) == 0 {
		return &Diagnostic{Message: message}
	}

	return &Diagnostic{Message: message, Helps: []string{"usage: " + usage, "run `capstan " + name[0] + " --help` to see every flag"}}
}

func Color(w io.Writer) bool { return terminal.Detect(w) != terminal.Plain }

const (
	reset    = "\x1b[0m"
	boldRed  = "\x1b[1;31m"
	boldBlue = "\x1b[1;34m"
	cyan     = "\x1b[36m"
)

type painter bool

func (p painter) paint(code, text string) string {
	if !p {
		return text
	}

	return code + text + reset
}

func Render(w io.Writer, err error, color bool) {
	p := painter(color)
	d, ok := errors.AsType[*Diagnostic](err)
	if !ok {
		_, _ = fmt.Fprintf(w, "%s %s\n", p.paint(boldRed, "error:"), err)

		return
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", p.paint(boldRed, "error:"), d.Message)
	width := gutterWidth(d)
	pad := strings.Repeat(" ", width)
	bar := p.paint(boldBlue, "|")
	if d.Location != "" {
		fmt.Fprintf(&b, "%s%s %s\n%s %s\n", pad, p.paint(boldBlue, "-->"), d.Location, pad, bar)
	}
	if s := d.Snippet; s != nil {
		writeSnippet(&b, p, s, width)
		fmt.Fprintf(&b, "%s %s\n", pad, bar)
	}
	eq := p.paint(boldBlue, "=")
	if d.Cause != nil {
		writeEntry(&b, p, pad, eq, "cause", "", d.Cause.Error())
	}
	for _, note := range d.Notes {
		writeEntry(&b, p, pad, eq, "note", "", note)
	}
	for _, help := range d.Helps {
		writeEntry(&b, p, pad, eq, "help", cyan, help)
	}
	_, _ = io.WriteString(w, b.String())
}

func gutterWidth(d *Diagnostic) int {
	width := 2
	if d.Snippet != nil {
		width = max(width, len(strconv.Itoa(d.Snippet.Line)))
	}

	return width
}

func writeSnippet(b *strings.Builder, p painter, s *Snippet, width int) {
	pad := strings.Repeat(" ", width)
	bar := p.paint(boldBlue, "|")
	number := p.paint(boldBlue, fmt.Sprintf("%*d", width, s.Line))
	fmt.Fprintf(b, "%s %s %s\n", number, bar, s.Text)
	column := max(s.Column, 1)
	marks := strings.Repeat("^", max(s.Width, 1))
	line := strings.Repeat(" ", column-1) + p.paint(boldRed, marks)
	if s.Label != "" {
		line += " " + p.paint(boldRed, s.Label)
	}
	fmt.Fprintf(b, "%s %s %s\n", pad, bar, line)
}

func writeEntry(b *strings.Builder, p painter, pad, eq, label, code, text string) {
	prefix := label + ": "
	indent := strings.Repeat(" ", len(prefix))
	painted := prefix
	if code != "" {
		painted = p.paint(code, label) + ": "
	}
	for i, line := range strings.Split(text, "\n") {
		if i == 0 {
			fmt.Fprintf(b, "%s %s %s%s\n", pad, eq, painted, line)

			continue
		}
		fmt.Fprintf(b, "%s\n", strings.TrimRight(pad+"   "+indent+line, " "))
	}
}
