package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gkampitakis/go-snaps/snaps"
)

var (
	binary   string
	repoRoot string
)

func TestMain(m *testing.M) {
	var err error
	repoRoot, err = filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		panic(err)
	}
	dir, err := os.MkdirTemp("", "capstan-cli")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "capstan")
	cmd := exec.Command("go", "build", "-o", binary, ".")
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		_, _ = os.Stderr.Write(out)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func fakeSource(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	if err := os.Symlink(repoRoot, filepath.Join(src, "framework")); err != nil {
		t.Fatal(err)
	}
	writeStarter(t, filepath.Join(src, "operator"))
	return src
}

func writeStarter(t *testing.T, root string) {
	t.Helper()
	if err := os.CopyFS(root, os.DirFS(filepath.Join("testdata", "starter"))); err != nil {
		t.Fatal(err)
	}
}

func writeBootstrap(t *testing.T, project, fixture string) {
	t.Helper()
	app, err := os.ReadFile(filepath.Join("testdata", "list", fixture))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "bootstrap", "app.go"), app, 0o644); err != nil {
		t.Fatal(err)
	}
}

func operatorIn(t *testing.T, dir string, env []string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	code := 0
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), code
}

func createdProject(t *testing.T) (string, string) {
	t.Helper()
	src := fakeSource(t)
	dir := t.TempDir()
	out, code := operatorIn(t, dir, []string{"OPERATOR_CLI_SOURCE=" + src}, "new", "demo", "--module=app")
	if code != 0 {
		t.Fatalf("new failed (%d): %s", code, out)
	}
	return filepath.Join(dir, "demo"), src
}

func TestNewCopiesTheStarterAndBuilds(t *testing.T) {
	project, src := createdProject(t)

	for _, file := range []string{"main.go", "bootstrap/app.go", "controllers/controllers.go"} {
		if _, err := os.Stat(filepath.Join(project, file)); err != nil {
			t.Errorf("missing %s", file)
		}
	}
	if _, err := os.Stat(filepath.Join(project, ".git")); err == nil {
		t.Error(".git was copied")
	}
	gomod, _ := os.ReadFile(filepath.Join(project, "go.mod"))
	if !strings.Contains(string(gomod), "replace "+frameworkModule+" => "+filepath.Join(src, "framework")) {
		t.Errorf("go.mod has no replace:\n%s", gomod)
	}
	build := exec.Command("go", "build", "./...")
	build.Dir = project
	build.Env = append(os.Environ(), "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("project does not build: %s", out)
	}
}

func TestForwardingFromASubfolderRunsTheProjectBinary(t *testing.T) {
	project, _ := createdProject(t)
	sub := filepath.Join(project, "controllers")

	out, code := operatorIn(t, sub, nil, "make:resource", "Widget", "--group=demo.acme.io")
	if code != 0 {
		t.Fatalf("make:resource failed (%d): %s", code, out)
	}
	files, _ := filepath.Glob(filepath.Join(project, "api", "*", "widget*.go"))
	if len(files) == 0 {
		t.Fatalf("no api file for Widget under %s/api: %s", project, out)
	}
}

func TestForwardingSkipsTheBuildWhenNothingChangedAndRebuildsAfterAnEdit(t *testing.T) {
	project, _ := createdProject(t)
	if out, code := operatorIn(t, project, nil, "about"); code != 0 {
		t.Fatalf("first run failed (%d): %s", code, out)
	}
	noGo := []string{"PATH=" + t.TempDir()}

	if out, code := operatorIn(t, project, noGo, "about"); code != 0 {
		t.Fatalf("an unchanged project ran go build (%d): %s", code, out)
	}

	main := filepath.Join(project, "main.go")
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(main, later, later); err != nil {
		t.Fatal(err)
	}
	if out, code := operatorIn(t, project, noGo, "about"); code == 0 {
		t.Fatalf("an edited project ran without a build: %s", out)
	}
}

