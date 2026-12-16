package operator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeEditor(t *testing.T, edits ...string) (captured string) {
	t.Helper()
	dir := t.TempDir()
	captured = filepath.Join(dir, "captured.yaml")
	script := "#!/bin/sh\ncount=$(cat '" + dir + "/count' 2>/dev/null || echo 0)\ncount=$((count + 1))\necho $count > '" + dir + "/count'\ncp \"$1\" '" + captured + "'\n"
	for i, edit := range edits {
		path := filepath.Join(dir, "edit"+string(rune('1'+i)))
		if err := os.WriteFile(path, []byte(edit), 0o644); err != nil {
			t.Fatal(err)
		}
		script += "[ $count = " + string(rune('1'+i)) + " ] && cp '" + path + "' \"$1\"\n"
	}
	script += "exit 0\n"
	editor := filepath.Join(dir, "editor.sh")
	if err := os.WriteFile(editor, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", editor)

	return captured
}

const editedDatabase = databaseYAML + "  engine: mysql\n  storage:\n    class: fast\n"

func TestEditOpensTheEditorWithAFactLineAboveEveryField(t *testing.T) {
	captured := fakeEditor(t, editedDatabase)
	a := newApplyTest(t)

	err := a.run(t, "", "Database", "orders", "-n", "db", "--edit", "--dry-run", "--set", "tags=x")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	data, err := os.ReadFile(captured)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"  # required · one of \"postgres\", \"mysql\"\n  # engine:\n",
		"  # default 1 · min 1, max 9\n  # replicas: 1\n",
		"  storage:\n    # required · pattern ^[a-z][a-z0-9-]*$\n    # class:\n",
		"  # at most 3 items\n  tags:\n    - x\n",
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("the editor file has no %q:\n%s", want, data)
		}
	}
	if a.stdout.String() != editedDatabase {
		t.Errorf("got:\n%s", a.stdout.String())
	}
}

func TestAnEditThatDoesNotValidateIsShownAndTheEditorOpensAgain(t *testing.T) {
	invalid := databaseYAML + "  engine: oracle\n  storage:\n    class: fast\n"
	fakeEditor(t, invalid, editedDatabase)
	a := newApplyTest(t)

	err := a.run(t, answers("y"), "Database", "orders", "-n", "db", "--edit", "--dry-run")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	if !strings.Contains(a.stderr.String(), "engine") || a.stdout.String() != editedDatabase {
		t.Errorf("stdout:\n%s\nstderr:\n%s", a.stdout.String(), a.stderr.String())
	}
}

func TestEditNeedsATerminal(t *testing.T) {
	a := newApplyTest(t)

	err := a.runWithoutTerminal(t, "Database", "orders", "--edit", "--dry-run")

	if err == nil || !strings.Contains(err.Error(), "--edit needs a terminal") {
		t.Fatalf("error %v", err)
	}
}
