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
	label string
	start time.Time
	timer *time.Timer

	mu      sync.Mutex
	spinner *console.Progress
	ended   bool
}

func Begin(c *console.Console, label string) *Task {
	t := &Task{c: c, label: label, start: time.Now()}
	t.timer = time.AfterFunc(spinnerDelay, t.spin)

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
	if !t.ended {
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
	if result != failed {
		colors := terminal.Detect(t.c.Stderr())
		text += "  " + terminal.Muted.Paint(Duration(time.Since(t.start)), colors)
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