func TestNewNamesTheOperatorAfterTheProjectAndTheGroupAfterTheName(t *testing.T) {
	project, _ := createdProject(t)

	app, err := os.ReadFile(filepath.Join(project, "bootstrap", "app.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(app), `Name:        "demo",`) || !strings.Contains(string(app), `Group:       "demo.capstan-operator.github.io",`) {
		t.Fatalf("bootstrap/app.go:\n%s", app)
	}
}

func TestNewRejectsAProjectNameThatIsNotAKubernetesName(t *testing.T) {
	dir := t.TempDir()

	out, code := operatorIn(t, dir, []string{"OPERATOR_CLI_SOURCE=" + fakeSource(t)}, "new", "Demo_App")

	_, err := os.Stat(filepath.Join(dir, "Demo_App"))
	if code != 1 || err == nil || !strings.Contains(out, "try capstan new demo-app") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestDoubleDashIsStrippedBeforeForwarding(t *testing.T) {
	project, _ := createdProject(t)

	out, code := operatorIn(t, project, nil, "--", "about")
	if code != 0 || strings.Contains(out, "not in a capstan project") {
		t.Fatalf("forward failed (%d): %s", code, out)
	}
}

func TestNewFailsWhenTheSourceIsWrong(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), []string{"OPERATOR_CLI_SOURCE=/nonexistent"}, "new", "demo")
	if code != 1 || !strings.Contains(out, "OPERATOR_CLI_SOURCE") {
		t.Fatalf("got %d: %s", code, out)
	}
}

func TestNewFollowsAStarterThatIsASymlink(t *testing.T) {
	src := t.TempDir()
	if err := os.Symlink(repoRoot, filepath.Join(src, "framework")); err != nil {
		t.Fatal(err)
	}
	starter := filepath.Join(t.TempDir(), "starter")
	writeStarter(t, starter)
	if err := os.Symlink(starter, filepath.Join(src, "operator")); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()

	out, code := operatorIn(t, dir, []string{"OPERATOR_CLI_SOURCE=" + src}, "new", "demo", "--module=app")

	if code != 0 {
		t.Fatalf("new failed (%d): %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "demo", "main.go")); err != nil {
		t.Errorf("missing main.go: %v", err)
	}
}

func TestNewFailsWithAClearErrorWhenTheStarterHasNoFiles(t *testing.T) {
	src := t.TempDir()
	for _, dir := range []string{"operator", "framework"} {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	out, code := operatorIn(t, t.TempDir(), []string{"OPERATOR_CLI_SOURCE=" + src}, "new", "demo")

	if code != 1 || !strings.Contains(out, "has no files") || strings.Contains(out, "go.mod update failed") {
		t.Fatalf("got %d: %s", code, out)
	}
}

func TestNewRefusesANonEmptyTarget(t *testing.T) {
	src := fakeSource(t)
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "demo"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "demo", "keep.txt"), []byte("x"), 0o644)

	out, code := operatorIn(t, dir, []string{"OPERATOR_CLI_SOURCE=" + src}, "new", "demo")
	if code != 1 || !strings.Contains(out, "not empty") {
		t.Fatalf("got %d: %s", code, out)
	}
}

func TestForwardingOutsideAProjectFails(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "about")
	if code != 1 || !strings.Contains(out, "not in a capstan project") {
		t.Fatalf("got %d: %s", code, out)
	}
}

func TestHelpListsNew(t *testing.T) {
	for _, args := range [][]string{{}, {"-h"}, {"--help"}} {
		out, code := operatorIn(t, t.TempDir(), nil, args...)
		if code != 0 || !strings.Contains(out, "Create a project") {
			t.Errorf("args %v: got %d: %s", args, code, out)
		}
	}
}

func TestHelpListsSelfUpdateAndTheProjectCommands(t *testing.T) {
	out, _ := operatorIn(t, t.TempDir(), nil, "--help")

	for _, want := range []string{"self-update", "make:resource", "about", "build", "migrate"} {
		if !strings.Contains(out, want) {
			t.Errorf("help has no %q:\n%s", want, out)
		}
	}
}

func TestNewPrintsOneLinePerStep(t *testing.T) {
	src := fakeSource(t)

	out, code := operatorIn(t, t.TempDir(), []string{"OPERATOR_CLI_SOURCE=" + src}, "new", "demo")

	if code != 0 {
		t.Fatalf("new failed (%d): %s", code, out)
	}
	last := -1
	for _, want := range []string{"Copying starter", "Resolving modules", "Building", "make:resource", "kind create cluster --name demo", "capstan dev"} {
		i := strings.Index(out, want)
		if i < last {
			t.Fatalf("%q is missing or out of order in:\n%s", want, out)
		}
		last = i
	}
}

func TestHelpListsExplain(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "-h")

	if code != 0 || !strings.Contains(out, "Explain why an object is in its state") {
		t.Fatalf("got %d: %s", code, out)
	}
}

