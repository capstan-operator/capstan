package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/internal/ui"
	"github.com/capstan-operator/capstan/process"
)

const (
	golangciLint   = "golangci-lint"
	lintInstall    = "brew install golangci-lint"
	fmtToolTimeout = 10 * time.Minute
)

var lintVersionLine = regexp.MustCompile(`version v?(\d+)\.(\d+)`)

type fmtOptions struct {
	check bool
}

func newFmtCommand(opts *fmtOptions, run func()) *cobra.Command {
	*opts = fmtOptions{}
	cmd := &cobra.Command{
		Use:   "fmt",
		Short: "Fix and format the project",
		Long:  "Fix and format the project with go fix and golangci-lint.",
		Example: `  capstan fmt
  capstan fmt --check`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageExit(diag.Usage(fmt.Sprintf("unexpected argument %q", args[0]), usageOf(cmd)))
			}

			return nil
		},
		Run: func(*cobra.Command, []string) { run() },
	}
	cmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return usageExit(diag.Usage(err.Error(), usageOf(cmd)))
	})
	cmd.Flags().BoolVar(&opts.check, "check", false, "write nothing, print what would change and exit non-zero if anything would")

	return cmd
}

func fmtCommand(code *int) *cobra.Command {
	var opts fmtOptions
	cmd := newFmtCommand(&opts, func() { *code = runFmtCommand(opts) })
	cmd.GroupID = cliGroup

	return cmd
}

func parseFmtFlags(args []string) (fmtOptions, error) {
	var opts fmtOptions
	err := execute(newFmtCommand(&opts, func() {}), args)

	return opts, err
}

func runFmtCommand(opts fmtOptions) int {
	root, err := findRoot()
	if err != nil {
		fail(err)
		return 1
	}
	runner := process.New(process.Options{BasePath: root}).Timeout(fmtToolTimeout)
	if !inWorkspace(root) {
		runner = runner.Env("GOWORK", "off")
	}
	f := formatter{root: root, check: opts.check, runner: runner, lookPath: exec.LookPath, out: stdio()}
	defer ui.StartRail(f.out).Close()

	return f.run(context.Background())
}

type formatter struct {
	root     string
	check    bool
	runner   *process.Runner
	lookPath func(string) (string, error)
	out      *console.Console
}

type lintIssue struct {
	FromLinter string
	Text       string
	Pos        struct {
		Filename string
		Line     int
		Column   int
	}
}

func (f formatter) run(ctx context.Context) int {
	lint, err := f.detectLint(ctx)
	switch {
	case errors.Is(err, errLintOld):
		ui.Errorf(f.out, "%s", err)
		return 1
	case err != nil:
		ui.Warnf(f.out, "%s", err)
		return f.withoutLint(ctx)
	case lint:
		return f.withLint(ctx)
	}

	return f.withoutLint(ctx)
}

var errLintOld = errors.New("the .golangci.yml is v2 format and this golangci-lint is older than v2: install v2 with `" + lintInstall + "`")

func (f formatter) detectLint(ctx context.Context) (bool, error) {
	if _, err := f.lookPath(golangciLint); err != nil {
		return false, errors.New(golangciLint + " is not on PATH")
	}
	res, err := f.runner.Run(ctx, golangciLint, "version")
	if err != nil || res.Failed() {
		return false, errors.New(golangciLint + " does not run: " + firstLine(output(res, err)))
	}
	match := lintVersionLine.FindStringSubmatch(res.Output)
	if match == nil {
		return false, errors.New("cannot read the version of " + golangciLint + ": " + firstLine(res.Output))
	}
	if major, _ := strconv.Atoi(match[1]); major < 2 {
		return false, fmt.Errorf("%w (found v%s.%s)", errLintOld, match[1], match[2])
	}

	return true, nil
}

func (f formatter) withLint(ctx context.Context) int {
	if f.check {
		return f.checkWithLint(ctx)
	}
	failed := false
	failed = f.step(ctx, "go fix", "go", "fix", "./...") || failed
	failed = f.fixStep(ctx) || failed
	failed = f.step(ctx, "golangci-lint fmt", golangciLint, "fmt") || failed
	if failed {
		return 1
	}

	return f.report(ctx)
}

func (f formatter) checkWithLint(ctx context.Context) int {
	changed := f.diffStep(ctx, "go fix -diff", "go", "fix", "-diff", "./...")
	changed = f.diffStep(ctx, "golangci-lint fmt --diff", golangciLint, "fmt", "--diff") || changed
	findings := f.report(ctx)
	if changed {
		return 1
	}

	return findings
}

func (f formatter) withoutLint(ctx context.Context) int {
	defer ui.Linef(f.out, "install golangci-lint for the full run: %s", lintInstall)
	files, err := goFiles(f.root)
	if err != nil {
		ui.Errorf(f.out, "cannot list the Go files: %s", err)
		return 1
	}
	if f.check {
		changed := f.diffStep(ctx, "go fix -diff", "go", "fix", "-diff", "./...")
		task := ui.Begin(f.out, "gofmt -l")
		listed, err := f.run1(ctx, "gofmt", append([]string{"-l"}, files...)...)
		if err != nil {
			task.Fail()
			ui.Errorf(f.out, "%s", firstLine(err.Error()))
			return 1
		}
		unformatted := slices.DeleteFunc(strings.Split(listed, "\n"), func(line string) bool { return strings.TrimSpace(line) == "" })
		if len(unformatted) > 0 {
			task.Warn(fmt.Sprintf("gofmt: %d %s would change", len(unformatted), plural(len(unformatted), "file")))
			ui.Line(f.out, strings.Join(unformatted, "\n"))
		} else {
			task.DoneAs("gofmt: nothing would change")
		}
		if changed || len(unformatted) > 0 {
			return 1
		}

		return 0
	}
	failed := f.step(ctx, "go fix", "go", "fix", "./...")
	if len(files) > 0 {
		failed = f.step(ctx, "gofmt -w", "gofmt", append([]string{"-w"}, files...)...) || failed
	}
	if failed {
		return 1
	}

	return 0
}

