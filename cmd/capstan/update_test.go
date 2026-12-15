package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runCheck(t *testing.T) string {
	t.Helper()
	stderr, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stderr.Close() }()

	checkForUpdate(stderr)

	out, _ := os.ReadFile(stderr.Name())
	return string(out)
}

func TestTheNoticeNamesTheNewReleaseAndTheSecondRunMakesNoRequest(t *testing.T) {
	r := serveReleases(t, "v0.2.0", nil)
	useReleases(t, r, "v0.1.0")

	first := runCheck(t)
	second := runCheck(t)

	want := "Update available: v0.1.0 -> v0.2.0. Run \"capstan self-update\".\n"
	if first != want || second != want {
		t.Errorf("notices = %q and %q, want %q twice", first, second, want)
	}
	if hits := r.hits.Load(); hits != 1 {
		t.Errorf("requests = %d, want 1", hits)
	}
}

func TestAStaleCacheIsRefreshedAndTheFreshAnswerDecidesTheNotice(t *testing.T) {
	r := serveReleases(t, "v0.3.0", nil)
	cache := useReleases(t, r, "v0.1.0")
	file := filepath.Join(cache, "capstan", "latest.json")
	writeCache(file, updateCache{Latest: "v0.1.0", CheckedAt: time.Now().Add(-48 * time.Hour)})

	out := runCheck(t)

	if !strings.Contains(out, "v0.1.0 -> v0.3.0") {
		t.Errorf("notice = %q", out)
	}
	if got := readCache(file); got.Latest != "v0.3.0" || time.Since(got.CheckedAt) > time.Minute {
		t.Errorf("cache = %+v", got)
	}
}

func TestNoNoticeWhenTheInstalledReleaseIsTheLatest(t *testing.T) {
	r := serveReleases(t, "v0.1.0", nil)
	useReleases(t, r, "v0.1.0")

	if out := runCheck(t); out != "" {
		t.Errorf("notice = %q", out)
	}
}

func TestNoNoticeWhenTheInstalledReleaseIsNewerThanTheLatest(t *testing.T) {
	r := serveReleases(t, "v0.1.0", nil)
	useReleases(t, r, "v0.10.0")

	if out := runCheck(t); out != "" {
		t.Errorf("notice = %q", out)
	}
}

func TestVersionsCompareAsSemverNotAsText(t *testing.T) {
	r := serveReleases(t, "v0.10.0", nil)
	useReleases(t, r, "v0.9.0")

	if out := runCheck(t); !strings.Contains(out, "v0.9.0 -> v0.10.0") {
		t.Errorf("notice = %q", out)
	}
}

func TestTheCheckIsSkippedByTheEnvironmentAndByUnknownVersions(t *testing.T) {
	tests := map[string]struct{ env, value, installed string }{
		"opt out": {skipUpdateCheckEnv, "1", "v0.1.0"},
		"CI":      {"CI", "true", "v0.1.0"},
		"dev":     {"X", "", "dev"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := serveReleases(t, "v0.2.0", nil)
			useReleases(t, r, tt.installed)
			t.Setenv(tt.env, tt.value)

			out := runCheck(t)

			if out != "" || r.hits.Load() != 0 {
				t.Errorf("notice = %q, requests = %d", out, r.hits.Load())
			}
		})
	}
}

func TestAFailingServerPrintsNothingAndIsNotAskedAgainToday(t *testing.T) {
	r := serveReleases(t, "", nil)
	useReleases(t, r, "v0.1.0")

	first := runCheck(t)
	second := runCheck(t)

	if first != "" || second != "" || r.hits.Load() != 1 {
		t.Errorf("notices = %q, %q, requests = %d", first, second, r.hits.Load())
	}
}

func TestASlowServerDoesNotHoldTheCommandBack(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		select {
		case <-req.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(slow.Close)
	useReleases(t, &releases{server: slow}, "v0.1.0")
	shortTimeout(t)

	start := time.Now()
	out := runCheck(t)

	if out != "" || time.Since(start) > 2*time.Second {
		t.Errorf("notice = %q after %s", out, time.Since(start))
	}
}

func TestTheNoticeIsPlainWhenStderrIsNotATerminal(t *testing.T) {
	r := serveReleases(t, "v0.2.0", nil)
	useReleases(t, r, "v0.1.0")

	if out := runCheck(t); strings.Contains(out, "\x1b[") {
		t.Errorf("notice has colour codes: %q", out)
	}
}
