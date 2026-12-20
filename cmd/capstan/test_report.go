package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"gotest.tools/gotestsum/testjson"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/internal/ui"
)

const slowestTests = 5

var coverageLine = regexp.MustCompile(`coverage: (\d+(?:\.\d+)?)% of statements`)

type testReport struct {
	out      *console.Console
	coverage map[string]string
	cached   map[string]bool
	mu       sync.Mutex
	stderr   []string
}

func streamTests(ctx context.Context, opts testOptions, dir string, env []string, deps testDeps) (int, error) {
	stdout, stdoutWriter := io.Pipe()
	stderr, stderrWriter := io.Pipe()
	type result struct {
		code int
		err  error
	}
	done := make(chan result, 1)
	go func() {
		code, err := deps.goTest(ctx, dir, env, opts.goTestArgs(), stdoutWriter, stderrWriter)
		_ = stdoutWriter.Close()
		_ = stderrWriter.Close()
		done <- result{code, err}
	}()

	report := &testReport{out: deps.out, coverage: map[string]string{}, cached: map[string]bool{}}
	execution, scanErr := testjson.ScanTestOutput(testjson.ScanConfig{
		Stdout:                   stdout,
		Stderr:                   stderr,
		Handler:                  report,
		IgnoreNonJSONOutputLines: true,
		Stop:                     func() { _ = stdout.Close(); _ = stderr.Close() },
	})
	process := <-done
	if process.err != nil {
		return 0, process.err
	}
	if scanErr != nil {
		return 0, scanErr
	}
	if failed := setupFailures(execution); len(failed) > 0 {
		return 0, diag.NoPackage(failed[0], setupCause(execution))
	}
	report.summarize(execution, opts.coverage, process.code != 0)

	return process.code, nil
}

func (r *testReport) Event(event testjson.TestEvent, execution *testjson.Execution) error {
	if event.Action == testjson.ActionOutput && event.PackageEvent() {
		if match := coverageLine.FindStringSubmatch(event.Output); match != nil {
			r.coverage[event.Package] = match[1] + "%"
		}
		if strings.Contains(event.Output, "\t(cached)") {
			r.cached[event.Package] = true
		}
	}
	if event.PackageEvent() && event.Package != "" && event.Action.IsTerminal() {
		r.packageLine(event.Package, execution.Package(event.Package))
	}

	return nil
}

func (r *testReport) Err(text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stderr = append(r.stderr, text)

	return nil
}

func (r *testReport) packageLine(name string, pkg *testjson.Package) {
	if pkg.IsEmpty() || setupFailed(pkg) {
		return
	}
	status, tone := "PASS", console.Success
	if pkg.Result() == testjson.ActionFail {
		status, tone = "FAIL", console.Error
	}
	if rail := ui.Current(); rail != nil {
		detail := r.elapsed(name, pkg)
		if cover, ok := r.coverage[name]; ok {
			detail += "  " + cover
		}
		rail.Mark(pkg.Result() != testjson.ActionFail, name, detail)
		return
	}
	line := fmt.Sprintf("%s  %s  %s", r.out.Paint(tone, status), name, r.out.Paint(console.Muted, r.elapsed(name, pkg)))
	if cover, ok := r.coverage[name]; ok {
		line += r.out.Paint(console.Muted, "  "+cover)
	}
	r.out.Line(line)
}

func (r *testReport) summarize(execution *testjson.Execution, coverage, failed bool) {
	if rail := ui.Current(); rail != nil {
		rail.Close()
	} else {
		r.out.NewLine()
	}
	r.table(execution, coverage)
	r.slowest(execution)
	if failed {
		r.failures(execution)
	}
}

