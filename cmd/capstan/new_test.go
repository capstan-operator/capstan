package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"

	"github.com/capstan-operator/capstan/internal/diag"
)

func starterApp(t *testing.T) []byte {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", "starter_app.go"))
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func TestNamingTheOperatorSetsTheNameAndKeepsTheCommentsAndTheRestOfTheStarter(t *testing.T) {
	got, err := setOperatorName(starterApp(t), "demo")
	if err != nil {
		t.Fatal(err)
	}

	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, string(got))
}

func TestNamingTheOperatorFailsWhenTheOptionsLiteralHasNoStarterName(t *testing.T) {
	for name, src := range map[string]string{
		"no Name field":     "package bootstrap\n\nvar o = operator.Options{Group: \"g\"}\n",
		"a renamed starter": "package bootstrap\n\nvar o = operator.Options{Name: \"mine\"}\n",
		"a Name elsewhere":  "package bootstrap\n\nvar o = other.Settings{Name: \"app\"}\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := setOperatorName([]byte(src), "demo")

			if !errors.Is(err, errNoNameField) {
				t.Errorf("got %v, want %v", err, errNoNameField)
			}
		})
	}
}

func TestNamingTheOperatorRefusesSourceThatDoesNotParse(t *testing.T) {
	_, err := setOperatorName([]byte("package"), "demo")

	if err == nil || errors.Is(err, errNoNameField) {
		t.Errorf("got %v, want a parse error", err)
	}
}

func renderedDiagnostic(err error) string {
	var out bytes.Buffer
	diag.Render(&out, err, false)

	return out.String()
}

func TestANameThatIsNotADNSLabelIsRejectedWithTheFixedNameAsHelp(t *testing.T) {
	for name, input := range map[string]string{
		"spaces and a bang":   "Bad Name!",
		"a bang":              "demo!",
		"uppercase":           "Demo",
		"a leading dash":      "-demo",
		"more than 63 chars":  strings.Repeat("a", 64),
		"only invalid chars":  "!!!",
		"a path with a slash": "my/app",
	} {
		t.Run(name, func(t *testing.T) {
			snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, renderedDiagnostic(checkName(input)))
		})
	}
}

func TestValidProjectNamesAreAccepted(t *testing.T) {
	for _, name := range []string{"demo", "my-operator", "a", "op2", strings.Repeat("a", 63)} {
		if err := checkName(name); err != nil {
			t.Errorf("checkName(%q) = %v", name, err)
		}
	}
}

func TestNewRejectsAnInvalidNameBeforeCreatingOrDownloadingAnything(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)

	code := newProject([]string{"Bad Name!"}, newFlags{}, stdio(), false)

	entries, _ := os.ReadDir(work)
	if code != 1 || len(entries) != 0 {
		t.Errorf("code = %d, entries = %d, want 1 and 0", code, len(entries))
	}
}

func TestNewRefusesToCreateAProjectInsideAnotherProjectFromTheRootOrAFolderBelow(t *testing.T) {
	root := t.TempDir()
	gomod := "module example.com/app\n\nrequire " + frameworkModule + " v0.1.0\n"
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(gomod), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "api", "v1")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"the root": root, "a folder below": sub} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(dir)

			err := checkOutsideProject()

			got := strings.ReplaceAll(renderedDiagnostic(err), root, "<root>")
			snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, got)
			if code := newProject([]string{"demo"}, newFlags{}, stdio(), false); code != 1 {
				t.Errorf("newProject = %d, want 1", code)
			}
			if _, err := os.Stat(filepath.Join(dir, "demo")); err == nil {
				t.Error("demo was created")
			}
		})
	}
}

func TestNewDoesNotRefuseInAPlainEmptyFolder(t *testing.T) {
	t.Chdir(t.TempDir())

	if err := checkOutsideProject(); err != nil {
		t.Errorf("checkOutsideProject = %v", err)
	}
}

func TestNewDoesNotRefuseInsideAGoModuleThatIsNotACapstanProject(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/lib\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	if err := checkOutsideProject(); err != nil {
		t.Errorf("checkOutsideProject = %v", err)
	}
}

func TestRequireGoReportsAMissingGoWithALinkToTheInstallDocs(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	err := requireGo()

	var d *diag.Diagnostic
	if !errors.As(err, &d) {
		t.Fatalf("requireGo() = %v, want a diagnostic", err)
	}
	if d.Message != "Go is not installed" {
		t.Errorf("Message = %q", d.Message)
	}
	if len(d.Helps) != 1 || !strings.Contains(d.Helps[0], "https://capstan-operator.github.io/docs/0.x/installation/#before-you-start") {
		t.Errorf("Helps = %q", d.Helps)
	}
}
