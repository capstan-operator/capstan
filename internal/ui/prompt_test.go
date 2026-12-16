package ui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/gkampitakis/go-snaps/snaps"
)

func typed(text string) tea.KeyPressMsg { return tea.KeyPressMsg{Code: []rune(text)[0], Text: text} }

var (
	enter     = tea.KeyPressMsg{Code: tea.KeyEnter}
	ctrlC     = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	backspace = tea.KeyPressMsg{Code: tea.KeyBackspace}
	left      = tea.KeyPressMsg{Code: tea.KeyLeft}
	down      = tea.KeyPressMsg{Code: tea.KeyDown}
)

func press(m tea.Model, msgs ...tea.Msg) tea.Model {
	for _, msg := range msgs {
		m, _ = m.Update(msg)
	}

	return m
}

func typeText(m tea.Model, text string) tea.Model {
	for _, r := range text {
		m = press(m, typed(string(r)))
	}

	return m
}

func screen(m tea.Model) string { return plain(m.View().Content) }

func newText(fallback string, check func(string) error) tea.Model {
	r, _ := newTestRail(100)
	if check == nil {
		check = func(string) error { return nil }
	}

	return &textPrompt{rail: r, title: "Go module path", placeholder: "github.com/capstan-operator/demo", fallback: fallback, check: check}
}

func matchPrompt(t *testing.T, text string) {
	t.Helper()
	snaps.WithConfig(snaps.Raw(), snaps.Filename("prompt_test")).MatchSnapshot(t, text)
}

func TestAnAnsweredTextPromptKeepsTheAnswerInsideItsBox(t *testing.T) {
	m := typeText(newText("demo", nil), "example.com/demo")
	m = press(m, enter)

	matchPrompt(t, screen(m))
	if got := m.(*textPrompt).result; got != "example.com/demo" {
		t.Errorf("result %q", got)
	}
}

func TestAnEmptyAnswerTakesTheDefaultAndShowsIt(t *testing.T) {
	m := press(newText("demo", nil), enter)

	if got := m.(*textPrompt).result; got != "demo" {
		t.Errorf("result %q", got)
	}
	if !strings.Contains(screen(m), "│  demo ") {
		t.Errorf("the default is not shown:\n%s", screen(m))
	}
}

func TestAnEmptyTextPromptShowsThePlaceholderDimWithTheCursorOnItsFirstLetter(t *testing.T) {
	got := newText("demo", nil).View().Content

	if !strings.Contains(got, "\x1b[7mg\x1b[0m\x1b[2mithub.com/capstan-operator/demo\x1b[0m") {
		t.Errorf("got %q", got)
	}
}

func TestAnInvalidAnswerShowsAWarningAndAnErrorUnderTheBoxThenKeepsTheInput(t *testing.T) {
	check := func(answer string) error {
		if strings.Contains(answer, " ") {
			return errors.New("a module path has no space")
		}

		return nil
	}
	m := typeText(newText("demo", check), "my module")

	m = press(m, enter)

	matchPrompt(t, screen(m))
	m = press(m, backspace, backspace, backspace, backspace, backspace, backspace, typed("x"))
	if strings.Contains(screen(m), "no space") || !strings.Contains(screen(m), "my x") {
		t.Errorf("editing does not clear the error and keep the input:\n%s", screen(m))
	}
}

func TestEditingMovesTheCursorAndInsertsInTheMiddle(t *testing.T) {
	m := typeText(newText("", nil), "abd")

	m = press(m, left, typed("c"), enter)

	if got := m.(*textPrompt).result; got != "abcd" {
		t.Errorf("result %q", got)
	}
}

func TestCtrlCCancelsTheTextPromptWithACrossAndCanceled(t *testing.T) {
	m := typeText(newText("demo", nil), "exa")

	m = press(m, ctrlC)

	matchPrompt(t, screen(m))
	if m.(*textPrompt).state != cancelled {
		t.Error("not cancelled")
	}
}

func TestAConfirmShowsBothAnswersMovesWithTheKeysAndKeepsTheAnswer(t *testing.T) {
	r, _ := newTestRail(100)
	var m tea.Model = &confirmPrompt{rail: r, title: "Create the cluster?"}

	if !strings.Contains(screen(m), "○ Yes / ● No") {
		t.Errorf("the default is not No:\n%s", screen(m))
	}
	m = press(m, left)
	if !strings.Contains(screen(m), "● Yes / ○ No") {
		t.Errorf("left does not move to Yes:\n%s", screen(m))
	}
	m = press(m, typed("n"), enter)

	matchPrompt(t, screen(m))
	if m.(*confirmPrompt).yes {
		t.Error("n then enter answered yes")
	}
}

func TestASelectMarksTheHighlightedOptionWithItsHintAtTheRightAndKeepsOnlyTheChoice(t *testing.T) {
	r, _ := newTestRail(100)
	var m tea.Model = &selectPrompt{rail: r, title: "Which frontend stack do you want to build on?", choices: []Choice{
		{"Blade", "No additional frontend scaffolding"}, {"React", ""}, {"Vue", ""},
	}}

	matchPrompt(t, screen(m))
	m = press(m, down, enter)

	matchPrompt(t, screen(m))
	if got := m.(*selectPrompt).index; got != 1 {
		t.Errorf("index %d", got)
	}
}

func TestASelectWrapsAroundAtTheEnds(t *testing.T) {
	r, _ := newTestRail(100)
	var m tea.Model = &selectPrompt{rail: r, title: "x", choices: []Choice{{"a", ""}, {"b", ""}}}

	m = press(m, tea.KeyPressMsg{Code: tea.KeyUp})

	if got := m.(*selectPrompt).index; got != 1 {
		t.Errorf("index %d", got)
	}
}

func TestAnEmptyAnswerWithNoDefaultShowsADimSkippedInTheAnsweredBox(t *testing.T) {
	m := press(newText("", nil), enter)

	if !strings.Contains(m.View().Content, "\x1b[2mSkipped\x1b[0m") || !strings.Contains(screen(m), "│  Skipped ") {
		t.Errorf("got %q", m.View().Content)
	}
}
