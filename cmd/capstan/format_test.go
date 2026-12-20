package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/process"
)

var timing = regexp.MustCompile(`(?m)  \d+(\.\d+)?(ms|s)$`)

type fmtRule struct {
	prefix string
	result *process.Result
}

type fakeTools struct {
	root  string
	rules []fmtRule
	calls []string
}

func (f *fakeTools) Run(cmd *process.Command) (*process.Result, error) {
	line := strings.ReplaceAll(cmd.String(), f.root, "<root>")
	f.calls = append(f.calls, line)
	for _, rule := range f.rules {
		if strings.HasPrefix(line, rule.prefix) {
			return rule.result, nil
		}
	}

	return nil, process.ErrNotFaked
}

func recorded(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "fmt", name))
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func ok(output string) *process.Result { return &process.Result{Output: output} }

func exited(code int, output string) *process.Result {
	return &process.Result{ExitCode: code, Output: output}
}

func onPath(string) (string, error) { return "/usr/bin/golangci-lint", nil }

func notOnPath(string) (string, error) { return "", exec.ErrNotFound }

func formatWith(t *testing.T, check bool, lookPath func(string) (string, error), rules ...fmtRule) (int, string) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("testdata", "fmt", "project"))
	if err != nil {
		t.Fatal(err)
	}
	tools := &fakeTools{root: root, rules: rules}
	runner := process.New(process.Options{BasePath: root})
	runner.Fake(tools)
	var out, errs bytes.Buffer
	f := formatter{root: root, check: check, runner: runner, lookPath: lookPath, out: console.New(strings.NewReader(""), &out, &errs)}

	code := f.run(context.Background())

	text := timing.ReplaceAllString(fmt.Sprintf("exit %d\n\n-- stdout --\n%s\n-- stderr --\n%s\n-- commands --\n%s\n", code, out.String(), errs.String(), strings.Join(tools.calls, "\n")), "  <time>")
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, text)

	return code, text
}

func versionV2(t *testing.T) fmtRule {
	return fmtRule{"golangci-lint version", ok(recorded(t, "golangci_version_v2.txt"))}
}

func TestFmtFixesAndFormatsThenListsTheFindingsNoToolCouldFixAndFails(t *testing.T) {
	code, _ := formatWith(t, false, onPath,
		versionV2(t),
		fmtRule{"go fix", ok("")},
		fmtRule{"golangci-lint run --fix", exited(1, "")},
		fmtRule{"golangci-lint fmt", ok("")},
		fmtRule{"golangci-lint run", exited(1, recorded(t, "golangci_run_findings.json"))},
	)

	if code != 1 {
		t.Fatalf("code = %d", code)
	}
}

func TestFmtOfACleanProjectExitsZero(t *testing.T) {
	code, _ := formatWith(t, false, onPath,
		versionV2(t),
		fmtRule{"go fix", ok("")},
		fmtRule{"golangci-lint run --fix", ok("")},
		fmtRule{"golangci-lint fmt", ok("")},
		fmtRule{"golangci-lint run", ok(recorded(t, "golangci_run_clean.json"))},
	)

	if code != 0 {
		t.Fatalf("code = %d", code)
	}
}

func TestFmtRunsTheOtherStepsAndFailsWhenGoFixFails(t *testing.T) {
	code, _ := formatWith(t, false, onPath,
		versionV2(t),
		fmtRule{"go fix", &process.Result{ExitCode: 2, ErrorOutput: "go: cannot load packages"}},
		fmtRule{"golangci-lint run --fix", ok("")},
		fmtRule{"golangci-lint fmt", ok("")},
	)

	if code != 1 {
		t.Fatalf("code = %d", code)
	}
}

func TestFmtCheckPrintsWhatWouldChangeAndTheFindingsAndFails(t *testing.T) {
	code, _ := formatWith(t, true, onPath,
		versionV2(t),
		fmtRule{"go fix -diff", exited(1, recorded(t, "go_fix.diff"))},
		fmtRule{"golangci-lint fmt --diff", exited(1, recorded(t, "golangci_fmt.diff"))},
		fmtRule{"golangci-lint run", exited(1, recorded(t, "golangci_run_findings.json"))},
	)

	if code != 1 {
		t.Fatalf("code = %d", code)
	}
}

func TestFmtCheckFailsWhenOnlyTheFormattingWouldChange(t *testing.T) {
	code, _ := formatWith(t, true, onPath,
		versionV2(t),
		fmtRule{"go fix -diff", ok("")},
		fmtRule{"golangci-lint fmt --diff", exited(1, recorded(t, "golangci_fmt.diff"))},
		fmtRule{"golangci-lint run", ok(recorded(t, "golangci_run_clean.json"))},
	)

	if code != 1 {
		t.Fatalf("code = %d", code)
	}
}

