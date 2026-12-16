package ui

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gkampitakis/go-snaps/snaps"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/terminal"
)

func plain(text string) string { return terminal.StripEscapes(text) }

func newTestRail(columns int) (*Rail, *bytes.Buffer) {
	var out bytes.Buffer

	return NewRail(&out, columns), &out
}

func TestTheRailOpensWithACapOnTheFirstBlockAndClosesWithOneOnlyIfItOpened(t *testing.T) {
	r, out := newTestRail(80)
	r.Close()
	if out.Len() != 0 {
		t.Fatalf("a rail nothing drew on wrote %q", out.String())
	}

	r.Info("one")
	r.Success("two")
	r.Close()
	r.Close()

	want := "\n╭\n●  one\n│\n✔  two\n╰\n\n"
	if got := plain(out.String()); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestEveryRowOfAMultiLineNoteHangsOffTheRail(t *testing.T) {
	r, out := newTestRail(80)

	r.Error("go build failed:\nmain.go:3: oops\n\nlast")

	want := "\n╭\n✘  go build failed:\n│  main.go:3: oops\n│\n│  last\n"
	if got := plain(out.String()); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTheRailIsGrayAndTonesUseTheSixteenAnsiColors(t *testing.T) {
	r, out := newTestRail(80)

	r.Success("done")
	r.Warn("careful")
	r.Error("broken")
	r.Info("fyi")

	for _, want := range []string{"\x1b[90m╭\x1b[0m", "\x1b[90m│\x1b[0m", "\x1b[32m✔\x1b[0m", "\x1b[33m▲\x1b[0m", "\x1b[31m✘\x1b[0m", "\x1b[36m●\x1b[0m"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in %q", want, out.String())
		}
	}
}

func TestAFinishedTaskOnTheRailIsACheckLabelAndTimeAndAFailedOneACross(t *testing.T) {
	r, out := newTestRail(80)
	defer Activate(r)()
	c := console.New(strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})

	if err := Step(c, "Building", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	err := Step(c, "Testing", func() error { return errors.New("boom") })

	if err == nil {
		t.Fatal("the error was lost")
	}
	got := elapsed.ReplaceAllString(plain(out.String()), "  <time>")
	if want := "\n╭\n✔  Building  <time>\n│\n✘  Testing failed\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestATaskThatRunsPastTheDelayDrawsASpinnerFrameThenReplacesItWithItsFinalLine(t *testing.T) {
	r, out := newTestRail(80)
	defer Activate(r)()
	c := console.New(strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})

	task := Begin(c, "Slow")
	time.Sleep(spinnerDelay + 200*time.Millisecond)
	task.Done()

	got := out.String()
	if !strings.Contains(got, "\x1b[36m⠂\x1b[0m  Slow") || !strings.Contains(got, "\x1b[?25l") || !strings.HasSuffix(got, "\x1b[?25h") {
		t.Errorf("got %q", got)
	}
	if final := "\r\x1b[K\x1b[32m✔\x1b[0m  \x1b[32mSlow\x1b[0m  "; !strings.Contains(got, final) {
		t.Errorf("no final line in %q", got)
	}
}

func TestAPromptBoxShowsTheTitleInTheTopBorderAndStaysAsWideAsTheLimit(t *testing.T) {
	r, _ := newTestRail(120)
	m := &textPrompt{rail: r, title: "Go module path", placeholder: "github.com/capstan-operator/demo", check: func(string) error { return nil }}

	view := plain(m.View().Content)

	snaps.WithConfig(snaps.Raw(), snaps.Filename("rail_test")).MatchSnapshot(t, view)
	for line := range strings.SplitSeq(strings.TrimSuffix(view, "\n"), "\n") {
		if n := len([]rune(line)); n != gutter+boxLimit {
			t.Errorf("%q is %d columns", line, n)
		}
	}
}

func TestABoxFitsANarrowTerminal(t *testing.T) {
	r, _ := newTestRail(30)
	m := &confirmPrompt{rail: r, title: "Create the cluster?", yes: true}

	for line := range strings.SplitSeq(strings.TrimSuffix(plain(m.View().Content), "\n"), "\n") {
		if n := len([]rune(line)); n > 29 {
			t.Errorf("%q is %d columns in a 30 column terminal", line, n)
		}
	}
}
