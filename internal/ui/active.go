package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/capstan-operator/capstan/console"
)

func Current() *Rail { return active.Load() }

func Warnf(c *console.Console, format string, args ...any) {
	if r := active.Load(); r != nil {
		r.Warn(fmt.Sprintf(format, args...))
		return
	}
	if !Styled(c.Stderr()) {
		_, _ = fmt.Fprintf(c.Stderr(), format+"\n", args...)
		return
	}
	c.Warnf(format, args...)
}

func Infof(c *console.Console, format string, args ...any) {
	if r := active.Load(); r != nil {
		r.Info(fmt.Sprintf(format, args...))
		return
	}
	c.Linef(format, args...)
}

func Confirm(ctx context.Context, c *console.Console, question string, fallback bool) (bool, error) {
	if r := active.Load(); r != nil {
		return r.Confirm(ctx, question, fallback)
	}

	return c.Confirm(ctx, question, fallback)
}

func (r *Rail) Columns() int { return r.columns }

func (r *Rail) Width() int { return r.usable() }

func (r *Rail) Finish(title string, lines []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.opened {
		_, _ = fmt.Fprintf(r.w, "%s\n", Gray.Paint("╰", r.colors))
		r.opened, r.wrote = false, false
	}
	_, _ = fmt.Fprintf(r.w, "\n%s\n%s\n", Dim.Paint(title, r.colors), strings.Join(lines, "\n"))
	active.CompareAndSwap(r, nil)
}

func Line(c *console.Console, text string) {
	if r := active.Load(); r != nil {
		r.Lines(strings.Split(text, "\n")...)
		return
	}
	c.Line(text)
}

func Linef(c *console.Console, format string, args ...any) { Line(c, fmt.Sprintf(format, args...)) }

func (r *Rail) Mark(ok bool, label, detail string) {
	tone, symbol := Success, "✔"
	if !ok {
		tone, symbol = Error, "✘"
	}
	text := tone.Paint(symbol, r.colors) + "  " + label
	if detail != "" {
		text += "  " + Dim.Paint(detail, r.colors)
	}
	r.Block(text)
}
