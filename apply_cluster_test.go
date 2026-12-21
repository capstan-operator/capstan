package operator

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/capstan-operator/capstan/console"
)

var namespaceOnce sync.Once

type clusterApply struct {
	*applyTest
	cfg *rest.Config
	cl  client.Client
}

func newClusterApply(t *testing.T) *clusterApply {
	t.Helper()
	cfg := startApplyEnvironment(t)
	cl, err := client.New(cfg, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	namespaceOnce.Do(func() {
		if err := cl.Create(context.Background(), &corev1.Namespace{Name: "db"}); err != nil && !apierrors.IsAlreadyExists(err) {
			t.Fatal(err)
		}
	})

	clean := func() {
		for _, kind := range []string{"Database", "Timer"} {
			obj := &unstructured.Unstructured{}
			obj.SetAPIVersion("apply.example.com/v1")
			obj.SetKind(kind)
			if err := cl.DeleteAllOf(context.Background(), obj, client.InNamespace("db")); err != nil {
				t.Fatal(err)
			}
		}
	}
	clean()
	t.Cleanup(clean)

	return &clusterApply{applyTest: newApplyTest(t), cfg: cfg, cl: cl}
}

func (a *clusterApply) run(t *testing.T, input string, args ...string) error {
	t.Helper()
	a.stdout.Reset()
	a.stderr.Reset()
	c := console.New(strings.NewReader(input), &a.stdout, &a.stderr)
	if input == "" {
		c = console.New(nil, &a.stdout, &a.stderr)
	}
	c.Args = args
	setup := clusterSetup{dir: a.dir, restCfg: func(clusterFlags) (*rest.Config, error) { return a.cfg, nil }}

	return apply{applyOptions}.runWith(t.Context(), c, setup)
}

func (a *clusterApply) object(t *testing.T, name string) *unstructured.Unstructured {
	t.Helper()
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion("apply.example.com/v1")
	obj.SetKind("Database")
	if err := a.cl.Get(t.Context(), client.ObjectKey{Namespace: "db", Name: name}, obj); err != nil {
		t.Fatal(err)
	}

	return obj
}

func (a *clusterApply) condition(t *testing.T, name, status, reason, message string) {
	t.Helper()
	obj := a.object(t, name)
	condition := map[string]any{
		"type": "Ready", "status": status, "reason": reason, "message": message,
		"lastTransitionTime": time.Now().UTC().Format(time.RFC3339), "observedGeneration": obj.GetGeneration(),
	}
	obj.Object["status"] = map[string]any{"conditions": []any{condition}}
	if err := a.cl.Status().Update(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
}

func (a *clusterApply) conditionAfter(t *testing.T, delay time.Duration, name, status, reason, message string) {
	t.Helper()
	done := make(chan struct{})
	t.Cleanup(func() { <-done })
	go func() {
		defer close(done)
		time.Sleep(delay)
		obj := &unstructured.Unstructured{}
		obj.SetAPIVersion("apply.example.com/v1")
		obj.SetKind("Database")
		if err := a.cl.Get(context.Background(), client.ObjectKey{Namespace: "db", Name: name}, obj); err != nil {
			t.Errorf("get %s: %v", name, err)
			return
		}
		condition := map[string]any{
			"type": "Ready", "status": status, "reason": reason, "message": message,
			"lastTransitionTime": time.Now().UTC().Format(time.RFC3339), "observedGeneration": obj.GetGeneration(),
		}
		obj.Object["status"] = map[string]any{"conditions": []any{condition}}
		if err := a.cl.Status().Update(context.Background(), obj); err != nil {
			t.Errorf("status of %s: %v", name, err)
		}
	}()
}

var elapsedLine = regexp.MustCompile(`(?m)^Ready +\d`)

func TestApplyCreatesTheObjectWithTheCapstanFieldManagerAndSavesIt(t *testing.T) {
	a := newClusterApply(t)

	err := a.run(t, "", "Database", "created", "-n", "db", "--no-wait", "--save", filepath.Join(a.dir, "samples"),
		"--set", "engine=mysql", "--set", "storage.class=fast", "--set", "tags=a")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	obj := a.object(t, "created")
	if engine, _, _ := unstructured.NestedString(obj.Object, "spec", "engine"); engine != "mysql" {
		t.Errorf("spec of the cluster object: %v", obj.Object["spec"])
	}
	var managers []string
	for _, entry := range obj.GetManagedFields() {
		managers = append(managers, entry.Manager)
	}
	if len(managers) != 1 || managers[0] != "capstan" {
		t.Errorf("field managers %v", managers)
	}
	for _, path := range []string{
		filepath.Join(a.dir, "bin", "apis", "database.apply.example.com", "created.yaml"),
		filepath.Join(a.dir, "samples", "database.apply.example.com", "created.yaml"),
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var saved map[string]any
		if err := yaml.Unmarshal(data, &saved); err != nil {
			t.Fatal(err)
		}
		if spec, _ := saved["spec"].(map[string]any); spec["engine"] != "mysql" || spec["replicas"] != nil {
			t.Errorf("%s holds %v, want the answers without the defaults", path, saved)
		}
	}
}

func TestApplyWaitsForTheReadyConditionAndPrintsHowLongItTook(t *testing.T) {
	a := newClusterApply(t)
	a.conditionAfter(t, 700*time.Millisecond, "waits", "True", "Ready", "")

	err := a.run(t, "", "Database", "waits", "-n", "db", "--set", "engine=mysql", "--set", "storage.class=fast")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	if !elapsedLine.MatchString(a.stderr.String()) {
		t.Errorf("no Ready line with a time:\n%s", a.stderr.String())
	}
}

func TestAFailedReadyConditionStopsTheWaitAndShowsItsReasonAndMessage(t *testing.T) {
	a := newClusterApply(t)
	a.conditionAfter(t, 700*time.Millisecond, "fails", "False", "Failed", "the disk is gone")

	err := a.run(t, "", "Database", "fails", "-n", "db", "--set", "engine=mysql", "--set", "storage.class=fast")

	if err == nil || !strings.Contains(err.Error(), "fails is not ready") {
		t.Fatalf("error %v", err)
	}
	if !strings.Contains(a.stderr.String(), "Failed: the disk is gone") {
		t.Errorf("stderr:\n%s", a.stderr.String())
	}
}

func TestTheWaitEndsAtTheTimeoutWithTheLastReasonThatTheObjectGave(t *testing.T) {
	a := newClusterApply(t)
	a.conditionAfter(t, 500*time.Millisecond, "slow", "False", "Progressing", "1/3 pods")

	err := a.run(t, "", "Database", "slow", "-n", "db", "--timeout", "2s", "--set", "engine=mysql", "--set", "storage.class=fast")

	if err == nil || !strings.Contains(err.Error(), "not ready after 2s") {
		t.Fatalf("error %v", err)
	}
	if !strings.Contains(a.stderr.String(), "Progressing: 1/3 pods") {
		t.Errorf("stderr:\n%s", a.stderr.String())
	}
}

func TestAReadyConditionOfAnOlderGenerationDoesNotEndTheWait(t *testing.T) {
	a := newClusterApply(t)
	if err := a.run(t, "", "Database", "regen", "-n", "db", "--no-wait", "--set", "engine=mysql", "--set", "storage.class=fast"); err != nil {
		t.Fatal(err)
	}
	a.condition(t, "regen", "True", "Ready", "")
	a.conditionAfter(t, 900*time.Millisecond, "regen", "True", "Ready", "")
	start := time.Now()
	err := a.run(t, "", "Database", "regen", "-n", "db", "--set", "replicas=5")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	if took := time.Since(start); took < 800*time.Millisecond {
		t.Errorf("the wait ended after %s, before the condition of the new generation", took)
	}
}

func TestAnObjectThatExistsInTheClusterStartsEveryPromptFromItsValuesAndWinsOverTheSavedFile(t *testing.T) {
	a := newClusterApply(t)
	if err := a.run(t, "", "Database", "present", "-n", "db", "--no-wait", "--set", "engine=mysql", "--set", "replicas=5", "--set", "storage.class=fast", "--set", "tags=a,b"); err != nil {
		t.Fatal(err)
	}
	writeSaved(t, a.dir, "present", "engine: postgres\nstorage:\n  class: other\n")

	err := a.run(t, strings.Repeat("\n", 40), "Database", "present", "-n", "db", "--dry-run")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	var printed map[string]any
	if err := yaml.Unmarshal(a.stdout.Bytes(), &printed); err != nil {
		t.Fatalf("%v\nstdout:\n%s\nstderr:\n%s", err, a.stdout.String(), a.stderr.String())
	}
	want := a.object(t, "present").Object["spec"]
	if diff := strings.TrimSpace(mustYAML(t, printed["spec"])); diff != strings.TrimSpace(mustYAML(t, want)) {
		t.Errorf("printed spec:\n%s\ncluster spec:\n%s", diff, mustYAML(t, want))
	}
	if strings.Contains(a.stderr.String(), "Reuse") || !strings.Contains(a.stderr.String(), "exists") {
		t.Errorf("stderr:\n%s", a.stderr.String())
	}
}

func mustYAML(t *testing.T, v any) string {
	t.Helper()
	data, err := yaml.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func TestAnObjectThatWasDeletedIsAppliedAgainFromItsSavedFile(t *testing.T) {
	a := newClusterApply(t)
	if err := a.run(t, "", "Database", "gone", "-n", "db", "--no-wait", "--set", "engine=mysql", "--set", "storage.class=fast"); err != nil {
		t.Fatal(err)
	}
	if err := a.cl.Delete(t.Context(), a.object(t, "gone")); err != nil {
		t.Fatal(err)
	}

	err := a.run(t, answers("y"), "Database", "gone", "-n", "db", "--no-wait")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	if engine, _, _ := unstructured.NestedString(a.object(t, "gone").Object, "spec", "engine"); engine != "mysql" {
		t.Errorf("the recreated object has engine %q", engine)
	}
}

func TestAllAppliesEverySavedObjectWithOneLineEach(t *testing.T) {
	a := newClusterApply(t)
	writeSaved(t, a.dir, "all-one", validSpec)
	writeSaved(t, a.dir, "all-two", validSpec)

	err := a.run(t, "", "--all", "--no-wait")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	a.object(t, "all-one")
	a.object(t, "all-two")
	if got := strings.Count(a.stderr.String(), "Applied Database"); got != 2 {
		t.Errorf("%d task lines:\n%s", got, a.stderr.String())
	}
}

func TestAFileIsValidatedThenAppliedWithItsOwnNamespace(t *testing.T) {
	a := newClusterApply(t)
	file := filepath.Join(a.dir, "orders.yaml")
	body := strings.Replace(databaseYAML, "orders", "fromfile", 1) + "  engine: mysql\n  storage:\n    class: fast\n"
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	err := a.run(t, "", "-f", file, "--no-wait")

	if err != nil {
		t.Fatalf("%v\n%s", err, a.stderr.String())
	}
	a.object(t, "fromfile")
}

func TestADurationThatIsNotADurationIsRefusedBeforeItReachesTheCluster(t *testing.T) {
	a := newClusterApply(t)
	file := filepath.Join(a.dir, "timer.yaml")
	body := "apiVersion: apply.example.com/v1\nkind: Timer\nmetadata:\n  name: bad\n  namespace: db\nspec:\n  every: 5 minutes\n"
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	err := a.run(t, "", "-f", file)

	if err == nil || !strings.Contains(err.Error(), "is not valid") {
		t.Fatalf("error %v", err)
	}
}
