package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/capstan-operator/capstan/console"
)

type offer struct {
	stdout, stderr string
	updated        bool
	updates        int
}

func (o offer) String() string {
	return fmt.Sprintf("stdout:\n%s\nstderr:\n%s\nupdated: %v\nself-update runs: %d\n", o.stdout, o.stderr, o.updated, o.updates)
}

func offered(t *testing.T, interactive bool, answer string, updateCode int) offer {
	t.Helper()
	var out, errOut bytes.Buffer
	c := console.New(strings.NewReader(answer), &out, &errOut)
	var got offer
	got.updated = offerUpdate(c, interactive, func() int {
		got.updates++

		return updateCode
	})
	got.stdout, got.stderr = out.String(), errOut.String()

	return got
}

func TestOnATerminalAnsweringNoKeepsTheBinaryAndContinues(t *testing.T) {
	useReleases(t, serveReleases(t, "v0.2.0", nil), "v0.1.0")

	matchSnapshot(t, offered(t, true, "n\n", 0).String())
}

func TestOnATerminalAnsweringYesRunsTheSelfUpdateAndContinues(t *testing.T) {
	useReleases(t, serveReleases(t, "v0.2.0", nil), "v0.1.0")

	matchSnapshot(t, offered(t, true, "y\n", 0).String())
}

func TestOnATerminalAnEmptyAnswerDoesNotUpdate(t *testing.T) {
	useReleases(t, serveReleases(t, "v0.2.0", nil), "v0.1.0")

	if got := offered(t, true, "\n", 0); got.updates != 0 || got.updated {
		t.Errorf("got %+v", got)
	}
}

func TestAFailedSelfUpdateLetsTheCommandContinueWithTheOldBinary(t *testing.T) {
	useReleases(t, serveReleases(t, "v0.2.0", nil), "v0.1.0")

	if got := offered(t, true, "y\n", 1); got.updates != 1 || got.updated {
		t.Errorf("got %+v", got)
	}
}

func TestWithoutATerminalTheNoticeIsOneLineOnStderrAndNothingIsAsked(t *testing.T) {
	useReleases(t, serveReleases(t, "v0.2.0", nil), "v0.1.0")

	matchSnapshot(t, offered(t, false, "y\n", 0).String())
}

func TestNothingIsSaidWhenTheInstalledReleaseIsTheLatestEvenOnATerminal(t *testing.T) {
	useReleases(t, serveReleases(t, "v0.1.0", nil), "v0.1.0")

	matchSnapshot(t, offered(t, true, "y\n", 0).String())
}

func TestCIPrintsNothingAndAsksNothingEvenWhenAReleaseIsNewer(t *testing.T) {
	r := serveReleases(t, "v0.2.0", nil)
	useReleases(t, r, "v0.1.0")
	t.Setenv("CI", "true")

	got := offered(t, true, "y\n", 0)

	if got.String() != (offer{}).String() || r.hits.Load() != 0 {
		t.Errorf("got %+v, requests = %d", got, r.hits.Load())
	}
}

func TestTheOptOutPrintsNothingAsksNothingAndMakesNoRequest(t *testing.T) {
	r := serveReleases(t, "v0.2.0", nil)
	useReleases(t, r, "v0.1.0")
	t.Setenv(skipUpdateCheckEnv, "0")

	got := offered(t, true, "y\n", 0)

	if got.String() != (offer{}).String() || r.hits.Load() != 0 {
		t.Errorf("got %+v, requests = %d", got, r.hits.Load())
	}
}

func TestNewAfterAYesStopsWithTheHintToRunItAgainAndCreatesNothing(t *testing.T) {
	useReleases(t, serveReleases(t, "v0.2.0", nil), "v0.1.0")
	t.Chdir(t.TempDir())
	var out, errOut bytes.Buffer
	c := console.New(strings.NewReader("y\n"), &out, &errOut)
	updates := 0
	swap(t, &updateNow, func() int { updates++; return 0 })

	code := newProject([]string{"demo"}, newFlags{}, c, true)

	if _, err := os.Stat("demo"); err == nil {
		t.Error("the project folder was created")
	}
	matchSnapshot(t, fmt.Sprintf("code: %d\nself-update runs: %d\nstdout:\n%s\nstderr:\n%s", code, updates, out.String(), errOut.String()))
}

func TestOnlyNewListAndBareCapstanLookForARelease(t *testing.T) {
	tests := map[string]struct {
		args []string
		hits int32
	}{
		"bare capstan": {[]string{}, 1},
		"list":         {[]string{"list"}, 1},
		"version":      {[]string{"version"}, 0},
		"completion":   {[]string{"completion", "bash"}, 0},
		"help":         {[]string{"--help"}, 0},
		"self-update":  {[]string{"self-update", "extra"}, 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := serveReleases(t, "v0.2.0", nil)
			useReleases(t, r, "v0.1.0")
			t.Chdir(t.TempDir())

			run(tt.args)

			if hits := r.hits.Load(); hits != int32(tt.hits) {
				t.Errorf("requests = %d, want %d", hits, tt.hits)
			}
		})
	}
}
