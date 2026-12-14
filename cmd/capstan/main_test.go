package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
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
		os.Stderr.Write(out)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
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
	files := map[string]string{
		"go.mod": "module app\n\ngo 1.27\n\nrequire " + frameworkModule + " v0.0.0\n",
		"main.go": `package main

import (
	"app/bootstrap"
	"` + frameworkModule + `"
)

func main() {
	operator.Run(bootstrap.Options())
}
`,
		"bootstrap/app.go": `package bootstrap

import (
	"app/controllers"
	"` + frameworkModule + `"
)

func Options() operator.Options {
	return operator.Options{
		Name:        "app",
		Group:       "app.example.com",
		Controllers: controllers.Controllers,
	}
}
`,
		"controllers/controllers.go": `package controllers

import "` + frameworkModule + `"

func Controllers(c *operator.Router, cfg *operator.Config) {}
`,
	}
	for rel, content := range files {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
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
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), code
}

func scaffold(t *testing.T) (string, string) {
	t.Helper()
	src := fakeSource(t)
	dir := t.TempDir()
	out, code := operatorIn(t, dir, []string{"OPERATOR_CLI_SOURCE=" + src}, "new", "demo")
	if code != 0 {
		t.Fatalf("new failed (%d): %s", code, out)
	}
	return filepath.Join(dir, "demo"), src
}

func TestNewCopiesTheStarterAndBuilds(t *testing.T) {
	project, src := scaffold(t)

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
	project, _ := scaffold(t)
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
	project, _ := scaffold(t)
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

func TestNewNamesTheOperatorAfterTheProjectAndLeavesTheGroup(t *testing.T) {
	project, _ := scaffold(t)

	app, err := os.ReadFile(filepath.Join(project, "bootstrap", "app.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(app), `Name:        "demo",`) || !strings.Contains(string(app), `Group:       "app.example.com",`) {
		t.Fatalf("bootstrap/app.go:\n%s", app)
	}
}

func TestNewKeepsTheStarterNameWhenTheProjectNameIsNotAKubernetesName(t *testing.T) {
	src := fakeSource(t)
	dir := t.TempDir()

	out, code := operatorIn(t, dir, []string{"OPERATOR_CLI_SOURCE=" + src}, "new", "Demo_App")
	app, _ := os.ReadFile(filepath.Join(dir, "Demo_App", "bootstrap", "app.go"))

	if code != 0 || !strings.Contains(string(app), `Name:        "app",`) || !strings.Contains(out, "Set Name and Group") {
		t.Fatalf("code=%d out=%s\nbootstrap/app.go:\n%s", code, out, app)
	}
}

func TestDoubleDashIsStrippedBeforeForwarding(t *testing.T) {
	project, _ := scaffold(t)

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

func TestNewRefusesANonEmptyTarget(t *testing.T) {
	src := fakeSource(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "demo"), 0o755)
	os.WriteFile(filepath.Join(dir, "demo", "keep.txt"), []byte("x"), 0o644)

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
		if code != 0 || !strings.Contains(out, "Create a new operator project") {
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
	for _, want := range []string{"Copying starter", "Resolving modules", "Building", "Set Group in bootstrap/app.go", "make:resource", "kind create cluster --name demo", "capstan dev"} {
		i := strings.Index(out, want)
		if i < last {
			t.Fatalf("%q is missing or out of order in:\n%s", want, out)
		}
		last = i
	}
}

func TestHelpListsExplain(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "-h")

	if code != 0 || !strings.Contains(out, "Say why an object is in its state") {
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
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case <-done:
	case <-time.After(15 * time.Second):
		cmd.Process.Kill()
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

		if code != 0 || !strings.Contains(out, "Create a new operator project") || !strings.Contains(out, "appear when you run capstan inside a project") {
			t.Errorf("args %v: got %d: %s", args, code, out)
		}
	}
}

func TestListInsideAProjectShowsTheCLICommandsAndEveryProjectCommand(t *testing.T) {
	project, _ := scaffold(t)
	app := `package bootstrap

import (
	"context"

	"app/controllers"
	"` + frameworkModule + `"
	"` + frameworkModule + `/console"
)

type ping struct{}

func (ping) Name() string        { return "ping" }
func (ping) Description() string { return "Answer pong" }
func (ping) Run(context.Context, *console.Console) error { return nil }

func Options() operator.Options {
	return operator.Options{Controllers: controllers.Controllers, Commands: []operator.Command{ping{}}}
}
`
	if err := os.WriteFile(filepath.Join(project, "bootstrap", "app.go"), []byte(app), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{}, {"list"}} {
		out, code := operatorIn(t, project, nil, args...)

		if code != 0 {
			t.Fatalf("args %v: got %d: %s", args, code, out)
		}
		for _, want := range []string{"Create a new operator project", "self-update", "about", "install", "schedule:list", "make:settings", "ping", "Answer pong"} {
			if !strings.Contains(out, want) {
				t.Errorf("args %v: no %q in:\n%s", args, want, out)
			}
		}
	}
}

func TestAUserCommandNamedListRunsWithDoubleDashAndTheListingStillShowsTheTable(t *testing.T) {
	project, _ := scaffold(t)
	app := `package bootstrap

import (
	"context"

	"app/controllers"
	"` + frameworkModule + `"
	"` + frameworkModule + `/console"
)

type list struct{}

func (list) Name() string        { return "list" }
func (list) Description() string { return "My own list" }
func (list) Run(_ context.Context, c *console.Console) error {
	c.Line("USER-LIST-OUTPUT")

	return nil
}

func Options() operator.Options {
	return operator.Options{Controllers: controllers.Controllers, Commands: []operator.Command{list{}}}
}
`
	if err := os.WriteFile(filepath.Join(project, "bootstrap", "app.go"), []byte(app), 0o644); err != nil {
		t.Fatal(err)
	}

	listing, code := operatorIn(t, project, nil, "list")
	if code != 0 || strings.Contains(listing, "USER-LIST-OUTPUT") || !strings.Contains(listing, "Create a new operator project") || !strings.Contains(listing, "My own list") {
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

func TestAnUnknownFlagOnNewGivesTheUsageDiagnosticAndExitsOne(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "new", "--nope")

	if code != 1 || !strings.Contains(out, "error: unknown flag: --nope\n   = help: usage: capstan new <name> [flags]") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestHelpOfADevCommandExitsZero(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "dev", "--help")

	if code != 0 || !strings.Contains(out, "--webhook-port int") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestHelpOfAProjectCommandOutsideAProjectIsTheHelpOfThatCommandAndExitsZero(t *testing.T) {
	for _, command := range []string{"migrate", "about", "make:version"} {
		t.Run(command, func(t *testing.T) {
			out, code := operatorIn(t, t.TempDir(), nil, command, "--help")

			if code != 0 {
				t.Fatalf("code=%d out=%s", code, out)
			}
			matchSnapshot(t, out)
		})
	}
}

func TestHelpOfAnUnknownCommandOutsideAProjectStillSaysNotInAProject(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "nonsense", "--help")

	if code != 1 || !strings.Contains(out, "not in a capstan project") {
		t.Fatalf("got %d: %s", code, out)
	}
}
