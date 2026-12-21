package operator

import (
	"bytes"
	"errors"
	"github.com/gkampitakis/go-snaps/snaps"
	"k8s.io/client-go/rest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/terminal"
	"github.com/capstan-operator/capstan/internal/ui"
)

var railTimes = regexp.MustCompile(`(?m)( +)(\d+(\.\d+)?(ms|s)|\d+m \d+s)$`)

func scriptedRun(t *testing.T, screen *bytes.Buffer, rail *ui.Rail, setup clusterSetup, args ...string) (string, error) {
	t.Helper()
	defer ui.Activate(rail)()
	var stdout, stderr bytes.Buffer
	c := console.New(strings.NewReader(""), &stdout, &stderr)
	c.Args = args
	err := apply{applyOptions}.runWith(t.Context(), c, setup)
	rail.Close()

	return railTimes.ReplaceAllString(terminal.StripEscapes(screen.String()), "  <time>") + "STDOUT\n" + stdout.String(), err
}

func TestAFullFormRunDrawsEachSectionAndAnsweredPromptOnTheRail(t *testing.T) {
	var screen bytes.Buffer
	rail := ui.NewRail(&screen, 80).Script(
		[]string{"down", "enter"},
		[]string{"n", "enter"},
		[]string{"enter"},
		[]string{"enter"},
		[]string{"enter"},
		[]string{"fast", "enter"},
		[]string{"enter"},
		[]string{"down", "space", "enter"},
		[]string{"3", "enter"},
	)

	got, err := scriptedRun(t, &screen, rail, clusterSetup{dir: t.TempDir(), restCfg: noCluster}, "Database", "orders", "-n", "db", "--dry-run", "--set", "storage.size=1Gi")

	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	snaps.WithConfig(snaps.Raw(), snaps.Filename("apply_rail_test")).MatchSnapshot(t, got)
}

func TestApplyAndWaitDrawTheTaskLinesOnTheRailAndAWarningForTheCELMessage(t *testing.T) {
	a := newClusterApply(t)
	var screen bytes.Buffer
	rail := ui.NewRail(&screen, 80).Script(
		[]string{"1", "enter"},
		[]string{"n", "enter"},
		[]string{"enter"},
		[]string{"enter"},
		[]string{"enter"},
		[]string{"enter"},
		[]string{"enter"},
	)
	a.conditionAfter(t, 400*time.Millisecond, "railed", "True", "Ready", "")
	setup := clusterSetup{dir: a.dir, restCfg: func(clusterFlags) (*rest.Config, error) { return a.cfg, nil }}

	got, err := scriptedRun(t, &screen, rail, setup, "Database", "railed", "-n", "db", "--set", "storage.class=fast", "--set", "storage.size=1Gi")

	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	snaps.WithConfig(snaps.Raw(), snaps.Filename("apply_rail_test")).MatchSnapshot(t, got)
}

func TestCancellingTheAddAnotherQuestionStopsTheFormInsteadOfMovingOn(t *testing.T) {
	var screen bytes.Buffer
	rail := ui.NewRail(&screen, 80).Script(
		[]string{"n", "enter"},
		[]string{"n", "enter"},
		[]string{"esc"},
	)

	got, err := scriptedRun(t, &screen, rail, clusterSetup{dir: t.TempDir(), restCfg: noCluster}, "Database", "orders", "-n", "db", "--dry-run",
		"--set", "engine=mysql", "--set", "replicas=2", "--set", "storage.class=fast", "--set", "storage.size=1Gi", "--set", "tags=a", "--set", "labels.a=b")

	if !errors.Is(err, ui.ErrCancelled) {
		t.Fatalf("got %v\n%s", err, got)
	}
	if !strings.Contains(got, "Add a schema?") {
		t.Errorf("the form never reached the list question:\n%s", got)
	}
}
