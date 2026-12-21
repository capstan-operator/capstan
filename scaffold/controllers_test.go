package scaffold

import (
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/google/go-cmp/cmp"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func TestAddControllerMatchesTheGoldenFile(t *testing.T) {
	got, err := AddController(fixture(t, "controllers-empty.go.txt"), database(t))
	if err != nil {
		t.Fatal(err)
	}

	want := docBlocks(t)["controllers/controllers.go"]
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Errorf("AddController() mismatch (-want +got):\n%s", diff)
	}
}

func TestAddControllerKeepsExistingEntriesAndImports(t *testing.T) {
	src := fixture(t, "controllers-existing.go.txt")

	got, err := AddController(src, database(t))
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		`corev1 "k8s.io/api/core/v1"`,
		`"app/controllers/cache"`,
		`"app/controllers/database"`,
		"c.Reconcile(cache.Reconcile).Owns[corev1.Service]()",
		"c.Reconcile(database.Reconcile)\n",
		"// All lists the controllers.",
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("AddController() lacks %q:\n%s", want, got)
		}
	}
	if strings.Index(string(got), "cache.Reconcile") > strings.Index(string(got), "database.Reconcile") {
		t.Errorf("AddController() puts database.Reconcile before cache.Reconcile, want it last:\n%s", got)
	}
}

func TestAddControllerAddsAnImportBlockWhenThereIsNone(t *testing.T) {
	src := "package controllers\n\nfunc All(c *operator.Router, cfg *operator.Config) {}\n"

	got, err := AddController([]byte(src), database(t))
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{`"github.com/capstan-operator/capstan"`, `"app/controllers/database"`} {
		if !strings.Contains(string(got), want) {
			t.Errorf("AddController() lacks %q:\n%s", want, got)
		}
	}
}

func TestAddControllerRefusesWithoutAnAllFunction(t *testing.T) {
	for name, src := range map[string]string{
		"no func":        "package controllers\n",
		"a var":          "package controllers\n\nvar All = 3\n",
		"a method":       "package controllers\n\nfunc (x T) All() {}\n",
		"different name": "package controllers\n\nfunc Other() {}\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := AddController([]byte(src), database(t))

			if err == nil || !strings.Contains(err.Error(), "has no All function") {
				t.Errorf("AddController(%q) error = %v, want it to contain %q", src, err, "has no All function")
			}
		})
	}
}

func TestAddControllerTellsHowToRenameAControllersFunction(t *testing.T) {
	src := "package controllers\n\nfunc Controllers(c *operator.Router, cfg *operator.Config) {}\n"

	_, err := AddController([]byte(src), database(t))

	want := "rename func Controllers to func All in controllers/controllers.go and controllers.Controllers to controllers.All in bootstrap/app.go"
	var d *diag.Diagnostic
	if !errors.As(err, &d) || !slices.Contains(d.Helps, want) {
		t.Errorf("AddController() error = %v, want a help line %q", err, want)
	}
}

func TestAddControllerRefusesASecondRegistration(t *testing.T) {
	once, err := AddController(fixture(t, "controllers-empty.go.txt"), database(t))
	if err != nil {
		t.Fatal(err)
	}

	_, err = AddController(once, database(t))

	if err == nil || !strings.Contains(err.Error(), "already imports app/controllers/database") {
		t.Errorf("AddController() twice error = %v, want it to contain %q", err, "already imports app/controllers/database")
	}
}

func TestAddControllerRefusesSourceThatDoesNotParse(t *testing.T) {
	_, err := AddController([]byte("package"), database(t))

	if err == nil || !strings.Contains(err.Error(), "cannot parse") {
		t.Errorf("AddController(%q) error = %v, want it to contain %q", "package", err, "cannot parse")
	}
}

func TestAddControllerMergesSeveralImportBlocksWithoutDuplicatesOrLostComments(t *testing.T) {
	src := "package controllers\n\nimport (\n\t// the framework\n\t\"github.com/capstan-operator/capstan\"\n)\n\nimport corev1 \"k8s.io/api/core/v1\" // pods\n\nimport (\n\t\"app/controllers/cache\"\n\t\"github.com/capstan-operator/capstan\"\n)\n\nfunc All(c *operator.Router, cfg *operator.Config) {\n\tc.Reconcile(cache.Reconcile).Owns[corev1.Pod]()\n}\n"

	got, err := AddController([]byte(src), database(t))
	if err != nil {
		t.Fatal(err)
	}

	if n := strings.Count(string(got), "import "); n != 1 {
		t.Errorf("AddController() left %d import declarations, want 1:\n%s", n, got)
	}
	for _, want := range []string{"// the framework\n\t\"github.com/capstan-operator/capstan\"", `corev1 "k8s.io/api/core/v1" // pods`} {
		if !strings.Contains(string(got), want) {
			t.Errorf("AddController() lacks %q:\n%s", want, got)
		}
	}
	if n := strings.Count(string(got), `"github.com/capstan-operator/capstan"`); n != 1 {
		t.Errorf("AddController() imports the framework %d times, want 1:\n%s", n, got)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "", got, 0); err != nil {
		t.Errorf("AddController() wrote source that does not parse: %v\n%s", err, got)
	}
}

func TestAddControllerCallsTheRouterByTheNameAllGivesIt(t *testing.T) {
	src := "package controllers\n\nimport \"github.com/capstan-operator/capstan\"\n\nfunc All(router *operator.Router, cfg *operator.Config) {}\n"

	got, err := AddController([]byte(src), database(t))
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(got), "router.Reconcile(database.Reconcile)") {
		t.Errorf("AddController() does not call the router by its name:\n%s", got)
	}
}

func TestAddControllerRefusesAnAllWithoutARouterName(t *testing.T) {
	src := "package controllers\n\nfunc All(_ *operator.Router, _ *operator.Config) {}\n"

	_, err := AddController([]byte(src), database(t))

	if err == nil || !strings.Contains(err.Error(), "does not name its router parameter") {
		t.Errorf("AddController() error = %v, want it to contain %q", err, "does not name its router parameter")
	}
}

func TestAddControllerRefusesAKindWhosePackageNameIsAParameterOfAll(t *testing.T) {
	src := "package controllers\n\nfunc All(router *operator.Router, cache *operator.Config) {}\n"
	r, err := NewResource("Cache", "db.acme.io", "v1", "")
	if err != nil {
		t.Fatal(err)
	}
	r.Module = "app"

	_, err = AddController([]byte(src), r)

	if err == nil || !strings.Contains(err.Error(), "a parameter of All") {
		t.Errorf("AddController() error = %v, want it to contain %q", err, "a parameter of All")
	}
}
