package scaffold

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

const emptyAll = `package controllers

import "github.com/capstan-operator/capstan"

// Controllers lists the controllers.
func Controllers(c *operator.Router, cfg *operator.Config) {
}
`

func TestAddControllerMatchesTheGoldenFile(t *testing.T) {
	got, err := AddController([]byte(emptyAll), database(t))
	if err != nil {
		t.Fatal(err)
	}

	want := docBlocks(t)["controllers/controllers.go"]
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Errorf("AddController() mismatch (-want +got):\n%s", diff)
	}
}

func TestAddControllerKeepsExistingEntriesAndImports(t *testing.T) {
	src := `package controllers

import (
	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"

	"app/controllers/cache"
)

// Controllers lists the controllers.
func Controllers(c *operator.Router, cfg *operator.Config) {
	c.Reconcile(cache.Reconcile).Owns[corev1.Service]()
}
`

	got, err := AddController([]byte(src), database(t))
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		`corev1 "k8s.io/api/core/v1"`,
		`appsv1 "k8s.io/api/apps/v1"`,
		`"app/controllers/cache"`,
		`"app/controllers/database"`,
		"c.Reconcile(cache.Reconcile).Owns[corev1.Service]()",
		"c.Reconcile(database.Reconcile).Owns[appsv1.StatefulSet]()",
		"// Controllers lists the controllers.",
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
	src := "package controllers\n\nfunc Controllers(c *operator.Router, cfg *operator.Config) {}\n"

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

func TestAddControllerRefusesWithoutAControllersFunction(t *testing.T) {
	for name, src := range map[string]string{
		"no func":        "package controllers\n",
		"a var":          "package controllers\n\nvar Controllers = 3\n",
		"a method":       "package controllers\n\nfunc (x T) Controllers() {}\n",
		"different name": "package controllers\n\nfunc Other() {}\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := AddController([]byte(src), database(t))

			if err == nil || !strings.Contains(err.Error(), "has no Controllers function") {
				t.Errorf("AddController(%q) error = %v, want it to contain %q", src, err, "has no Controllers function")
			}
		})
	}
}

func TestAddControllerRefusesASecondRegistration(t *testing.T) {
	once, err := AddController([]byte(emptyAll), database(t))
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
