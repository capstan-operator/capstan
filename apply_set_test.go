package operator

import (
	"errors"
	"strings"
	"testing"

	"github.com/capstan-operator/capstan/internal/diag"
)

const databaseYAML = `apiVersion: apply.example.com/v1
kind: Database
metadata:
  name: orders
  namespace: db
spec:
`

func TestSetWritesNestedPathsListItemsAndMapKeysIntoTheSpec(t *testing.T) {
	a := newApplyTest(t)

	err := a.runWithoutTerminal(t, "Database", "orders", "-n", "db", "--dry-run",
		"--set", "engine=mysql", "--set", "replicas=3", "--set", "storage.size=20Gi", "--set", "storage.class=fast",
		"--set", "schemas[0].name=orders", "--set", "schemas[1].name=billing", "--set", "schemas[1].owner=ops",
		"--set", "labels.team=db", "--set", "tags=a,b", "--set", "paused=true")

	if err != nil {
		t.Fatal(err)
	}
	want := databaseYAML + `  engine: mysql
  labels:
    team: db
  paused: true
  replicas: 3
  schemas:
  - name: orders
  - name: billing
    owner: ops
  storage:
    class: fast
    size: 20Gi
  tags:
  - a
  - b
`
	if got := a.stdout.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestSetRefusesWhatTheSchemaCannotHold(t *testing.T) {
	for name, tc := range map[string]struct{ set, want string }{
		"a field that does not exist, with the closest name": {"replica=3", "unknown field replica, did you mean replicas"},
		"a field under a scalar":                             {"engine.name=x", "name is not a field here"},
		"a text for an integer":                              {"replicas=many", `"many" is not an integer`},
		"a text for a quantity":                              {"storage.size=big", `"big" is not a quantity`},
		"a text for a boolean":                               {"paused=maybe", `"maybe" is not true or false`},
		"a list index that skips an item":                    {"schemas[2].name=x", "the list has 0 items, so the next index is [0]"},
		"a bad index":                                        {"schemas[x].name=x", "expected a number such as [0]"},
		"a path without a value":                             {"replicas", "expected path=value"},
		"a dot field on a list":                              {"tags.first=x", "first is not a field here"},
	} {
		t.Run(name, func(t *testing.T) {
			a := newApplyTest(t)

			err := a.runWithoutTerminal(t, "Database", "orders", "--dry-run", "--set", tc.set)

			d, ok := errors.AsType[*diag.Diagnostic](err)
			if !ok || !strings.Contains(d.Error(), tc.want) {
				t.Fatalf("error %v, want it to contain %q", err, tc.want)
			}
			if a.stdout.Len() != 0 {
				t.Errorf("a refused --set printed %q", a.stdout.String())
			}
		})
	}
}

func TestWithoutATerminalTheMissingRequiredFieldsComeBackAsSetPaths(t *testing.T) {
	a := newApplyTest(t)

	err := a.runWithoutTerminal(t, "Database", "orders", "--dry-run", "--set", "storage.size=1Gi")

	d, ok := errors.AsType[*diag.Diagnostic](err)
	if !ok {
		t.Fatalf("error %v", err)
	}
	if got := strings.Join(d.Helps, "\n"); got != "add --set engine=<value>\nadd --set storage.class=<value>" {
		t.Errorf("helps:\n%s", got)
	}
}

func TestWithoutATerminalAKindAndANameAreRequired(t *testing.T) {
	a := newApplyTest(t)

	if err := a.runWithoutTerminal(t); err == nil || !strings.Contains(err.Error(), "needs a kind") {
		t.Errorf("no kind: %v", err)
	}
	if err := a.runWithoutTerminal(t, "Database"); err == nil || !strings.Contains(err.Error(), "needs a name") {
		t.Errorf("no name: %v", err)
	}
}

func TestAnUnknownKindListsTheKindsOfTheOperator(t *testing.T) {
	a := newApplyTest(t)

	err := a.runWithoutTerminal(t, "Databse", "orders")

	d, ok := errors.AsType[*diag.Diagnostic](err)
	if !ok || !strings.Contains(strings.Join(d.Notes, "\n"), "Database") {
		t.Fatalf("error %v", err)
	}
	if _, ok := errors.AsType[errUnknownKind](err); !ok {
		t.Errorf("error %T, want errUnknownKind", err)
	}
	if !strings.Contains(strings.Join(d.Helps, "\n"), "capstan apply ") {
		t.Errorf("helps %v, want the apply command", d.Helps)
	}
}

func TestASetWithYAMLFillsAWholeStructAtOnce(t *testing.T) {
	a := newApplyTest(t)

	err := a.runWithoutTerminal(t, "Database", "orders", "-n", "db", "--dry-run", "--set", "engine=mysql", "--set", `storage={"class":"fast","size":"2Gi"}`)

	if err != nil {
		t.Fatal(err)
	}
	if want := databaseYAML + "  engine: mysql\n  storage:\n    class: fast\n    size: 2Gi\n"; a.stdout.String() != want {
		t.Errorf("got:\n%s", a.stdout.String())
	}
}
