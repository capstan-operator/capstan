package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/internal/envtest"
)

type goTestRun struct {
	args []string
	env  []string
}

func replayStream(t *testing.T, stream string, code int, run *goTestRun) goTestFunc {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "stream", stream+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}

	return func(_ context.Context, _ string, env, args []string, stdout, _ io.Writer) (int, error) {
		run.args, run.env = args, env
		_, err := stdout.Write(data)

		return code, err
	}
}

func replay(t *testing.T, stream string, code int, opts testOptions) string {
	t.Helper()
	var out bytes.Buffer
	deps := testDeps{
		goTest: replayStream(t, stream, code, &goTestRun{}),
		out:    console.New(strings.NewReader(""), &out, &out),
	}
	got, err := streamTests(context.Background(), opts, t.TempDir(), nil, deps)
	if err != nil || got != code {
		t.Fatalf("code=%d err=%v", got, err)
	}

	return out.String()
}

func TestGoTestArgumentsFollowEachCombinationOfFlags(t *testing.T) {
	var lines []string
	for _, args := range [][]string{
		nil,
		{"--filter", "TestOrders"},
		{"--parallel", "2"},
		{"--coverage"},
		{"--filter=Orders", "--parallel=4", "--coverage"},
		{"./controllers/...", "./webhooks"},
		{"--coverage", "./controllers", "--", "-race", "-count=1"},
		{"--", "-v", "-timeout", "30s"},
	} {
		opts, err := parseTestFlags(args)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		lines = append(lines, "capstan test "+strings.Join(args, " ")+"\n  go "+strings.Join(opts.goTestArgs(), " "))
	}

	matchSnapshot(t, strings.Join(lines, "\n"))
}

