package ui_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/terminal"
	"github.com/capstan-operator/capstan/internal/ui"
	"github.com/gkampitakis/go-snaps/snaps"
)

var headers = []string{"Task", "Schedule", "Command"}

var rows = [][]string{
	{"reports:generate", "0 6 * * *", "app reports:generate --format=pdf --to=finance"},
	{"prune", "* * * * *", "app prune"},
}

func TestATableAtANormalWidthKeepsEveryCellOnOneLine(t *testing.T) {
	snaps.MatchSnapshot(t, ui.Render(headers, rows, terminal.Plain, 100))
}

func TestATableAtFiftyColumnsWrapsTheColumnsAfterTheFirst(t *testing.T) {
	snaps.MatchSnapshot(t, ui.Render(headers, rows, terminal.Plain, 50))
}

func TestATableAtTwentyColumnsKeepsItsNaturalWidthRatherThanBreakTheFirstColumn(t *testing.T) {
	snaps.MatchSnapshot(t, ui.Render(headers, rows[:1], terminal.Plain, 20))
}

func TestATableOffATerminalDoesNotWrap(t *testing.T) {
	snaps.MatchSnapshot(t, ui.Render(headers, rows, terminal.Plain, 0))
}

func TestATableWithoutColorsHasNoEscapes(t *testing.T) {
	out := ui.Render(headers, rows, terminal.Plain, 50)
	if out != terminal.StripEscapes(out) {
		t.Errorf("the table has escape sequences: %q", out)
	}
}

func TestATableWithColorsPaintsItsHeaderAndKeepsTheSameLayout(t *testing.T) {
	colored := ui.Render(headers, rows, terminal.RGB, 50)
	if colored == terminal.StripEscapes(colored) {
		t.Error("the header is not painted")
	}
	if terminal.StripEscapes(colored) != ui.Render(headers, rows, terminal.Plain, 50) {
		t.Errorf("colors changed the layout:\n%s", colored)
	}
}

func TestATableWithPaintedCellsAlignsByTheTextTheyShow(t *testing.T) {
	cells := [][]string{{terminal.Success.Paint("Completed", terminal.RGB), "the import finished after reading every row"}}
	snaps.MatchSnapshot(t, terminal.StripEscapes(ui.Render([]string{"Status", "Note"}, cells, terminal.Plain, 32)))
}

func TestATableWithoutHeadersIsEmpty(t *testing.T) {
	if got := ui.Render(nil, nil, terminal.Plain, 0); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestATableHandlesJaggedRows(t *testing.T) {
	snaps.MatchSnapshot(t, ui.Render([]string{"A", "B"}, [][]string{{"1"}, {"2", "3", "4"}}, terminal.Plain, 0))
}

func TestATableWrittenToAConsoleThatIsNotATerminalHasNoEscapes(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	var out bytes.Buffer
	c := console.New(strings.NewReader(""), &out, &out)

	ui.Table(c, headers, rows)

	if got := out.String(); got != terminal.StripEscapes(got) || !strings.Contains(got, "reports:generate") {
		t.Errorf("got %q", got)
	}
}