func (r *testReport) table(execution *testjson.Execution, coverage bool) {
	headers := []string{"Package", "Passed", "Failed", "Skipped", "Elapsed"}
	if coverage {
		headers = append(headers, "Coverage")
	}
	var rows [][]string
	var passed, failed, skipped int
	var ran time.Duration
	allCached := true
	for _, name := range execution.Packages() {
		pkg := execution.Package(name)
		if name == "" || pkg.IsEmpty() {
			continue
		}
		passed, failed, skipped = passed+len(pkg.Passed), failed+len(pkg.Failed), skipped+len(pkg.Skipped)
		if !r.cached[name] {
			ran, allCached = ran+pkg.Elapsed(), false
		}
		row := []string{name, fmt.Sprint(len(pkg.Passed)), r.count(console.Error, len(pkg.Failed)), r.count(console.Warning, len(pkg.Skipped)), r.elapsed(name, pkg)}
		if coverage {
			row = append(row, r.coverage[name])
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		r.out.Line("No tests to run.")
		return
	}
	totalElapsed := ui.Duration(ran)
	if allCached {
		totalElapsed = "all cached"
	}
	total := []string{"Total", fmt.Sprint(passed), r.count(console.Error, failed), r.count(console.Warning, skipped), totalElapsed}
	if coverage {
		total = append(total, "")
	}
	ui.Table(r.out, headers, append(rows, total))
}

func (r *testReport) elapsed(name string, pkg *testjson.Package) string {
	if r.cached[name] {
		return "cached"
	}

	return ui.Duration(pkg.Elapsed())
}

func (r *testReport) count(tone console.Tone, n int) string {
	if n == 0 {
		return "0"
	}

	return r.out.Paint(tone, fmt.Sprint(n))
}

func (r *testReport) slowest(execution *testjson.Execution) {
	var cases []testjson.TestCase
	for _, name := range execution.Packages() {
		if pkg := execution.Package(name); name != "" {
			cases = append(cases, slices.DeleteFunc(pkg.TestCases(), func(c testjson.TestCase) bool { return c.Test.IsSubTest() })...)
		}
	}
	slices.SortFunc(cases, func(a, b testjson.TestCase) int {
		if c := cmp.Compare(b.Elapsed, a.Elapsed); c != 0 {
			return c
		}
		return strings.Compare(a.Package+"."+string(a.Test), b.Package+"."+string(b.Test))
	})
	cases = cases[:min(len(cases), slowestTests)]
	cases = slices.DeleteFunc(cases, func(c testjson.TestCase) bool { return c.Elapsed <= 0 })
	if len(cases) == 0 {
		return
	}
	r.out.NewLine()
	r.out.Line("Slowest tests:")
	width := 0
	for _, c := range cases {
		width = max(width, len(ui.Duration(c.Elapsed)))
	}
	for _, c := range cases {
		r.out.Linef("  %s  %s.%s", r.out.Paint(console.Muted, fmt.Sprintf("%*s", width, ui.Duration(c.Elapsed))), c.Package, c.Test)
	}
}

func (r *testReport) failures(execution *testjson.Execution) {
	buildErrors := execution.Errors()
	if len(buildErrors) > 0 {
		r.out.NewLine()
		r.out.Line(r.out.Paint(console.Error, "Build errors:"))
		for _, line := range buildErrors {
			r.out.Line(strings.TrimRight(line, "\n"))
		}
	}
	for _, tc := range testjson.FilterFailedUnique(execution.Failed()) {
		lines := execution.Package(tc.Package).OutputLines(tc)
		if tc.Test == "" && len(buildErrors) > 0 {
			continue
		}
		r.out.NewLine()
		r.out.Line(r.out.Paint(console.Error, "FAIL  "+tc.Package+" "+string(tc.Test)))
		r.out.Line(strings.TrimRight(strings.Join(lines, ""), "\n"))
	}
	if len(r.stderr) > 0 {
		r.out.NewLine()
		r.out.Line(strings.Join(r.stderr, "\n"))
	}
}

func setupFailed(pkg *testjson.Package) bool {
	return slices.ContainsFunc(pkg.OutputLines(testjson.TestCase{}), func(line string) bool {
		return strings.Contains(line, "[setup failed]")
	})
}

func setupFailures(execution *testjson.Execution) []string {
	var names []string
	for _, name := range execution.Packages() {
		if name != "" && setupFailed(execution.Package(name)) {
			names = append(names, name)
		}
	}

	return names
}

func setupCause(execution *testjson.Execution) error {
	for _, line := range execution.Errors() {
		if line = strings.TrimSpace(line); line != "" {
			return errors.New(line)
		}
	}

	return nil
}
