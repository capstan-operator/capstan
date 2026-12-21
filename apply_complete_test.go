package operator

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/rest"

	"github.com/capstan-operator/capstan/console"
)

func (a *applyTest) complete(t *testing.T, setup clusterSetup, args ...string) []string {
	t.Helper()
	a.stdout.Reset()
	c := console.New(nil, &a.stdout, &a.stderr)
	root := newRoot(t.Context(), c, nil)
	root.AddCommand(apply{applyOptions}.commandWith(t.Context(), c, setup))
	root.SetArgs(append([]string{"__complete", "apply"}, args...))
	if err := root.ExecuteContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(a.stdout.String()), "\n")

	return lines[:len(lines)-1]
}

func (a *applyTest) setup() clusterSetup { return clusterSetup{dir: a.dir, restCfg: noCluster} }

func TestCompletingTheFirstArgumentListsTheKindsWithTheirDescriptions(t *testing.T) {
	a := newApplyTest(t)

	got := a.complete(t, a.setup(), "")

	if !slices.Contains(got, "Database\tA managed database.") {
		t.Errorf("no Database with a description in %v", got)
	}
}

func TestCompletingTheNameListsTheSavedObjectsWithoutACluster(t *testing.T) {
	a := newApplyTest(t)
	writeSaved(t, a.dir, "orders", validSpec)
	writeSaved(t, a.dir, "billing", validSpec)

	got := a.complete(t, a.setup(), "Database", "")

	if want := []string{"billing", "orders"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestCompletingTheNameAddsTheObjectsOfTheClusterOnce(t *testing.T) {
	a := newClusterApply(t)
	if err := a.run(t, "", "Database", "complete-me", "-n", "db", "--no-wait", "--set", "engine=mysql", "--set", "storage.class=fast"); err != nil {
		t.Fatal(err)
	}
	writeSaved(t, a.dir, "complete-me", validSpec)
	writeSaved(t, a.dir, "only-saved", validSpec)
	setup := clusterSetup{dir: a.dir, restCfg: func(clusterFlags) (*rest.Config, error) { return a.cfg, nil }}

	got := a.complete(t, setup, "-n", "db", "Database", "")

	for _, want := range []string{"complete-me", "only-saved"} {
		if count := strings.Count(strings.Join(got, "\n"), want); count != 1 {
			t.Errorf("%q appears %d times in %v", want, count, got)
		}
	}
}

func TestCompletingSetListsTheFieldPathsEndingWithAnEqualSign(t *testing.T) {
	a := newApplyTest(t)

	got := a.complete(t, a.setup(), "Database", "orders", "--set", "")

	for _, want := range []string{"engine=", "replicas=", "storage.size=", "storage.class=", "backup.keep=", "schemas[0].name=", "tags=", "labels."} {
		if !slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, want) }) {
			t.Errorf("no %q in %v", want, got)
		}
	}
}

func TestCompletingSetNarrowsThePathsToWhatTheWordStartsWith(t *testing.T) {
	a := newApplyTest(t)

	got := a.complete(t, a.setup(), "Database", "orders", "--set", "storage.")

	for _, line := range got {
		if !strings.HasPrefix(line, "storage.") {
			t.Errorf("%q does not start with storage.", line)
		}
	}
	if len(got) != 2 {
		t.Errorf("got %v, want storage.class= and storage.size=", got)
	}
}

func TestCompletingASetValueOffersTheEnumAndTheBooleans(t *testing.T) {
	a := newApplyTest(t)

	engines := a.complete(t, a.setup(), "Database", "orders", "--set", "engine=")
	paused := a.complete(t, a.setup(), "Database", "orders", "--set", "paused=t")

	if !slices.Equal(engines, []string{"engine=postgres", "engine=mysql"}) && !slices.Equal(engines, []string{"engine=mysql", "engine=postgres"}) {
		t.Errorf("engines %v", engines)
	}
	if !slices.Equal(paused, []string{"paused=true"}) {
		t.Errorf("paused %v", paused)
	}
}

func TestCompletingTheNameGivesUpOnAClusterThatDoesNotAnswer(t *testing.T) {
	a := newApplyTest(t)
	writeSaved(t, a.dir, "orders", validSpec)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })
	previous := completionTimeout
	completionTimeout = 200 * time.Millisecond
	t.Cleanup(func() { completionTimeout = previous })
	setup := clusterSetup{dir: a.dir, restCfg: func(clusterFlags) (*rest.Config, error) { return &rest.Config{Host: server.URL}, nil }}

	started := time.Now()
	got := a.complete(t, setup, "-n", "db", "Database", "")

	if !slices.Equal(got, []string{"orders"}) || time.Since(started) > 3*time.Second {
		t.Errorf("got %v after %v", got, time.Since(started))
	}
}
