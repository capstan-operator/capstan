package operator

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
)

const validSpec = "engine: mysql\nreplicas: 4\nstorage:\n  class: fast\n  size: 5Gi\ntags: [x]\n"

func TestASavedObjectThatIsNotInTheClusterIsOfferedForReuseAndAppliedAsItWas(t *testing.T) {
	a := newApplyTest(t)
	writeSaved(t, a.dir, "orders", validSpec)

	err := a.run(t, answers("y"), "Database", "orders", "--dry-run", "-n", "db")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	want := databaseYAML + "  engine: mysql\n  replicas: 4\n  storage:\n    class: fast\n    size: 5Gi\n  tags:\n  - x\n"
	if a.stdout.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", a.stdout.String(), want)
	}
	if !strings.Contains(a.stderr.String(), "Reuse orders from last time?") {
		t.Errorf("no offer:\n%s", a.stderr.String())
	}
}

func TestAFieldOfASavedObjectThatNoLongerValidatesIsAskedAgainAndTheOthersAreKept(t *testing.T) {
	a := newApplyTest(t)
	writeSaved(t, a.dir, "orders", "engine: oracle\nreplicas: 12\nstorage:\n  class: fast\n  size: 5Gi\ntags: [x]\n")

	err := a.run(t, answers("y", "2", "3"), "Database", "orders", "--dry-run", "-n", "db")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	want := databaseYAML + "  engine: mysql\n  replicas: 3\n  storage:\n    class: fast\n    size: 5Gi\n  tags:\n  - x\n"
	if a.stdout.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s\nstderr:\n%s", a.stdout.String(), want, a.stderr.String())
	}
	for _, kept := range []string{"storage › class", "tags[0]", "Configure backup?"} {
		if strings.Contains(a.stderr.String(), kept) {
			t.Errorf("a valid field %q was asked again:\n%s", kept, a.stderr.String())
		}
	}
}

func TestDecliningTheReuseStartsAFreshForm(t *testing.T) {
	a := newApplyTest(t)
	writeSaved(t, a.dir, "orders", validSpec)

	err := a.run(t, answers("n", "1", "n", "", "n", "n", "n", "", ""), "Database", "orders", "--dry-run", "-n", "db", "--set", "storage.class=a", "--set", "storage.size=1Gi")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	if strings.Contains(a.stdout.String(), "mysql") || !strings.Contains(a.stdout.String(), "engine: postgres") {
		t.Errorf("the saved values leaked into a fresh form:\n%s", a.stdout.String())
	}
}

func TestWithoutATerminalASavedObjectIsReusedAndASetOverridesIt(t *testing.T) {
	a := newApplyTest(t)
	writeSaved(t, a.dir, "orders", validSpec)

	err := a.runWithoutTerminal(t, "Database", "orders", "--dry-run", "-n", "db", "--set", "replicas=6")

	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(a.stdout.String(), "  replicas: 6\n") || !strings.Contains(a.stdout.String(), "  engine: mysql\n") {
		t.Errorf("got:\n%s", a.stdout.String())
	}
}

func TestAStaleSavedObjectWithoutATerminalFailsWithTheFieldsToSet(t *testing.T) {
	a := newApplyTest(t)
	writeSaved(t, a.dir, "orders", "engine: oracle\nstorage:\n  class: fast\n")

	err := a.runWithoutTerminal(t, "Database", "orders", "--dry-run", "-n", "db")

	d, ok := errors.AsType[*diag.Diagnostic](err)
	if !ok || !strings.Contains(strings.Join(d.Notes, "\n"), "engine") {
		t.Fatalf("error %v", err)
	}
}

func TestAllAppliesEverySavedObjectAndNamesTheOnesThatDoNotValidate(t *testing.T) {
	a := newApplyTest(t)
	writeSaved(t, a.dir, "orders", validSpec)
	writeSaved(t, a.dir, "billing", validSpec)
	writeSaved(t, a.dir, "legacy", "engine: oracle\n")

	err := a.runWithoutTerminal(t, "--all", "--dry-run")

	if err == nil || !strings.Contains(err.Error(), "1 of 3 objects failed: Database legacy") {
		t.Fatalf("error %v", err)
	}
	if got := strings.Count(a.stdout.String(), "kind: Database"); got != 2 {
		t.Errorf("%d objects printed, want the 2 valid ones:\n%s", got, a.stdout.String())
	}
}

func TestAllWithNothingSavedSaysWhereTheFilesGo(t *testing.T) {
	a := newApplyTest(t)

	err := a.runWithoutTerminal(t, "--all", "--dry-run")

	if err == nil || !strings.Contains(err.Error(), "no saved object in") {
		t.Fatalf("error %v", err)
	}
}

func TestAFileWithAFieldTheSchemaNoLongerHasDropsItWithAWarning(t *testing.T) {
	a := newApplyTest(t)
	file := a.dir + "/orders.yaml"
	body := databaseYAML + "  engine: mysql\n  storage:\n    class: fast\n  oldField: 1\n"
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	err := a.runWithoutTerminal(t, "-f", file, "--dry-run")

	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(a.stdout.String(), "oldField") || !strings.Contains(a.stderr.String(), "dropped oldField") {
		t.Errorf("stdout:\n%s\nstderr:\n%s", a.stdout.String(), a.stderr.String())
	}
}

