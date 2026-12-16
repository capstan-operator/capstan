package ui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"charm.land/lipgloss/v2"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/terminal"
)

const (
	gutter   = 3
	boxLimit = 64
	minUsage = gutter + 1
)

var active atomic.Pointer[Rail]

type Rail struct {
	mu       sync.Mutex
	w        io.Writer
	in       io.Reader
	colors   bool
	columns  int
	opened   bool
	wrote    bool
	script   [][]string
	scripted bool
}

func Styled(w io.Writer) bool {
	return terminal.IsTerminal(w) &&
		os.Getenv("CI") == "" &&
		os.Getenv("TERM") != "dumb" &&
		os.Getenv("NO_COLOR") == ""
}

func NewRail(w io.Writer, columns int) *Rail {
	return &Rail{w: w, colors: true, columns: columns}
}

func StartRail(c *console.Console) *Rail {
	w := c.Stderr()
	if !Styled(w) {
		return nil
	}
	r := NewRail(w, terminal.Columns(w))
	r.in = c.Input
	active.Store(r)

	return r
}

func (r *Rail) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.opened {
		_, _ = fmt.Fprintf(r.w, "%s\n\n", Gray.Paint("╰", r.colors))
		r.opened = false
		r.wrote = false
	}
	active.CompareAndSwap(r, nil)
}

func (r *Rail) rail() string { return Gray.Paint("│", r.colors) }

func (r *Rail) usable() int {
	if r.columns <= 0 {
		return 79
	}

	return max(r.columns-1, minUsage)
}

func (r *Rail) boxWidth() int { return min(boxLimit, r.usable()-gutter) }

func (r *Rail) separator() string {
	if !r.opened {
		r.opened = true
		return "\n" + Gray.Paint("╭", r.colors) + "\n"
	}
	if r.wrote {
		return r.rail() + "\n"
	}

	return ""
}

func (r *Rail) begin() string {
	prefix := r.separator()
	r.wrote = true

	return prefix
}

func (r *Rail) Block(lines ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, _ = io.WriteString(r.w, r.begin()+strings.Join(lines, "\n")+"\n")
}

func (r *Rail) Draw(draw func(io.Writer) bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, _ = io.WriteString(r.w, r.begin())
	r.wrote = false
	if !draw(r.w) {
		return false
	}
	r.wrote = true

	return true
}

func (r *Rail) hang(symbol string, content []string) []string {
	lines := make([]string, len(content))
	for i, text := range content {
		edge := r.rail()
		if i == 0 {
			edge = symbol
		}
		lines[i] = edge
		if text != "" {
			lines[i] += "  " + text
		}
	}

	return lines
}

func (r *Rail) Note(tone Tone, symbol, message string) {
	r.Block(r.hang(tone.Paint(symbol, r.colors), paintLines(tone, message, r.colors))...)
}

func (r *Rail) Info(message string) { r.Note(Accent, "●", message) }

func (r *Rail) Success(message string) { r.Note(Success, "✔", message) }

func (r *Rail) Warn(message string) { r.Note(Warning, "▲", message) }

func (r *Rail) Error(message string) { r.Note(Error, "✘", message) }

func (r *Rail) Lines(lines ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rows := make([]string, len(lines))
	for i, text := range lines {
		rows[i] = r.rail()
		if text != "" {
			rows[i] += "  " + text
		}
	}
	_, _ = io.WriteString(r.w, r.begin()+strings.Join(rows, "\n")+"\n")
}

func paintLines(tone Tone, message string, colors bool) []string {
	lines := strings.Split(message, "\n")
	for i, line := range lines {
		lines[i] = tone.Paint(line, colors)
	}

	return lines
}

func pad(text string, columns int) string {
	return text + strings.Repeat(" ", max(0, columns-lipgloss.Width(text)))
}

func (r *Rail) titledBox(symbol, title string, rows []string, footer string) []string {
	width := r.boxWidth()
	border := func(s string) string { return Gray.Paint(s, r.colors) }
	top := symbol + "  " + title + " "
	rule := max(0, gutter+width-(lipgloss.Width(top)+1))
	lines := []string{top + border(strings.Repeat("─", rule)+"╮")}
	for _, row := range rows {
		lines = append(lines, r.rail()+"  "+pad(row, width-1)+border("│"))
	}
	tail := "╯"
	if footer != "" {
		tail = " " + footer + " ╯"
	}
	lines = append(lines, border("├──"+strings.Repeat("─", max(0, width-lipgloss.Width(tail)))+tail))

	return lines
}

func Activate(r *Rail) (restore func()) {
	previous := active.Swap(r)

	return func() { active.Store(previous) }
}
