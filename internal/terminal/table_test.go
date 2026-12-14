package terminal

import (
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"
)

var scheduleHeaders = []string{"Task", "Schedule", "Command"}

var scheduleRows = [][]string{
	{"reports:generate", "0 6 * * *", "app reports:generate --format=pdf --to=finance"},
	{"prune", "* * * * *", "app prune"},
}

func TestATableWrapsToTheWidth(t *testing.T) {
	snaps.MatchSnapshot(t, Boxed(scheduleHeaders, scheduleRows, 50))
}

func TestATableNarrowerThanItsFirstColumnStillRenders(t *testing.T) {
	snaps.MatchSnapshot(t, Boxed(scheduleHeaders, scheduleRows[:1], 20))
}

func TestATableOffATerminalDoesNotWrap(t *testing.T) {
	snaps.MatchSnapshot(t, Boxed(scheduleHeaders, scheduleRows, 0))
}

func TestABoxedTableKeepsPaintedCellsWhole(t *testing.T) {
	rows := [][]string{{Success.Paint("Completed", RGB), "the import finished after reading every row"}}
	snaps.MatchSnapshot(t, Boxed([]string{"Status", "Note"}, rows, 32))
}

func TestATableWithoutColorsHasNoEscapes(t *testing.T) {
	out := Boxed(scheduleHeaders, scheduleRows, 50)
	if out != StripEscapes(out) {
		t.Errorf("the table has escape sequences: %q", out)
	}
}

func TestABoxedTableWithoutHeadersIsEmpty(t *testing.T) {
	if got := Boxed(nil, nil, 0); got != "" {
		t.Errorf("Boxed(nil, nil) = %q, want empty", got)
	}
}

func TestABoxedTableHandlesJaggedRows(t *testing.T) {
	snaps.MatchSnapshot(t, Boxed([]string{"A", "B"}, [][]string{{"1"}, {"2", "3", "4"}}, 0))
}