func TestAFileThatBreaksARuleIsRefusedWithTheCELMessage(t *testing.T) {
	a := newApplyTest(t)
	file := a.dir + "/orders.yaml"
	body := databaseYAML + "  engine: mysql\n  storage:\n    class: fast\n  backup:\n    keep: 1\n    hourly: 4\n"
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	err := a.runWithoutTerminal(t, "-f", file, "--dry-run")

	d, ok := errors.AsType[*diag.Diagnostic](err)
	if !ok || !strings.Contains(strings.Join(d.Notes, "\n"), "keep must be at least hourly") {
		t.Fatalf("error %v", err)
	}
}

func TestASavedObjectWithNumbersPassesTheCELRulesThatCompareThem(t *testing.T) {
	a := newApplyTest(t)
	writeSaved(t, a.dir, "orders", "engine: mysql\nstorage:\n  class: fast\nbackup:\n  keep: 5\n  hourly: 2\n")

	err := a.runWithoutTerminal(t, "Database", "orders", "--dry-run", "-n", "db")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	if !strings.Contains(a.stdout.String(), "  backup:\n    hourly: 2\n    keep: 5\n") {
		t.Errorf("got:\n%s", a.stdout.String())
	}
}

func TestAFileKeepsItsLabelsAndAnnotations(t *testing.T) {
	a := newApplyTest(t)
	file := a.dir + "/orders.yaml"
	body := strings.Replace(databaseYAML, "metadata:\n", "metadata:\n  labels:\n    team: core\n  annotations:\n    note: hi\n", 1) + "  engine: mysql\n  storage:\n    class: fast\n"
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	err := a.runWithoutTerminal(t, "-f", file, "--dry-run")

	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"team: core", "note: hi"} {
		if !strings.Contains(a.stdout.String(), want) {
			t.Errorf("%q is lost:\n%s", want, a.stdout.String())
		}
	}
}

func TestAFileWhoseGroupOnlyStartsLikeAKnownGroupIsRefused(t *testing.T) {
	a := newApplyTest(t)
	file := a.dir + "/orders.yaml"
	body := strings.Replace(databaseYAML, "apply.example.com/v1", "apply.example.com.evil/v1", 1) + "  engine: mysql\n  storage:\n    class: fast\n"
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	err := a.runWithoutTerminal(t, "-f", file, "--dry-run")

	if err == nil || !strings.Contains(err.Error(), "unknown kind") {
		t.Fatalf("got %v", err)
	}
}

func TestASetOnASavedObjectWithoutASpecIsKept(t *testing.T) {
	a := newApplyTest(t)
	path := legacySavedPath(filepath.Join(a.dir, savedRoot), "Database", "orders")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "apiVersion: apply.example.com/v1\nkind: Database\nmetadata:\n  name: orders\n  namespace: db\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	err := a.runWithoutTerminal(t, "Database", "orders", "--dry-run", "-n", "db", "--set", "engine=mysql", "--set", "storage.class=fast", "--set", "storage.size=1Gi")

	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(a.stdout.String(), "engine: mysql") || !strings.Contains(a.stdout.String(), "class: fast") {
		t.Errorf("the --set values are lost:\n%s", a.stdout.String())
	}
}

func TestTwoGroupsWithTheSameKindSaveToDifferentPaths(t *testing.T) {
	first := applyKind{Kind: "Database", Group: "a.example.com"}
	second := applyKind{Kind: "Database", Group: "b.example.com"}

	if savedPath("root", first, "orders") == savedPath("root", second, "orders") {
		t.Error("both groups save to the same path")
	}
}

func TestAnObjectSavedBeforeTheGroupWasInThePathIsStillFoundForItsOwnGroupOnly(t *testing.T) {
	root := t.TempDir()
	mine := applyKind{Kind: "Database", Group: "a.example.com"}
	other := applyKind{Kind: "Database", Group: "b.example.com"}
	path := legacySavedPath(root, "Database", "orders")
	if err := writeObjectFile(path, map[string]any{"apiVersion": "a.example.com/v1", "kind": "Database"}); err != nil {
		t.Fatal(err)
	}

	_, foundMine, _ := loadSaved(root, mine, "orders")
	_, foundOther, _ := loadSaved(root, other, "orders")

	if !foundMine || foundOther {
		t.Errorf("own group found %v, other group found %v", foundMine, foundOther)
	}
}

func TestAFileOfAKindWhoseSchemaHasNoSpecIsAppliedWithoutPanicking(t *testing.T) {
	a := newApplyTest(t)
	kind := applyKind{
		Kind: "Flag", Group: "apply.example.com", Namespaced: true,
		Version: "v1",
		Schema: &apiextensionsv1.JSONSchemaProps{
			Type:       "object",
			Properties: map[string]apiextensionsv1.JSONSchemaProps{"data": {Type: "string"}},
		},
	}
	c := console.New(nil, &a.stdout, &a.stderr)
	run := &applyRun{c: c, kinds: []applyKind{kind}, flags: applyFlags{dryRun: true}}
	target := applyTarget{kind: kind, namespace: "db", name: "one"}

	err := run.applyDocument(t.Context(), target, map[string]any{"x": int64(1)})

	if err != nil {
		t.Fatal(err)
	}
}