func TestFmtCheckOfACleanProjectWritesNothingAndExitsZero(t *testing.T) {
	code, text := formatWith(t, true, onPath,
		versionV2(t),
		fmtRule{"go fix -diff", ok("")},
		fmtRule{"golangci-lint fmt --diff", ok("")},
		fmtRule{"golangci-lint run", ok(recorded(t, "golangci_run_clean.json"))},
	)

	if code != 0 || strings.Contains(text, "run --fix") || strings.Contains(text, "go fix ./...") {
		t.Fatalf("code = %d\n%s", code, text)
	}
}

func TestFmtWithoutGolangciLintRunsGoFixAndGofmtOnTheModuleFilesOnly(t *testing.T) {
	code, _ := formatWith(t, false, notOnPath,
		fmtRule{"go fix", ok("")},
		fmtRule{"gofmt -w", ok("")},
	)

	if code != 0 {
		t.Fatalf("code = %d", code)
	}
}

func TestFmtCheckWithoutGolangciLintListsTheFilesGofmtWouldChange(t *testing.T) {
	code, _ := formatWith(t, true, notOnPath,
		fmtRule{"go fix -diff", exited(1, recorded(t, "go_fix.diff"))},
		fmtRule{"gofmt -l", ok("<root>/a.go\n")},
	)

	if code != 1 {
		t.Fatalf("code = %d", code)
	}
}

func TestFmtWithoutGolangciLintFailsWhenGofmtFails(t *testing.T) {
	code, _ := formatWith(t, false, notOnPath,
		fmtRule{"go fix", ok("")},
		fmtRule{"gofmt -w", &process.Result{ExitCode: 2, ErrorOutput: "a.go:1:1: expected 'package'"}},
	)

	if code != 1 {
		t.Fatalf("code = %d", code)
	}
}

func TestFmtWithAGolangciLintThatDoesNotRunFallsBackToGoFixAndGofmt(t *testing.T) {
	code, _ := formatWith(t, false, onPath,
		fmtRule{"golangci-lint version", &process.Result{ExitCode: 1, ErrorOutput: "mise ERROR golangci-lint is not provided by the active go"}},
		fmtRule{"go fix", ok("")},
		fmtRule{"gofmt -w", ok("")},
	)

	if code != 0 {
		t.Fatalf("code = %d", code)
	}
}

func TestFmtWithAGolangciLintOlderThanV2SaysTheConfigIsV2AndStops(t *testing.T) {
	code, text := formatWith(t, false, onPath,
		fmtRule{"golangci-lint version", ok(recorded(t, "golangci_version_v1.txt"))},
	)

	if code != 1 || strings.Contains(text, "go fix") {
		t.Fatalf("code = %d\n%s", code, text)
	}
}

func TestFmtTakesCheckAndNoArgument(t *testing.T) {
	opts, err := parseFmtFlags([]string{"--check"})
	if err != nil || !opts.check {
		t.Fatalf("opts=%+v err=%v", opts, err)
	}
	opts, err = parseFmtFlags(nil)
	if err != nil || opts.check {
		t.Fatalf("opts=%+v err=%v", opts, err)
	}
	for _, args := range [][]string{{"extra"}, {"--nope"}} {
		if _, err := parseFmtFlags(args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestFmtRewritesAnUnformattedFileAndGoFixPatternAndCheckFailsBeforeAndPassesAfter(t *testing.T) {
	root := t.TempDir()
	copyTo(t, filepath.Join("testdata", "fmt", "tiny", "go.mod"), filepath.Join(root, "go.mod"))
	copyTo(t, filepath.Join("testdata", "fmt", "tiny", "main.go.txt"), filepath.Join(root, "main.go"))
	runner := process.New(process.Options{BasePath: root}).Env("GOWORK", "off")
	var out, errs bytes.Buffer
	format := func(check bool) int {
		out.Reset()
		errs.Reset()
		f := formatter{root: root, check: check, runner: runner, lookPath: exec.LookPath, out: console.New(strings.NewReader(""), &out, &errs)}

		return f.run(context.Background())
	}

	if code := format(true); code != 1 {
		t.Fatalf("check before: code = %d\n%s%s", code, out.String(), errs.String())
	}
	if code := format(false); code != 0 {
		t.Fatalf("fmt: code = %d\n%s%s", code, out.String(), errs.String())
	}
	if code := format(true); code != 0 {
		t.Fatalf("check after: code = %d\n%s%s", code, out.String(), errs.String())
	}

	got, err := os.ReadFile(filepath.Join(root, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, string(got))
}

func copyTo(t *testing.T, from, to string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFmtCheckWithoutGolangciLintKeepsAPathWithASpaceInOneLine(t *testing.T) {
	_, out := formatWith(t, true, notOnPath,
		fmtRule{"go fix -diff", exited(1, recorded(t, "go_fix.diff"))},
		fmtRule{"gofmt -l", ok("<root>/my file.go\n")},
	)

	if !strings.Contains(out, "my file.go") || !strings.Contains(out, "1 file would change") {
		t.Errorf("got:\n%s", out)
	}
}