func TestForwardingWorksInAWorkspaceThatDoesNotListTheProject(t *testing.T) {
	src := fakeSource(t)
	workspace := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspace, "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "other", "go.mod"), []byte("module other\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "go.work"), []byte("go 1.27\n\nuse ./other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := operatorIn(t, workspace, []string{"OPERATOR_CLI_SOURCE=" + src}, "new", "demo")
	if code != 0 {
		t.Fatalf("new failed (%d): %s", code, out)
	}

	out, code = operatorIn(t, filepath.Join(workspace, "demo"), nil, "about")
	if code != 0 {
		t.Fatalf("about failed (%d): %s", code, out)
	}
}

func TestForwardingFindsAWorkspaceModuleThatUsesTheFramework(t *testing.T) {
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	appDir := filepath.Join(workspace, "app")
	writeStarter(t, appDir)
	if err := os.WriteFile(filepath.Join(appDir, "go.mod"), []byte("module app\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gowork := "go 1.27\n\nuse (\n\t" + repoRoot + "\n\t./app\n)\n"
	if err := os.WriteFile(filepath.Join(workspace, "go.work"), []byte(gowork), 0o644); err != nil {
		t.Fatal(err)
	}

	out, code := operatorIn(t, filepath.Join(appDir, "controllers"), []string{"GOWORK=" + filepath.Join(workspace, "go.work")}, "about")
	if code != 0 {
		t.Fatalf("about failed (%d): %s", code, out)
	}
}

func TestForwardingOutsideAProjectFailsFastWhenGoHangs(t *testing.T) {
	shim := t.TempDir()
	if err := os.WriteFile(filepath.Join(shim, "go"), []byte("#!/bin/sh\nexec sleep 600\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "about")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "PATH="+shim+string(os.PathListSeparator)+os.Getenv("PATH"), "GOWORK=")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()

	select {
	case <-done:
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("capstan about outside a project did not return, output: %q", out.String())
	}
	matchSnapshot(t, out.String())
}

func TestVersionCommandsPrintTheVersionOutsideAProject(t *testing.T) {
	for _, arg := range []string{"version", "--version"} {
		out, code := operatorIn(t, t.TempDir(), nil, arg)

		if code != 0 || !strings.HasPrefix(out, "capstan ") {
			t.Errorf("capstan %s = %d, %q, want exit 0 and a line starting with %q", arg, code, out, "capstan ")
		}
	}
}

func TestHelpListsInstallAndScheduleList(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "--help")

	for _, want := range []string{"install ", "schedule:list"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("help has no %q (%d):\n%s", want, code, out)
		}
	}
}

func TestListOutsideAProjectShowsTheHelpAndSaysProjectCommandsAppearInsideOne(t *testing.T) {
	for _, args := range [][]string{{}, {"list"}} {
		out, code := operatorIn(t, t.TempDir(), nil, args...)

		if code != 0 || !strings.Contains(out, "Create a project") || !strings.Contains(out, "appear when you run capstan inside a project") {
			t.Errorf("args %v: got %d: %s", args, code, out)
		}
	}
}

func TestListInsideAProjectShowsTheCLICommandsAndEveryProjectCommand(t *testing.T) {
	project, _ := createdProject(t)
	writeBootstrap(t, project, "ping.go")

	for _, args := range [][]string{{}, {"list"}} {
		out, code := operatorIn(t, project, nil, args...)

		if code != 0 {
			t.Fatalf("args %v: got %d: %s", args, code, out)
		}
		for _, want := range []string{"Create a project", "self-update", "about", "install", "schedule:list", "make:settings", "ping", "Answer pong"} {
			if !strings.Contains(out, want) {
				t.Errorf("args %v: no %q in:\n%s", args, want, out)
			}
		}
	}
}

func TestAUserCommandNamedListRunsWithDoubleDashAndTheListingStillShowsTheTable(t *testing.T) {
	project, _ := createdProject(t)
	writeBootstrap(t, project, "list.go")

	listing, code := operatorIn(t, project, nil, "list")
	if code != 0 || strings.Contains(listing, "USER-LIST-OUTPUT") || !strings.Contains(listing, "Create a project") || !strings.Contains(listing, "My own list") {
		t.Fatalf("capstan list (%d):\n%s", code, listing)
	}
	own, code := operatorIn(t, project, nil, "--", "list")
	if code != 0 || strings.TrimSpace(own) != "USER-LIST-OUTPUT" {
		t.Fatalf("capstan -- list (%d):\n%s", code, own)
	}
}

func matchSnapshot(t *testing.T, text string) {
	t.Helper()
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, text)
}

func TestTheHelpOfTheCLIListsItsCommandsAndTheProjectCommands(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "--help")

	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	matchSnapshot(t, out)
}

