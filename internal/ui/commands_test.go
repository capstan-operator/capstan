package ui_test

import (
	"strings"
	"testing"

	"github.com/capstan-operator/capstan/internal/terminal"
	"github.com/capstan-operator/capstan/internal/ui"
)

var commandRows = [][]string{
	{"new <name>", "Create a project"},
	{"self-update", "Update capstan to the latest release"},
}

func TestCommandsAreAHeadingThenNameAndDescriptionColumnsWithoutABox(t *testing.T) {
	want := "Commands:\n  new <name>   Create a project\n  self-update  Update capstan to the latest release\n"

	if got := ui.RenderCommands("Commands:", commandRows, false); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestCommandsInColorPaintTheNameAccentAndItsArgumentDim(t *testing.T) {
	got := ui.RenderCommands("Commands:", commandRows, true)

	if !strings.Contains(got, "\x1b[36mnew\x1b[0m \x1b[2m<name>\x1b[0m") {
		t.Errorf("got %q", got)
	}
	if terminal.StripEscapes(got) != ui.RenderCommands("Commands:", commandRows, false) {
		t.Errorf("colors change the text: %q", got)
	}
}
