package diag_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"

	"github.com/capstan-operator/capstan/internal/diag"
)

func matchSnapshot(t *testing.T, text string) {
	t.Helper()
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, text)
}

func rendered(err error, color bool) string {
	var out bytes.Buffer
	diag.Render(&out, err, color)

	return out.String()
}

func full() *diag.Diagnostic {
	return &diag.Diagnostic{
		Message:  "cannot rewrite greetings.hello.example.com, the conversion webhook is not running",
		Location: "Greeting default/jing",
		Cause:    errors.New(`service "hello-world" not found in namespace hello-world`),
		Notes:    []string{"the API server calls the operator to convert each object"},
		Helps: []string{
			"run `capstan dev` in another terminal, then `capstan migrate` again",
			"or deploy the operator first, see https://capstan-operator.github.io/docs/0.x/deployment/",
		},
	}
}

func TestAFullDiagnosticShowsTheLocationTheCauseTheNoteAndEveryHelp(t *testing.T) {
	matchSnapshot(t, rendered(full(), false))
}

func TestAMinimalDiagnosticIsOneErrorLine(t *testing.T) {
	matchSnapshot(t, rendered(&diag.Diagnostic{Message: "nothing to do"}, false))
}

func TestAPlainErrorIsOneErrorLine(t *testing.T) {
	matchSnapshot(t, rendered(errors.New("boom"), false))
}

func TestADiagnosticWrappedInAnotherErrorIsStillRendered(t *testing.T) {
	wrapped := fmt.Errorf("migrate: %w", &diag.Diagnostic{Message: "bad flag", Helps: []string{"usage: migrate"}})

	matchSnapshot(t, rendered(wrapped, false))
}

func TestEachLineOfANoteAlignsUnderTheFirst(t *testing.T) {
	d := &diag.Diagnostic{Message: "m", Notes: []string{"with two versions, the API server calls the operator\nto convert each object"}}

	matchSnapshot(t, rendered(d, false))
}

func TestASnippetShowsTheLineAndMarksTheSpanWithItsLabel(t *testing.T) {
	d := &diag.Diagnostic{
		Message:  "the schema broke",
		Location: "api/v1/schema.json:12",
		Snippet:  &diag.Snippet{Line: 12, Text: `    "type": "string"`, Column: 13, Width: 8, Label: "was an integer"},
		Helps:    []string{"run `capstan make:version v2 Greeting`"},
	}

	matchSnapshot(t, rendered(d, false))
}

func TestAWideLineNumberWidensTheGutter(t *testing.T) {
	d := &diag.Diagnostic{Message: "m", Location: "f:1000", Snippet: &diag.Snippet{Line: 1000, Text: "x", Column: 1, Width: 1}}

	matchSnapshot(t, rendered(d, false))
}

func TestColourPaintsTheErrorRedTheMarksBlueAndTheHelpCyan(t *testing.T) {
	matchSnapshot(t, rendered(full(), true))
}

func TestColourPaintsTheSnippetCaretsAndLabelRed(t *testing.T) {
	d := &diag.Diagnostic{
		Message:  "the schema broke",
		Location: "api/v1/schema.json:12",
		Snippet:  &diag.Snippet{Line: 12, Text: `    "type": "string"`, Column: 13, Width: 8, Label: "was an integer"},
	}

	matchSnapshot(t, rendered(d, true))
}

func TestAPlainErrorWithColourPaintsOnlyTheErrorWord(t *testing.T) {
	matchSnapshot(t, rendered(errors.New("boom"), true))
}

func TestTheOneLineFormReadsAsTheMessageThenTheCause(t *testing.T) {
	d := &diag.Diagnostic{Message: "cannot read", Cause: errors.New("disk full")}

	if got, want := d.Error(), "cannot read: disk full"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if !errors.Is(d, d.Cause) {
		t.Error("the cause is not reachable through errors.Is")
	}
}

func TestAnUsageErrorCarriesTheUsageLineAsItsOnlyHelp(t *testing.T) {
	matchSnapshot(t, rendered(diag.Usage("missing name", "make:thing NAME"), false))
}

func TestAFlagTypedBeforeIsReplacedByTheFreePortInTheSuggestedCommand(t *testing.T) {
	for _, typed := range [][]string{
		{"run", "--health-port=8081", "--local"},
		{"run", "--health-port", "8081", "--local"},
		{"run", "-health-port=8081", "--local"},
	} {
		d := diag.PortInUse(typed, 8081, "health-port")

		help := d.Helps[0]
		if !strings.HasPrefix(help, "run the same command with a free port: capstan run --local --health-port=") || strings.Contains(help, "8081") {
			t.Errorf("%v: help = %q", typed, help)
		}
	}
}

func TestAWriterThatIsNotATerminalGetsNoColour(t *testing.T) {
	if diag.Color(&bytes.Buffer{}) {
		t.Error("a buffer got colour")
	}
}

func TestAMinimalDiagnosticWithColourPaintsOnlyTheErrorWord(t *testing.T) {
	matchSnapshot(t, rendered(&diag.Diagnostic{Message: "nothing to do"}, true))
}

func TestAWrappedDiagnosticWithColourIsPaintedLikeTheDiagnostic(t *testing.T) {
	wrapped := fmt.Errorf("migrate: %w", &diag.Diagnostic{Message: "bad flag", Helps: []string{"usage: migrate"}})

	matchSnapshot(t, rendered(wrapped, true))
}

func TestAMultiLineNoteWithColourKeepsItsAlignment(t *testing.T) {
	d := &diag.Diagnostic{Message: "m", Notes: []string{"with two versions, the API server calls the operator\nto convert each object"}}

	matchSnapshot(t, rendered(d, true))
}
