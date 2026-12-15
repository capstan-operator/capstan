package ui

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/capstan-operator/capstan/console"
)

var elapsed = regexp.MustCompile(`(?m)  \d+(\.\d+)?(ms|s|m \d+s)$`)

func run(work func(c *console.Console)) string {
	var out, errs bytes.Buffer
	work(console.New(strings.NewReader(""), &out, &errs))

	return elapsed.ReplaceAllString(errs.String(), "  <time>")
}

func TestAFinishedStepPrintsItsLabelAndHowLongItTookWithoutEscapeCodes(t *testing.T) {
	got := run(func(c *console.Console) {
		if err := Step(c, "Building", func() error { return nil }); err != nil {
			t.Fatal(err)
		}
	})

	if want := "Building  <time>\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAFailedStepSaysItFailedAndReturnsTheError(t *testing.T) {
	boom := errors.New("boom")
	var returned error

	got := run(func(c *console.Console) {
		returned = Step(c, "Building", func() error { return boom })
	})

	if !errors.Is(returned, boom) {
		t.Errorf("Step returned %v, want %v", returned, boom)
	}
	if want := "Building failed\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAStepThatEndsWithAnotherLabelPrintsThatLabel(t *testing.T) {
	got := run(func(c *console.Console) {
		Begin(c, "go fix -diff").DoneAs("go fix -diff: nothing would change")
	})

	if want := "go fix -diff: nothing would change  <time>\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAStepEndsOnlyOnce(t *testing.T) {
	got := run(func(c *console.Console) {
		task := Begin(c, "Building")
		task.Done()
		task.Fail()
	})

	if want := "Building  <time>\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDurationsUnderASecondAreWholeMillisecondsAndLongerOnesHaveTwoDecimals(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0ms", 656 * time.Millisecond: "656ms", time.Second: "1.00s", 5910 * time.Millisecond: "5.91s", 65 * time.Second: "1m 5s"} {
		if got := Duration(d); got != want {
			t.Errorf("Duration(%v) = %q, want %q", d, got, want)
		}
	}
}
