package operator_test

import (
	"context"
	"strings"
	"testing"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/console"
)

type echoing struct{}

func (echoing) Name() string        { return "echo" }
func (echoing) Description() string { return "Print the raw arguments" }
func (echoing) Run(_ context.Context, c *console.Console) error {
	c.Line(strings.Join(c.Args, "|"))

	return nil
}

func TestHelpOfRunListsEveryPortFlagWithItsDefault(t *testing.T) {
	code, stdout, stderr := execute(t, operator.Options{Name: "demo"}, "run", "--help")

	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	matchSnapshot(t, stdout)
}

func TestHelpOfExplainShowsTheShortFlagsAndTheKindArgument(t *testing.T) {
	code, stdout, stderr := execute(t, operator.Options{Name: "demo"}, "explain", "-h")

	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	matchSnapshot(t, stdout)
}

func TestHelpOfMigrateHasNoFlagButHelp(t *testing.T) {
	code, stdout, stderr := execute(t, operator.Options{Name: "demo"}, "migrate", "--help")

	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	matchSnapshot(t, stdout)
}

func TestAUserCommandReceivesItsRawArgumentsIncludingItsOwnFlags(t *testing.T) {
	opts := operator.Options{Commands: []operator.Command{echoing{}}}

	code, stdout, stderr := execute(t, opts, "echo", "--team=alpha", "-n", "3", "--limit", "5", "--help", "--", "-h", "echo")

	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if want := "--team=alpha|-n|3|--limit|5|--help|--|-h|echo\n"; stdout != want {
		t.Fatalf("stdout=%q, want %q", stdout, want)
	}
}

func TestAnUnknownFlagOnRunGivesTheUsageDiagnosticAndExitsOne(t *testing.T) {
	code, stdout, stderr := execute(t, operator.Options{}, "run", "--nope")

	if code != 1 || stdout != "" {
		t.Fatalf("code=%d stdout=%q", code, stdout)
	}
	if want := "error: unknown flag: --nope\n   = help: usage: run [flags]\n   = help: run `capstan run --help` to see every flag\n"; stderr != want {
		t.Fatalf("stderr=%q, want %q", stderr, want)
	}
}

func TestAnExtraArgumentOnAnInfoCommandGivesTheUsageDiagnostic(t *testing.T) {
	code, _, stderr := execute(t, operator.Options{}, "about", "extra")

	if code != 1 || stderr != "error: unexpected argument \"extra\"\n   = help: usage: about [flags]\n   = help: run `capstan about --help` to see every flag\n" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestListWithoutAProjectCommandNamedListPrintsEveryCommand(t *testing.T) {
	opts := operator.Options{Commands: []operator.Command{echoing{}}}

	for _, args := range [][]string{nil, {"list"}} {
		code, stdout, _ := execute(t, opts, args...)

		if code != 0 || !strings.Contains(stdout, "echo") || !strings.Contains(stdout, "make:resource") {
			t.Errorf("%v: code=%d stdout=%q", args, code, stdout)
		}
	}
}