func TestTestRejectsANegativeParallelAndAnUnknownFlag(t *testing.T) {
	for _, args := range [][]string{{"--parallel=-1"}, {"--nope"}} {
		if _, err := parseTestFlags(args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestAPassingStreamShowsOneLinePerPackageAndTheSummary(t *testing.T) {
	matchSnapshot(t, replay(t, "passing", 0, testOptions{coverage: true}))
}

func TestAFailingStreamShowsOnlyTheOutputOfTheFailingTest(t *testing.T) {
	out := replay(t, "mixed", 1, testOptions{})

	if strings.Contains(out, "--- PASS") {
		t.Fatalf("output of a passing test shown:\n%s", out)
	}
	matchSnapshot(t, out)
}

func TestASkippingStreamCountsTheSkippedTests(t *testing.T) {
	matchSnapshot(t, replay(t, "skipping", 0, testOptions{}))
}

func TestABuildErrorIsShownWithItsCompilerMessage(t *testing.T) {
	matchSnapshot(t, replay(t, "broken", 1, testOptions{}))
}

func TestTheDownloadLineAppearsOnlyWhenTheDownloadStarts(t *testing.T) {
	project := t.TempDir()
	source := "package x_test\n\nimport _ \"" + strings.Trim(operatortestImport, `"`) + "\"\n"
	if err := os.WriteFile(filepath.Join(project, "x_test.go"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		download bool
		want     bool
	}{{"download", true, true}, {"cached", false, false}} {
		var out bytes.Buffer
		run := &goTestRun{}
		deps := testDeps{
			assets: func(_ context.Context, opts envtest.Options) (string, error) {
				if tc.download {
					opts.OnDownload("1.35.2")
				}
				return "/assets/bin", nil
			},
			goTest: replayStream(t, "passing", 0, run),
			out:    console.New(strings.NewReader(""), &out, &out),
		}

		if _, err := runTests(context.Background(), testOptions{}, project, deps); err != nil {
			t.Fatal(err)
		}

		got := strings.Contains(out.String(), "Downloading Kubernetes 1.35.2 test binaries (once)")
		if got != tc.want {
			t.Errorf("%s: download line shown = %v:\n%s", tc.name, got, out.String())
		}
		if !hasEnv(run.env, "KUBEBUILDER_ASSETS=/assets/bin") {
			t.Errorf("%s: child env lacks KUBEBUILDER_ASSETS", tc.name)
		}
	}
}

func TestAProjectWithoutOperatortestNeverAsksForTheBinaries(t *testing.T) {
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "x_test.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := &goTestRun{}
	var out bytes.Buffer
	deps := testDeps{
		assets: func(context.Context, envtest.Options) (string, error) {
			t.Error("assets requested")
			return "", nil
		},
		goTest: replayStream(t, "passing", 0, run),
		out:    console.New(strings.NewReader(""), &out, &out),
	}

	if _, err := runTests(context.Background(), testOptions{}, project, deps); err != nil {
		t.Fatal(err)
	}
}

func TestADownloadFailureStopsBeforeGoTestRuns(t *testing.T) {
	project := t.TempDir()
	source := "package x_test\n\nimport _ \"" + strings.Trim(operatortestImport, `"`) + "\"\n"
	if err := os.WriteFile(filepath.Join(project, "x_test.go"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	deps := testDeps{
		assets: func(context.Context, envtest.Options) (string, error) { return "", errors.New("offline") },
		goTest: func(context.Context, string, []string, []string, io.Writer, io.Writer) (int, error) {
			t.Error("go test started")
			return 0, nil
		},
		out: console.New(strings.NewReader(""), io.Discard, io.Discard),
	}

	if _, err := runTests(context.Background(), testOptions{}, project, deps); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("err = %v", err)
	}
}

func TestOperatortestIsFoundOnlyInTestFilesOutsideTestdata(t *testing.T) {
	project := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		full := filepath.Join(project, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.go", "package main\n\nimport "+operatortestImport+"\n")
	write("testdata/x_test.go", "package x\n\nimport "+operatortestImport+"\n")
	if usesOperatortest(project) {
		t.Fatal("found in a non-test file or in testdata")
	}

	write("controllers/orders_test.go", "package controllers\n\nimport "+operatortestImport+"\n")
	if !usesOperatortest(project) {
		t.Fatal("not found in a nested test file")
	}
}

func hasEnv(env []string, entry string) bool {
	for _, e := range env {
		if e == entry {
			return true
		}
	}

	return false
}

func copyModule(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "gotest", name))); err != nil {
		t.Fatal(err)
	}

	return dir
}

func TestCapstanTestRunsATinyModuleAndExitsZero(t *testing.T) {
	out, code := operatorIn(t, copyModule(t, "tiny"), []string{"GOWORK=off"}, "test")

	if code != 0 || !strings.Contains(out, "PASS  example.com/tiny") || !strings.Contains(out, "│ Total") {
		t.Fatalf("capstan test (%d):\n%s", code, out)
	}
}

func TestCapstanTestExitsOneAndShowsTheFailureWhenATestFails(t *testing.T) {
	out, code := operatorIn(t, copyModule(t, "mixed"), []string{"GOWORK=off"}, "test", "--filter", "Total")

	if code != 1 || !strings.Contains(out, "FAIL  example.com/mixed/bad") || !strings.Contains(out, "total = 3, want 4") {
		t.Fatalf("capstan test (%d):\n%s", code, out)
	}
}

func TestCapstanTestExitsOneAndShowsTheCompilerMessageOnABuildError(t *testing.T) {
	out, code := operatorIn(t, copyModule(t, "broken"), []string{"GOWORK=off"}, "test")

	if code != 1 || !strings.Contains(out, "Build errors:") || !strings.Contains(out, "cannot use") {
		t.Fatalf("capstan test (%d):\n%s", code, out)
	}
}

func TestSlowestTestsLineUpWhenMillisecondsMeetSeconds(t *testing.T) {
	matchSnapshot(t, replay(t, "slow", 0, testOptions{}))
}

func TestDurationsUnderASecondAreWholeMillisecondsAndLongerOnesHaveTwoDecimals(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0ms", 656 * time.Millisecond: "656ms", time.Second: "1.00s", 5910 * time.Millisecond: "5.91s", 65 * time.Second: "1m 5s"} {
		if got := formatDuration(d); got != want {
			t.Errorf("formatDuration(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestACachedPackageSaysCachedAndTheTotalCountsOnlyThePackagesThatRan(t *testing.T) {
	matchSnapshot(t, replay(t, "cachedmixed", 0, testOptions{coverage: true}))
}

func TestWhenEveryPackageIsCachedTheTotalSaysSo(t *testing.T) {
	matchSnapshot(t, replay(t, "cached", 0, testOptions{}))
}

func TestAPatternThatMatchesNoPackageGivesOneDiagnosticAndNoTable(t *testing.T) {
	var out bytes.Buffer
	deps := testDeps{
		goTest: replayStream(t, "nopackage", 1, &goTestRun{}),
		out:    console.New(strings.NewReader(""), &out, &out),
	}

	_, err := streamTests(context.Background(), testOptions{packages: []string{"./nothere"}}, t.TempDir(), nil, deps)

	var rendered bytes.Buffer
	diag.Render(&rendered, err, false)
	if out.Len() != 0 {
		t.Fatalf("output before the diagnostic:\n%s", out.String())
	}
	matchSnapshot(t, rendered.String())
}

func TestCapstanTestOutsideAGoModuleSaysItIsNotInAProject(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), []string{"GOWORK=off"}, "test")

	if code != 1 || !strings.Contains(out, "not in a capstan project") || strings.Contains(out, "go.mod file not found") {
		t.Fatalf("capstan test (%d):\n%s", code, out)
	}
}

func TestCapstanTestWithAMissingPackageNamesThePattern(t *testing.T) {
	out, code := operatorIn(t, copyModule(t, "tiny"), []string{"GOWORK=off"}, "test", "./nothere")

	if code != 1 || !strings.Contains(out, "no package matches ./nothere") || strings.Contains(out, "Build errors") || strings.Contains(out, "│") {
		t.Fatalf("capstan test (%d):\n%s", code, out)
	}
}