func (f formatter) run1(ctx context.Context, program string, args ...string) (string, error) {
	res, err := f.runner.Run(ctx, program, args...)
	if err != nil {
		return "", err
	}
	if res.Failed() {
		return "", errors.New(output(res, nil))
	}

	return res.Output, nil
}

func (f formatter) step(ctx context.Context, label, program string, args ...string) bool {
	task := ui.Begin(f.out, label)
	res, err := f.runner.Run(ctx, program, args...)
	if err != nil || res.Failed() {
		task.Fail()
		ui.Errorf(f.out, "%s", output(res, err))
		return true
	}
	task.Done()

	return false
}

func (f formatter) fixStep(ctx context.Context) bool {
	const label = "golangci-lint run --fix"
	task := ui.Begin(f.out, label)
	res, err := f.runner.Run(ctx, golangciLint, "run", "--fix", "--output.text.path=", "--show-stats=false")
	if err != nil || res.ExitCode > 1 {
		task.Fail()
		ui.Errorf(f.out, "%s", output(res, err))
		return true
	}
	task.Done()

	return false
}

func (f formatter) diffStep(ctx context.Context, label, program string, args ...string) bool {
	task := ui.Begin(f.out, label)
	res, err := f.runner.Run(ctx, program, args...)
	if err != nil {
		task.Fail()
		ui.Errorf(f.out, "%s", err)
		return true
	}
	diff := strings.TrimSpace(res.Output)
	if diff == "" && res.Failed() {
		task.Fail()
		ui.Errorf(f.out, "%s", output(res, nil))
		return true
	}
	if diff == "" {
		task.DoneAs(label + ": nothing would change")
		return false
	}
	n := strings.Count(res.Output, "\n--- ") + btoi(strings.HasPrefix(res.Output, "--- "))
	task.Warn(fmt.Sprintf("%s: %d %s would change", label, n, plural(n, "file")))
	ui.Line(f.out, f.pathHeaders(diff))

	return true
}

func (f formatter) pathHeaders(diff string) string {
	lines := strings.Split(diff, "\n")
	kept := lines[:0]
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "diff "):
			continue
		case strings.HasPrefix(line, "--- "):
			line = "--- a/" + f.relative(strings.TrimSuffix(strings.TrimSuffix(line[4:], " (old)"), ".orig"))
		case strings.HasPrefix(line, "+++ "):
			line = "+++ b/" + f.relative(strings.TrimSuffix(line[4:], " (new)"))
		}
		kept = append(kept, line)
	}

	return strings.Join(kept, "\n")
}

func (f formatter) relative(file string) string {
	if rel, err := filepath.Rel(f.root, file); err == nil && filepath.IsAbs(file) && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}

	return strings.TrimPrefix(file, "/")
}

func (f formatter) report(ctx context.Context) int {
	const label = "golangci-lint run"
	task := ui.Begin(f.out, label)
	res, err := f.runner.Run(ctx, golangciLint, "run", "--output.json.path=stdout", "--output.text.path=", "--show-stats=false")
	if err != nil {
		task.Fail()
		ui.Errorf(f.out, "%s", err)
		return 1
	}
	var doc struct{ Issues []lintIssue }
	if err := json.Unmarshal([]byte(res.Output), &doc); err != nil {
		task.Fail()
		ui.Errorf(f.out, "%s", output(res, nil))
		return 1
	}
	if len(doc.Issues) == 0 {
		task.DoneAs(label + ": no findings")
		return 0
	}
	task.Warn(fmt.Sprintf("%s: %d %s left for you to fix", label, len(doc.Issues), plural(len(doc.Issues), "finding")))
	f.printFindings(doc.Issues)

	return 1
}

func (f formatter) printFindings(issues []lintIssue) {
	files := []string{}
	byFile := map[string][]lintIssue{}
	for _, issue := range issues {
		name := issue.Pos.Filename
		if _, ok := byFile[name]; !ok {
			files = append(files, name)
		}
		byFile[name] = append(byFile[name], issue)
	}
	slices.Sort(files)
	for _, name := range files {
		ui.Line(f.out, "")
		ui.Line(f.out, f.out.Paint(console.Accent, name))
		found := byFile[name]
		slices.SortStableFunc(found, func(a, b lintIssue) int {
			return cmp.Or(cmp.Compare(a.Pos.Line, b.Pos.Line), cmp.Compare(a.Pos.Column, b.Pos.Column))
		})
		for _, issue := range found {
			ui.Linef(f.out, "  %d:%d %s (%s)", issue.Pos.Line, issue.Pos.Column, issue.Text, issue.FromLinter)
		}
	}
}

func goFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || hasGoMod(path)) {
				return filepath.SkipDir
			}

			return nil
		}
		if strings.HasSuffix(name, ".go") {
			files = append(files, path)
		}

		return nil
	})

	return files, err
}

func hasGoMod(dir string) bool {
	matches, _ := filepath.Glob(filepath.Join(dir, "go.mod"))

	return len(matches) > 0
}

func output(res *process.Result, err error) string {
	if err != nil {
		return err.Error()
	}

	return strings.TrimSpace(res.ErrorOutput + "\n" + res.Output)
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")

	return line
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}

	return word + "s"
}

func btoi(b bool) int {
	if b {
		return 1
	}

	return 0
}
