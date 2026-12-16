package ui

import (
	"fmt"
	"sync"
	"time"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/terminal"
)

func Duration(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}

	return terminal.Elapsed(d)
}

const spinnerDelay = time.Second

type outcome int

const (
	done outcome = iota
	warned
	failed
)

type Task struct {
	c     *console.Console
	rail  *Rail
	label string
	start time.Time
	timer *time.Timer

	mu      sync.Mutex
	spinner *console.Progress
	railed  *spinner
	ended   bool
}

func Begin(c *console.Console, label string) *Task {
	t := &Task{c: c, rail: active.Load(), label: label, start: time.Now()}
	t.timer = time.AfterFunc(spinnerDelay, t.spin)
	if t.rail == nil && !Styled(c.Stderr()) {
		t.timer.Stop()
	}

	return t
}

func Step(c *console.Console, label string, work func() error) error {
	t := Begin(c, label)
	if err := work(); err != nil {
		t.Fail()

		return err
	}
	t.Done()

	return nil
}

func (t *Task) Done() { t.end(done, t.label) }

func (t *Task) DoneAs(label string) { t.end(done, label) }

func (t *Task) Warn(label string) { t.end(warned, label) }

func (t *Task) Fail() { t.end(failed, t.label+" failed") }

func (t *Task) spin() {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.ended:
	case t.rail != nil:
		t.railed = t.rail.startSpinner(t.label)
	default:
		t.spinner = t.c.Spinner(t.label)
	}
}

func (t *Task) end(result outcome, text string) {
	t.timer.Stop()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended {
		return
	}
	t.ended = true
	if t.rail != nil {
		t.endOnRail(result, text)
		return
	}
	styled := Styled(t.c.Stderr())
	if result != failed {
		colors := terminal.Plain
		if styled {
			colors = terminal.Detect(t.c.Stderr())
		}
		text += "  " + terminal.Muted.Paint(terminal.Elapsed(time.Since(t.start)), colors)
	}
	if !styled {
		_, _ = fmt.Fprintln(t.c.Stderr(), text)
		return
	}
	switch {
	case t.spinner != nil:
		finish(t.spinner, result, text)
	case result == done:
		t.c.Success(text)
	case result == warned:
		t.c.Warn(text)
	default:
		t.c.Error(text)
	}
}

func finish(p *console.Progress, result outcome, text string) {
	switch result {
	case done:
		p.Finish(text)
	case warned:
		p.Cancel(text)
	default:
		p.Fail(text)
	}
}

var railMarks = map[outcome]struct {
	symbol string
	tone   Tone
}{
	done:   {"✔", Success},
	warned: {"▲", Warning},
	failed: {"✘", Error},
}

func (t *Task) endOnRail(result outcome, text string) {
	mark := railMarks[result]
	colors := t.rail.colors
	line := mark.tone.Paint(mark.symbol, colors) + "  " + mark.tone.Paint(text, colors)
	if result != failed {
		line += "  " + Dim.Paint(terminal.Elapsed(time.Since(t.start)), colors)
	}
	if t.railed != nil {
		t.railed.finish(line)
		return
	}
	t.rail.Block(line)
}

func Errorf(c *console.Console, format string, args ...any) {
	if r := active.Load(); r != nil {
		r.Lines(paintLines(Error, fmt.Sprintf(format, args...), r.colors)...)
		return
	}
	if !Styled(c.Stderr()) {
		_, _ = fmt.Fprintf(c.Stderr(), format+"\n", args...)
		return
	}
	c.Errorf(format, args...)
}
