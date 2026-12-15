package ui_test

import (
	"strings"
	"testing"

	"github.com/capstan-operator/capstan/internal/terminal"
	"github.com/capstan-operator/capstan/internal/ui"
)

var commandRows = [][]string{
	{"CLI", "dev", "Run the operator against a cluster"},
	{"CLI", "self-update", "Update capstan to the latest release"},
}

func TestCommandsBelowFortyColumnsArePlainLines(t *testing.T) {
	want := "dev          Run the operator against a cluster\nself-update  Update capstan to the latest release\n"
	if got := ui.RenderCommands(commandRows, terminal.Plain, 39); got != want {
		t.Errorf("got %q", got)
	}
}

func TestCommandsFromFortyColumnsAreATable(t *testing.T) {
	got := ui.RenderCommands(commandRows, terminal.Plain, 40)
	if !strings.Contains(got, "┌") || !strings.Contains(got, "Description") {
		t.Errorf("got %q", got)
	}
}

func TestCommandsOffATerminalKeepTheNaturalTable(t *testing.T) {
	if got := ui.RenderCommands(commandRows, terminal.Plain, 0); got != ui.Render([]string{"Group", "Command", "Description"}, commandRows, terminal.Plain, 0) {
		t.Errorf("got %q", got)
	}
}
