package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/terminal"
	"github.com/capstan-operator/capstan/internal/ui"
)

var stepTimes = regexp.MustCompile(`(?m) +(\d+(\.\d+)?(ms|s)|\d+m \d+s)$`)

func withoutTimes(out string) string {
	return stepTimes.ReplaceAllString(out, " <time>")
}

func fakeKind(t *testing.T, script string) (path, argsFile string) {
	t.Helper()
	bin := t.TempDir()
	argsFile = filepath.Join(t.TempDir(), "kind-args")
	body := "#!/bin/sh\necho \"$@\" > " + argsFile + "\n" + script
	if err := os.WriteFile(filepath.Join(bin, "kind"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	return bin + string(os.PathListSeparator) + os.Getenv("PATH"), argsFile
}

func newDemo(t *testing.T, env []string, args ...string) (project, out string, code int) {
	t.Helper()
	work := t.TempDir()
	env = append(env, "OPERATOR_CLI_SOURCE="+fakeSource(t), "GOWORK=off")
	out, code = operatorIn(t, work, env, append([]string{"new"}, args...)...)

	return filepath.Join(work, "demo"), withoutTimes(out), code
}

func readProjectFile(t *testing.T, project, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(project, rel))
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func TestNewWithEveryFlagRewritesTheModuleSetsTheGroupMakesTheResourceAndCreatesTheCluster(t *testing.T) {
	path, argsFile := fakeKind(t, "")

	project, out, code := newDemo(t, []string{"PATH=" + path}, "demo",
		"--module=example.com/acme/demo", "--group=demo.acme.io", "--resource=Widget", "--kind")

	if code != 0 {
		t.Fatalf("new failed (%d): %s", code, out)
	}
	matchSnapshot(t, out)
	if gomod := readProjectFile(t, project, "go.mod"); !strings.HasPrefix(gomod, "module example.com/acme/demo\n") {
		t.Errorf("go.mod:\n%s", gomod)
	}
	if main := readProjectFile(t, project, "main.go"); !strings.Contains(main, `"example.com/acme/demo/bootstrap"`) {
		t.Errorf("main.go:\n%s", main)
	}
	if app := readProjectFile(t, project, "bootstrap/app.go"); !regexp.MustCompile(`Group:\s+"demo.acme.io"`).MatchString(app) || !regexp.MustCompile(`Name:\s+"demo"`).MatchString(app) {
		t.Errorf("app.go:\n%s", app)
	}
	for _, rel := range []string{"api/v1/widget.go", "controllers/widget/reconcile.go", "tests/factory/widget.go"} {
		if _, err := os.Stat(filepath.Join(project, rel)); err != nil {
			t.Errorf("the resource has no %s", rel)
		}
	}
	if gen := readProjectFile(t, project, "api/v1/groupversion.go"); !strings.Contains(gen, "demo.acme.io") {
		t.Errorf("groupversion.go:\n%s", gen)
	}
	got, _ := os.ReadFile(argsFile)
	if want := "create cluster --name demo --config kind.yaml --kubeconfig bin/kubeconfig\n"; string(got) != want {
		t.Errorf("kind ran with %q, want %q", got, want)
	}
}

func TestNewWithNoFlagsAndNoTerminalTakesTheDefaults(t *testing.T) {
	project, out, code := newDemo(t, nil, "demo")

	if code != 0 {
		t.Fatalf("new failed (%d): %s", code, out)
	}
	matchSnapshot(t, out)
	if gomod := readProjectFile(t, project, "go.mod"); !strings.HasPrefix(gomod, "module github.com/capstan-operator/demo\n") {
		t.Errorf("go.mod:\n%s", gomod)
	}
	if main := readProjectFile(t, project, "main.go"); !strings.Contains(main, `"github.com/capstan-operator/demo/bootstrap"`) {
		t.Errorf("main.go:\n%s", main)
	}
	if app := readProjectFile(t, project, "bootstrap/app.go"); !strings.Contains(app, `"demo.capstan-operator.github.io"`) {
		t.Errorf("app.go:\n%s", app)
	}
	for _, rel := range []string{"api", "bin/kubeconfig"} {
		if _, err := os.Stat(filepath.Join(project, rel)); err == nil {
			t.Errorf("%s exists, but no resource and no cluster were asked for", rel)
		}
	}
}

func TestNewRefusesAnInvalidFlagBeforeCopyingAnything(t *testing.T) {
	for name, args := range map[string][]string{
		"a module path with a space":    {"--module=my module"},
		"a group without a dot":         {"--group=acme"},
		"a group with uppercase":        {"--group=Acme.io"},
		"a resource that is no Go name": {"--resource=my-widget"},
	} {
		t.Run(name, func(t *testing.T) {
			project, out, code := newDemo(t, nil, append([]string{"demo"}, args...)...)

			if code != 1 {
				t.Errorf("code = %d, want 1", code)
			}
			if _, err := os.Stat(project); err == nil {
				t.Error("the project was created")
			}
			matchSnapshot(t, out)
		})
	}
}

func TestNewWithKindMissingStopsBeforeCopyingAnything(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	project, out, code := newDemo(t, []string{"PATH=" + bin}, "demo", "--kind")

	if code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
	if _, err := os.Stat(project); err == nil {
		t.Error("the project was created")
	}
	matchSnapshot(t, out)
}

func TestNewWithGoMissingStopsBeforeCopyingAnythingAndLinksTheInstallDocs(t *testing.T) {
	project, out, code := newDemo(t, []string{"PATH=" + t.TempDir()}, "demo")

	if code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
	if _, err := os.Stat(project); err == nil {
		t.Error("the project was created")
	}
	matchSnapshot(t, out)
}

func TestNewReportsAKindClusterThatCannotBeCreated(t *testing.T) {
	path, _ := fakeKind(t, "echo 'Cannot connect to the Docker daemon' >&2\nexit 1\n")

	_, out, code := newDemo(t, []string{"PATH=" + path}, "demo", "--kind")

	if code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
	matchSnapshot(t, out)
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

type typedLines struct {
	lines      []string
	transcript io.Writer
}

func (r *typedLines) Read(p []byte) (int, error) {
	if len(r.lines) == 0 {
		return 0, io.EOF
	}
	line := r.lines[0] + "\n"
	r.lines = r.lines[1:]
	_, _ = io.WriteString(r.transcript, line)

	return copy(p, line), nil
}

func askNew(t *testing.T, flags newFlags, typed ...string) (project, transcript string, code int) {
	t.Helper()
	path, _ := fakeKind(t, "")
	t.Setenv("PATH", path)
	t.Setenv("GOWORK", "off")
	t.Setenv(sourceEnv, fakeSource(t))
	work := t.TempDir()
	t.Chdir(work)
	var out syncBuffer
	c := console.New(&typedLines{lines: typed, transcript: &out}, &out, &out)

	code = newProject([]string{"demo"}, flags, c, true)

	return filepath.Join(work, "demo"), withoutTimes(out.String()), code
}

func TestNewAsksForTheModuleTheGroupTheFirstResourceAndTheClusterOnATerminal(t *testing.T) {
	project, transcript, code := askNew(t, newFlags{}, "example.com/acme/demo", "demo.acme.io", "Widget", "y")

	if code != 0 {
		t.Fatalf("new failed (%d):\n%s", code, transcript)
	}
	matchSnapshot(t, transcript)
	if gomod := readProjectFile(t, project, "go.mod"); !strings.HasPrefix(gomod, "module example.com/acme/demo\n") {
		t.Errorf("go.mod:\n%s", gomod)
	}
	if _, err := os.Stat(filepath.Join(project, "api", "v1", "widget.go")); err != nil {
		t.Error("the resource was not created")
	}
}

func TestNewTakesTheDefaultOfEveryQuestionWhenTheAnswersAreEmpty(t *testing.T) {
	project, transcript, code := askNew(t, newFlags{}, "", "", "", "")

	if code != 0 {
		t.Fatalf("new failed (%d):\n%s", code, transcript)
	}
	if gomod := readProjectFile(t, project, "go.mod"); !strings.HasPrefix(gomod, "module github.com/capstan-operator/demo\n") {
		t.Errorf("go.mod:\n%s", gomod)
	}
	if app := readProjectFile(t, project, "bootstrap/app.go"); !strings.Contains(app, `"demo.capstan-operator.github.io"`) {
		t.Errorf("app.go:\n%s", app)
	}
	if strings.Contains(transcript, "Creating resource") || strings.Contains(transcript, "Creating the kind cluster") {
		t.Errorf("transcript:\n%s", transcript)
	}
}

func TestNewAsksAgainWhenAnAnswerIsInvalid(t *testing.T) {
	_, transcript, code := askNew(t, newFlags{}, "my module", "demo", "acme", "demo.acme.io", "my-widget", "Widget", "n")

	if code != 0 {
		t.Fatalf("new failed (%d):\n%s", code, transcript)
	}
	matchSnapshot(t, transcript)
}

func TestAFlagSkipsItsQuestion(t *testing.T) {
	flags := newFlags{group: new("demo.acme.io"), resource: new("")}

	_, transcript, code := askNew(t, flags, "example.com/acme/demo", "n")

	if code != 0 {
		t.Fatalf("new failed (%d):\n%s", code, transcript)
	}
	if strings.Contains(transcript, "API group") || strings.Contains(transcript, "First resource") {
		t.Errorf("a question was asked for a flag that was given:\n%s", transcript)
	}
}

func TestNextStepsDropWhatNewAlreadyDid(t *testing.T) {
	plan := nextPlan{name: "demo", group: "demo.acme.io", named: true, grouped: true, resource: "Widget", cluster: true}

	got := strings.Join(nextSteps(plan), "\n")

	if want := "cd demo\nKUBECONFIG=bin/kubeconfig capstan dev\ncapstan test"; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestTheMakeResourceHintUsesTheChosenGroup(t *testing.T) {
	steps := nextSteps(nextPlan{name: "demo", group: "demo.acme.io", named: true, grouped: true})

	if !strings.Contains(strings.Join(steps, "\n"), "capstan make:resource Widget --group=demo.acme.io\n") {
		t.Errorf("steps:\n%s", strings.Join(steps, "\n"))
	}
}

func TestNextStepsAskForTheNameAndTheGroupThatTheStarterBootstrapDidNotTake(t *testing.T) {
	for name, tc := range map[string]struct {
		plan nextPlan
		want string
	}{
		"neither":    {nextPlan{name: "demo"}, "Set Name and Group in bootstrap/app.go"},
		"only name":  {nextPlan{name: "demo", named: true}, "Set Group in bootstrap/app.go"},
		"only group": {nextPlan{name: "demo", grouped: true}, "Set Name in bootstrap/app.go"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := strings.Join(nextSteps(tc.plan), "\n"); !strings.Contains(got, tc.want+"\n") {
				t.Errorf("steps:\n%s", got)
			}
		})
	}
}

func nextStepsOnARail(plan nextPlan, columns int) string {
	var out bytes.Buffer
	defer ui.Activate(ui.NewRail(&out, columns))()

	printNextSteps(console.New(strings.NewReader(""), io.Discard, io.Discard), plan)

	return out.String()
}

func TestEachNextStepIsAloneOnALineWithNothingBeforeItAndTheRailIsClosedAbove(t *testing.T) {
	plan := nextPlan{name: "demo", group: "demo.acme.io", named: true, grouped: true, resource: "Widget", cluster: true}

	out := terminal.StripEscapes(nextStepsOnARail(plan, 80))

	before, after, found := strings.Cut(out, "\n╰\n\nNext steps\n")
	if !found {
		t.Fatalf("the rail is not closed before the next steps:\n%s", out)
	}
	if !strings.HasSuffix(before, "✔  Created demo") {
		t.Errorf("before the cap: %q", before)
	}
	if want := strings.Join(nextSteps(plan), "\n") + "\n"; after != want {
		t.Errorf("got %q, want %q", after, want)
	}
	for line := range strings.SplitSeq(after, "\n") {
		if strings.HasSuffix(line, " ") || strings.ContainsAny(line, "│╭╰") {
			t.Errorf("line %q has padding or a rail character", line)
		}
	}
}

func TestTheNextStepsOfALongNameStayInsideEightyColumnsAndBreakTheKindCommandWithBackslashes(t *testing.T) {
	name := strings.Repeat("a", 40)

	got := terminal.StripEscapes(nextStepsOnARail(nextPlan{name: name, group: name + ".capstan-operator.github.io"}, 80))

	for line := range strings.SplitSeq(got, "\n") {
		if width := lipgloss.Width(line); width > 79 {
			t.Errorf("%q is %d columns wide", line, width)
		}
	}
	matchSnapshot(t, got)
}

func TestWithoutARailTheNextStepsAreUnindentedPlainLines(t *testing.T) {
	var out bytes.Buffer

	printNextSteps(console.New(strings.NewReader(""), &out, io.Discard), nextPlan{name: "demo", group: "demo.acme.io", named: true, grouped: true, resource: "Widget", cluster: true})

	if want := "Created demo.\n\nNext steps:\ncd demo\nKUBECONFIG=bin/kubeconfig capstan dev\ncapstan test\n"; out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}

func TestARunOfAnyWidthBreaksOnlyBeforeAFlagAndEndsEveryBrokenLineWithABackslash(t *testing.T) {
	command := "kind create cluster --name demo --config kind.yaml --kubeconfig bin/kubeconfig"

	got := wrapCommand(command, 40)

	if want := "kind create cluster --name demo \\\n  --config kind.yaml \\\n  --kubeconfig bin/kubeconfig"; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if joined := strings.ReplaceAll(got, " \\\n  ", " "); joined != command {
		t.Errorf("joining the lines gives %q", joined)
	}
}

func TestImportsOfTheStarterModuleMoveToTheNewModuleAndOthersStay(t *testing.T) {
	src := `package demo

// Keep this comment.
import (
	"fmt"

	"app"
	"app/commands"
	"application/commands"
	alias "app/services"
	"github.com/capstan-operator/capstan"
)
`
	got, changed, err := rewriteImports([]byte(src), "example.com/acme/demo")

	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	matchSnapshot(t, string(got))
}

func TestAFileWithoutStarterImportsIsLeftAsItIs(t *testing.T) {
	src := "package demo\nimport   \"fmt\"\n"

	got, changed, err := rewriteImports([]byte(src), "demo")

	if err != nil || changed || string(got) != src {
		t.Errorf("got %q, changed = %v, err = %v", got, changed, err)
	}
}

func TestModuleAndGroupAnswersAreChecked(t *testing.T) {
	for name, tc := range map[string]struct {
		check func(string) error
		value string
		valid bool
	}{
		"a module of one word":              {checkModule, "demo", true},
		"a module with a host":              {checkModule, "github.com/acme/demo", true},
		"a module with a space":             {checkModule, "my module", false},
		"a module that starts with a slash": {checkModule, "/demo", false},
		"a group with a dot":                {checkGroup, "demo.acme.io", true},
		"a group without a dot":             {checkGroup, "acme", false},
		"a group with uppercase":            {checkGroup, "Acme.io", false},
		"a group that ends with a dash":     {checkGroup, "acme-.io", false},
	} {
		t.Run(name, func(t *testing.T) {
			if err := tc.check(tc.value); (err == nil) != tc.valid {
				t.Errorf("check(%q) = %v, want valid = %v", tc.value, err, tc.valid)
			}
		})
	}
}

func projectFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if rel == "go.sum" || rel == "go.mod" || strings.HasPrefix(rel, "bin"+string(filepath.Separator)) {
			return nil
		}
		data, err := os.ReadFile(path)
		files[rel] = string(data)

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	return files
}

func TestTheFirstResourceOfNewIsExactlyWhatMakeResourceWritesInAFreshProject(t *testing.T) {
	made, out, code := newDemo(t, nil, "demo", "--module=app", "--resource=Widget")
	if code != 0 {
		t.Fatalf("new failed (%d): %s", code, out)
	}
	fresh, _ := createdProject(t)
	if out, code := operatorIn(t, fresh, nil, "make:resource", "Widget", "--group=demo.capstan-operator.github.io"); code != 0 {
		t.Fatalf("make:resource failed (%d): %s", code, out)
	}

	got, want := projectFiles(t, made), projectFiles(t, fresh)

	for rel, content := range want {
		if gotContent, ok := got[rel]; !ok || gotContent != content {
			t.Errorf("%s differs or is missing after new --resource", rel)
		}
	}
	for rel := range got {
		if _, ok := want[rel]; !ok {
			t.Errorf("%s only exists after new --resource", rel)
		}
	}
	if !strings.Contains(got["controllers/controllers.go"], "widget.Reconcile") {
		t.Errorf("controllers.go does not register the resource:\n%s", got["controllers/controllers.go"])
	}
	for _, args := range [][]string{{"build", "./..."}, {"test", "./..."}} {
		cmd := exec.Command("go", args...)
		cmd.Dir = made
		cmd.Env = append(os.Environ(), "GOWORK=off")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("go %s failed: %s", strings.Join(args, " "), out)
		}
	}
}
