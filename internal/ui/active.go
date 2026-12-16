package ui

import (
	"context"
	"fmt"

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

func (r *Rail) Width() int { return r.usable() - gutter }

func (r *Rail) Steps(title string, steps []string) {
	rows := make([]string, 0, len(steps)+1)
	rows = append(rows, title)
	for _, step := range steps {
		for line := range splitLines(step) {
			rows = append(rows, Accent.Paint(line, r.colors))
		}
	}
	r.Block(r.hang(Accent.Paint("●", r.colors), rows)...)
}
