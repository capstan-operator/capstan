package ui

import (
	"bytes"
	"io"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/capstan-operator/capstan/console"
)

var space = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}

func newMulti(selected ...int) *multiPrompt {
	r, _ := newTestRail(100)
	m := &multiPrompt{rail: r, title: "Edit optional fields?", choices: []Choice{{Label: "replicas", Hint: "default 1"}, {Label: "paused"}, {Label: "tags"}}, picked: make([]bool, 3)}
	for _, i := range selected {
		m.picked[i] = true
	}

	return m
}

func TestSpaceTogglesTheChoiceUnderTheCursorAndEnterAnswersWithTheCheckedOnes(t *testing.T) {
	m := newMulti()

	press(m, space, down, down, space, enter)

	if got := m.chosen(); len(got) != 2 || got[0] != 0 || got[1] != 2 {
		t.Errorf("chosen %v, want [0 2]", got)
	}
	if got := screen(m); !strings.Contains(got, "│  replicas, tags ") {
		t.Errorf("the answer is not on the box:\n%s", got)
	}
}

func TestACheckedChoiceShowsFilledAndTheCursorLineShowsItsHint(t *testing.T) {
	m := newMulti(1)

	got := screen(m)

	for _, want := range []string{"› ○ replicas", "default 1", "  ● paused", "  ○ tags"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
}

func TestAnAnswerWithNothingCheckedSaysNone(t *testing.T) {
	m := newMulti()

	press(m, enter)

	if got := screen(m); !strings.Contains(got, "│  none ") {
		t.Errorf("got:\n%s", got)
	}
}

func TestCtrlCCancelsAMultiSelect(t *testing.T) {
	m := newMulti(0)

	press(m, ctrlC)

	if m.state != cancelled {
		t.Errorf("state %v", m.state)
	}
}

func TestWithoutARailTheHelpersAskThroughTheConsoleLines(t *testing.T) {
	var out bytes.Buffer
	c := console.New(strings.NewReader("fast\n2\n1,3\n"), io.Discard, &out)
	choices := []Choice{{Label: "a"}, {Label: "b"}, {Label: "c"}}

	text, err := Ask(t.Context(), c, Question{Title: "class"})
	if err != nil || text != "fast" {
		t.Fatalf("Ask = %q, %v", text, err)
	}
	one, err := Select(t.Context(), c, "which", choices, 0)
	if err != nil || one != 1 {
		t.Fatalf("Select = %d, %v", one, err)
	}
	many, err := MultiSelect(t.Context(), c, "which", choices, nil)
	if err != nil || len(many) != 2 || many[0] != 0 || many[1] != 2 {
		t.Fatalf("MultiSelect = %v, %v", many, err)
	}
}

func TestAScriptedRailAnswersPromptsInOrderAndFailsWhenTheScriptEnds(t *testing.T) {
	r, out := newTestRail(80)
	r.Script([]string{"fa", "st", "enter"}, []string{"down", "enter"})

	text, err := r.Ask(t.Context(), "class", "", "", nil)
	if err != nil || text != "fast" {
		t.Fatalf("Ask = %q, %v", text, err)
	}
	picked, err := r.Select(t.Context(), "which", []Choice{{Label: "a"}, {Label: "b"}}, 0)
	if err != nil || picked != 1 {
		t.Fatalf("Select = %d, %v", picked, err)
	}
	if _, err := r.Confirm(t.Context(), "more?", false); err == nil {
		t.Error("a prompt past the end of the script was answered")
	}
	if !strings.Contains(plain(out.String()), "│  fast") {
		t.Errorf("the rail drew:\n%s", plain(out.String()))
	}
}
