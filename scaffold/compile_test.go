package scaffold

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const compileGroup = "gen.example.com"

func TestGeneratedFilesCompileAndPassForAnyKind(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles and runs generated projects")
	}
	if err := os.MkdirAll("testdata", 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp("testdata", "generated-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	module := "github.com/capstan-operator/capstan/scaffold/" + filepath.ToSlash(root)

	write(t, root, "controllers/controllers.go", "package controllers\n\nimport \"github.com/capstan-operator/capstan\"\n\n// All lists the controllers.\nfunc All(c *operator.Router, cfg *operator.Config) {}\n")
	writeSupportFiles(t, root, module)
	kinds := []string{"Website", "Subject", "Resource", "Item", "Outcome", "Ready", "BackupJob", "Greeting"}
	for _, kind := range kinds {
		r, err := NewResource(kind, compileGroup, "")
		if err != nil {
			t.Fatalf("NewResource(%q): %v", kind, err)
		}
		if kind == "Greeting" || kind == "Subject" {
			if r, err = r.WithField("greet"); err != nil {
				t.Fatal(err)
			}
		}
		r.Module = module
		if _, err := r.Generate(root); err != nil {
			t.Fatalf("Generate(%q): %v", kind, err)
		}
	}

	generateSettings(t, root, module)

	cmd := exec.Command("go", "test", "-count=1", "./"+filepath.ToSlash(filepath.Join(root, "...")))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go test on the generated project: %v\n%s", err, out)
	}
	for _, kind := range kinds {
		want := "/controllers/" + strings.ToLower(kind)
		if !slices.ContainsFunc(strings.Split(string(out), "\n"), func(line string) bool {
			return strings.HasPrefix(line, "ok") && strings.Contains(line, want)
		}) {
			t.Errorf("go test output has no passing line for %s:\n%s", want, out)
		}
	}
}

func writeSupportFiles(t *testing.T, root, module string) {
	t.Helper()
	replacer := strings.NewReplacer("{{module}}", module, "{{group}}", compileGroup)
	for target, source := range map[string]string{"bootstrap/app.go": "compile-bootstrap.go.txt", "tests/tests.go": "compile-tests.go.txt"} {
		content, err := os.ReadFile(filepath.Join("testdata", source))
		if err != nil {
			t.Fatal(err)
		}
		write(t, root, target, replacer.Replace(string(content)))
	}
}

func generateSettings(t *testing.T, root, module string) {
	t.Helper()
	settings, err := NewResourceWithVersion("LimitsSettings", compileGroup, "v1", "")
	if err != nil {
		t.Fatal(err)
	}
	settings.Module = module
	if _, err := settings.GenerateSettings(root); err != nil {
		t.Fatalf("GenerateSettings(): %v", err)
	}
}
