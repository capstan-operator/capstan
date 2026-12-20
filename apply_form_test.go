package operator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
)

func answers(lines ...string) string { return strings.Join(lines, "\n") + "\n" }

func TestTheFormAsksWhatHasNoDefaultAndLeavesDefaultsOutOfTheYAML(t *testing.T) {
	a := newApplyTest(t)
	input := answers(
		"2",
		"n",
		"",
		"n",
		"n",
		"y",
		"fast",
		"",
		"",
		"",
	)

	err := a.run(t, input, "Database", "orders", "-n", "db", "--dry-run")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	if want := databaseYAML + "  engine: mysql\n  storage:\n    class: fast\n"; a.stdout.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", a.stdout.String(), want)
	}
	for _, asked := range []string{"engine", "Configure backup?", "labels", "paused?", "Add a schema?", "storage › class", "tags[0]", "Edit optional fields?"} {
		if !strings.Contains(a.stderr.String(), asked) {
			t.Errorf("the form did not ask %q:\n%s", asked, a.stderr.String())
		}
	}
	for _, skipped := range []string{"replicas ", "storage › size"} {
		if strings.Contains(strings.ReplaceAll(a.stderr.String(), "1) replicas", ""), skipped) {
			t.Errorf("the form asked %q, which has a default:\n%s", skipped, a.stderr.String())
		}
	}
}

func TestAnOptionalFieldThatIsPickedIsAskedWithItsLimitsCheckedLive(t *testing.T) {
	a := newApplyTest(t)
	input := answers("1", "n", "", "n", "n", "n", "", "1", "0", "10", "3")

	err := a.run(t, input, "Database", "orders", "--dry-run", "--set", "storage.class=fast", "--set", "storage.size=1Gi")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	if !strings.Contains(a.stdout.String(), "  replicas: 3\n") {
		t.Errorf("got:\n%s", a.stdout.String())
	}
	for _, refusal := range []string{"at least 1", "at most 9"} {
		if !strings.Contains(a.stderr.String(), refusal) {
			t.Errorf("no refusal %q:\n%s", refusal, a.stderr.String())
		}
	}
}

func TestAnAnswerOutsideThePatternIsRefusedAndAskedAgain(t *testing.T) {
	a := newApplyTest(t)
	input := answers("1", "n", "", "n", "n", "y", "Fast Disk", "fast", "", "", "")

	err := a.run(t, input, "Database", "orders", "--dry-run")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	if !strings.Contains(a.stderr.String(), `"Fast Disk" does not match ^[a-z][a-z0-9-]*$`) || !strings.Contains(a.stdout.String(), "class: fast\n") {
		t.Errorf("stdout:\n%s\nstderr:\n%s", a.stdout.String(), a.stderr.String())
	}
}

func TestListsAndMapsTakeOneValuePerLineAndAnEmptyLineEndsThem(t *testing.T) {
	a := newApplyTest(t)
	input := answers(
		"1", "n",
		"team=db", "novalue", "tier=gold", "",
		"n",
		"y", "orders", "", "y", "billing", "ops", "n",
		"y", "fast", "",
		"a", "b", "c",
		"",
	)

	err := a.run(t, input, "Database", "orders", "--dry-run", "-n", "db")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	want := databaseYAML + `  engine: postgres
  labels:
    team: db
    tier: gold
  schemas:
  - name: orders
  - name: billing
    owner: ops
  storage:
    class: fast
  tags:
  - a
  - b
  - c
`
	if a.stdout.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s\nstderr:\n%s", a.stdout.String(), want, a.stderr.String())
	}
	if !strings.Contains(a.stderr.String(), "write key=value") {
		t.Errorf("no refusal of a line without =:\n%s", a.stderr.String())
	}
	if strings.Contains(a.stderr.String(), "tags[3]") {
		t.Errorf("the list asked past its maximum of 3 items:\n%s", a.stderr.String())
	}
}

func TestACELRuleThatFailsAsksAgainOnlyTheFieldsItReferences(t *testing.T) {
	a := newApplyTest(t)
	input := answers(
		"1",
		"y", "5", "1",
		"5", "6",
		"n", "n", "n", "",
	)

	err := a.run(t, input, "Database", "orders", "--dry-run", "--set", "labels.a=b", "--set", "storage.class=fast", "--set", "storage.size=1Gi")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	if !strings.Contains(a.stdout.String(), "  backup:\n    hourly: 5\n    keep: 6\n") {
		t.Errorf("got:\n%s", a.stdout.String())
	}
	stderr := a.stderr.String()
	if !strings.Contains(stderr, "keep must be at least hourly") {
		t.Errorf("the CEL message is not shown:\n%s", stderr)
	}
	for field, want := range map[string]int{"backup › keep": 2, "backup › hourly": 2, "engine": 1} {
		if got := strings.Count(stderr, field); got != want {
			t.Errorf("%q asked %d times, want %d:\n%s", field, got, want, stderr)
		}
	}
}

func writeSaved(t *testing.T, dir, name, spec string) {
	t.Helper()
	path := legacySavedPath(filepath.Join(dir, savedRoot), "Database", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "apiVersion: apply.example.com/v1\nkind: Database\nmetadata:\n  name: " + name + "\n  namespace: db\nspec:\n" + indent(strings.TrimRight(spec, "\n"), "  ") + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestADurationFieldRefusesFiveMinutesAndAcceptsFiveM(t *testing.T) {
	a := newApplyTest(t)

	err := a.run(t, answers("5 minutes", "5m"), "Timer", "tick", "--dry-run", "-n", "db")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	if !strings.Contains(a.stderr.String(), `"5 minutes" is not a duration`) || !strings.Contains(a.stdout.String(), "  every: 5m\n") {
		t.Errorf("stdout:\n%s\nstderr:\n%s", a.stdout.String(), a.stderr.String())
	}
}

func TestACELRuleThatFailsOnlyOnFieldsGivenWithSetStopsWithAnErrorInsteadOfLooping(t *testing.T) {
	a := newApplyTest(t)
	input := answers("1", "n", "n", "n", "")

	err := a.run(t, input, "Database", "orders", "--dry-run", "--set", "backup.hourly=5", "--set", "backup.keep=1", "--set", "labels.a=b", "--set", "storage.class=fast", "--set", "storage.size=1Gi")

	if err == nil || !strings.Contains(err.Error(), "keep must be at least hourly") {
		t.Fatalf("got %v\n%s", err, a.stderr.String())
	}
}

func TestADefaultHintCutsAtACharacterNotInTheMiddleOfOne(t *testing.T) {
	n := &node{}
	n.Default = &apiextensionsv1.JSON{Raw: []byte(`"` + strings.Repeat("é", 30) + `"`)}

	got := defaultHint(n)

	if !utf8.ValidString(got) {
		t.Errorf("invalid UTF-8: %q", got)
	}
}