func TestCompletionForZshPrintsAScript(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "completion", "zsh")

	if code != 0 || !strings.HasPrefix(out, "#compdef capstan") {
		t.Fatalf("code=%d out=%.80q", code, out)
	}
}

func TestAnUnknownFlagOnNewGivesTheUsageDiagnosticAndExitsTwo(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "new", "--nope")

	if code != 2 || !strings.Contains(out, "error: unknown flag: --nope\n   = help: usage: capstan new <name> [flags]") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestEveryCLICommandExitsTwoOnAStrayArgument(t *testing.T) {
	for _, args := range [][]string{{"fmt", "x"}, {"dev", "x"}, {"version", "x"}, {"list", "x"}, {"self-update", "x"}, {"new", "a", "b"}} {
		t.Run(args[0], func(t *testing.T) {
			out, code := operatorIn(t, t.TempDir(), nil, args...)

			if code != 2 || !strings.Contains(out, "error:") {
				t.Fatalf("code=%d out=%q", code, out)
			}
		})
	}
}

func TestHelpOfADevCommandExitsZero(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "dev", "--help")

	if code != 0 || !strings.Contains(out, "--webhook-port int") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestHelpOfAnUnknownCommandOutsideAProjectStillSaysNotInAProject(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "nonsense", "--help")

	if code != 1 || !strings.Contains(out, "not in a capstan project") {
		t.Fatalf("got %d: %s", code, out)
	}
}

var stepTiming = regexp.MustCompile(`(?m)  \d+(\.\d+)?(ms|s)$`)

func stepOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, code := operatorIn(t, dir, nil, args...)
	if code != 0 {
		t.Fatalf("capstan %s failed (%d): %s", strings.Join(args, " "), code, out)
	}

	return stepTiming.ReplaceAllString(out, "  <time>")
}

func TestNewPrintsTimedStepsThenTheNextStepsWithoutABlankLineBeforeCreated(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), []string{"OPERATOR_CLI_SOURCE=" + fakeSource(t)}, "new", "demo")

	if code != 0 {
		t.Fatalf("new failed (%d): %s", code, out)
	}
	matchSnapshot(t, stepTiming.ReplaceAllString(out, "  <time>"))
}

func TestMakeResourceListsTheFilesItCreatedAndUpdatedThenTheNextStep(t *testing.T) {
	project, _ := createdProject(t)

	matchSnapshot(t, stepOutput(t, project, "make:resource", "Widget", "--group=demo.acme.io"))
}

func TestMakeSettingsListsTheFileItCreatedThenTheNextStep(t *testing.T) {
	project, _ := createdProject(t)
	stepOutput(t, project, "make:resource", "Widget", "--group=demo.acme.io")

	matchSnapshot(t, stepOutput(t, project, "make:settings", "TuningSettings"))
}

func TestMakeVersionListsTheFilesItCreatedAndUpdatedThenTheNextStep(t *testing.T) {
	project, _ := createdProject(t)
	stepOutput(t, project, "make:resource", "Widget", "--group=demo.acme.io")

	matchSnapshot(t, stepOutput(t, project, "make:version", "v2", "Widget"))
}

func TestBuildListsTheFilesItCreatedAndSaysWhenTheDeployFolderIsUpToDate(t *testing.T) {
	project, _ := createdProject(t)
	stepOutput(t, project, "make:resource", "Widget", "--group=demo.acme.io")

	first := stepOutput(t, project, "build")
	second := stepOutput(t, project, "build")
	checked := stepOutput(t, project, "build", "--check")

	matchSnapshot(t, first+"--\n"+second+"--\n"+checked)
}

func TestCompletingAProjectCommandAsksTheProjectBinaryForItsKinds(t *testing.T) {
	project, _ := createdProject(t)
	if out, code := operatorIn(t, project, nil, "make:resource", "Widget", "--group=demo.acme.io"); code != 0 {
		t.Fatalf("make:resource failed (%d): %s", code, out)
	}

	out, code := operatorIn(t, project, nil, "__complete", "apply", "")

	if code != 0 || !strings.Contains(out, "Widget\tWidget is a widget") || !strings.Contains(out, "\n:4\n") {
		t.Fatalf("completion (%d):\n%s", code, out)
	}
}
