package operatortest_test

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"
	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func TestADeleteHandlerThatRefusesDeniesARealDeleteWithTheMessage(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(_ *operator.Request, _, old *fixture.Cache) error {
			return operator.Invalid("metadata.name", "%s is protected", old.Name)
		}).OnDelete()
	})
	cluster.Create(cache(1))

	cluster.AssertDeleteRejected[fixture.Cache]("sessions", "metadata.name: sessions is protected")
}

func TestADeleteHandlerRecordsAnEventThatNamesTheUserWhoAskedForTheDelete(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(r *operator.Request, _, old *fixture.Cache) error {
			r.Event(operator.Normal, "DeleteRequested", "%s asked to delete %s", r.User().Username, old.Name)

			return nil
		}).OnDelete()
	})
	cluster.Create(cache(1))

	cluster.Delete[fixture.Cache]("sessions", operatortest.By("ada@acme.io", "storage-admins"))

	cluster.AssertEventMessage("sessions", operator.Normal, "DeleteRequested", "ada@acme.io asked to delete sessions")
	cluster.AssertMissing[fixture.Cache]("sessions")
}

func TestADeleteHandlerThatAllowsLetsTheDeleteThroughAndSeesTheGroupsOfTheRequester(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(r *operator.Request, obj, _ *fixture.Cache) error {
			if obj != nil || r.Operation() != "DELETE" {
				return operator.Invalid("", "unexpected %v %s", obj, r.Operation())
			}
			if r.User().Username != "ada@acme.io" || len(r.User().Groups) < 2 {
				return operator.Invalid("", "unexpected user %+v", r.User())
			}

			return nil
		}).OnDelete()
	})
	cluster.Create(cache(1))

	cluster.Delete[fixture.Cache]("sessions", operatortest.By("ada@acme.io", "storage-admins"))

	cluster.AssertMissing[fixture.Cache]("sessions")
}

func TestADryRunDeleteGoesThroughTheHandlerAndKeepsTheObject(t *testing.T) {
	var mu sync.Mutex
	var calls []bool
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(r *operator.Request, _, _ *fixture.Cache) error {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, r.DryRun())

			return nil
		}).OnDelete()
	})
	cluster.Create(cache(1))
	mu.Lock()
	calls = nil
	mu.Unlock()

	cluster.Delete[fixture.Cache]("sessions", operatortest.DryRun())

	cluster.AssertExists[fixture.Cache]("sessions")
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 1 || !calls[0] {
		t.Fatalf("handler calls with DryRun() = %v, want [true]", calls)
	}
}

func TestAValidateHandlerWithoutOnDeleteNeverSeesADelete(t *testing.T) {
	var mu sync.Mutex
	var deletes int
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(r *operator.Request, _, _ *fixture.Cache) error {
			mu.Lock()
			defer mu.Unlock()
			if r.Operation() == "DELETE" {
				deletes++
			}

			return nil
		})
	})
	cluster.Create(cache(1))

	cluster.Delete[fixture.Cache]("sessions")

	cluster.AssertMissing[fixture.Cache]("sessions")
	mu.Lock()
	defer mu.Unlock()
	if deletes != 0 {
		t.Fatalf("the handler saw %d deletes, want 0", deletes)
	}
}

func TestBuildWritesTheDeleteRuleAndNoneOnDryRunSideEffectsForAnOnDeleteHandler(t *testing.T) {
	opts := webhooksOf(func(c *operator.Router) {
		c.Validate(func(_ *operator.Request, _, _ *fixture.Cache) error { return nil }).OnDelete()
	})

	dir := inTempProject(t)

	operatortest.New(t, opts).Operator().Command("build", "--out=deploy", "--service=caches-svc", "--namespace=caches-system").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/webhooks/validating.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	snaps.MatchSnapshot(t, string(data))
}

func TestBuildFailsWithAClearErrorForAMutateHandlerThatUsesOnDelete(t *testing.T) {
	opts := webhooksOf(func(c *operator.Router) {
		c.Mutate(func(_ *operator.Request, _ *fixture.Cache) {}).OnDelete()
	})
	cluster := operatortest.New(t, opts)
	inTempProject(t)

	out := cluster.Operator().Command("build")

	if out.Code == 0 || !strings.Contains(out.Stderr, "mutate Cache handler cannot use OnDelete") {
		t.Fatalf("code = %d, stderr = %s", out.Code, out.Stderr)
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

func captureLogs(t *testing.T) *lockedBuffer {
	t.Helper()
	out := &lockedBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(out, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	return out
}

func deleteAsNamespaceController(t *testing.T, cluster *operatortest.Cluster, namespace, name string) {
	t.Helper()
	cfg := rest.CopyConfig(cluster.RESTConfig())
	cfg.Impersonate = rest.ImpersonationConfig{
		UserName: "system:serviceaccount:kube-system:namespace-controller",
		Groups:   []string{"system:masters", "system:serviceaccounts", "system:authenticated"},
	}
	api, err := client.New(cfg, client.Options{Scheme: cluster.Client().Scheme()})
	if err != nil {
		t.Fatal(err)
	}
	if err := api.Delete(t.Context(), &fixture.Cache{Name: name, Namespace: namespace}); err != nil {
		t.Fatalf("delete %s/%s: %v", namespace, name, err)
	}
}

func terminatingNamespaceWithACache(t *testing.T, cluster *operatortest.Cluster) string {
	t.Helper()
	namespace := cluster.OtherNamespace()
	api := cluster.Client()
	sessions := cache(1)
	sessions.Namespace = namespace
	if err := api.Create(t.Context(), sessions); err != nil {
		t.Fatal(err)
	}
	if err := api.Delete(t.Context(), &corev1.Namespace{Name: namespace}); err != nil {
		t.Fatal(err)
	}

	return namespace
}

func recordingDeleteHandler(c *operator.Router) {
	c.Validate(func(r *operator.Request, _, old *fixture.Cache) error {
		r.Event(operator.Normal, "DeleteRequested", "%s asked to delete %s", r.User().Username, old.Name)

		return nil
	}).OnDelete()
}

func TestADeleteInATerminatingNamespaceRecordsTheEventInTheOperatorNamespace(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{
		Resources:   fixture.Resources,
		Name:        "caches",
		Group:       fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) { recordingDeleteHandler(c) },
	}, operatortest.WithExtraNamespace())
	namespace := terminatingNamespaceWithACache(t, cluster)

	deleteAsNamespaceController(t, cluster, namespace, "sessions")

	cluster.AssertEventMessage("sessions", operator.Normal, "DeleteRequested", "system:serviceaccount:kube-system:namespace-controller asked to delete sessions")
	var list eventsv1.EventList
	if err := cluster.Client().List(t.Context(), &list, client.InNamespace(namespace)); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 0 {
		t.Fatalf("the terminating namespace holds %d events", len(list.Items))
	}
	if err := cluster.Client().List(t.Context(), &list, client.InNamespace(cluster.Namespace())); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].Regarding.Namespace != namespace || list.Items[0].Regarding.Name != "sessions" || list.Items[0].Regarding.Kind != "Cache" {
		t.Fatalf("events in the operator namespace = %+v", list.Items)
	}
}

func TestADeleteHandlerEventIsAlsoWrittenToTheLogWithTheRequester(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{
		Resources:   fixture.Resources,
		Name:        "caches",
		Group:       fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) { recordingDeleteHandler(c) },
	}, operatortest.WithExtraNamespace())
	namespace := terminatingNamespaceWithACache(t, cluster)
	logs := captureLogs(t)

	deleteAsNamespaceController(t, cluster, namespace, "sessions")

	cluster.AssertEventMessage("sessions", operator.Normal, "DeleteRequested", "asked to delete sessions")
	for _, want := range []string{
		`"msg":"event recorded by a webhook"`,
		`"reason":"DeleteRequested"`,
		`"kind":"Cache"`,
		`"namespace":"` + namespace + `"`,
		`"name":"sessions"`,
		`"user":"system:serviceaccount:kube-system:namespace-controller"`,
		`"system:serviceaccounts"`,
		`"operation":"DELETE"`,
		`"dry_run":false`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("the log lacks %s:\n%s", want, logs.String())
		}
	}
}

func TestBuildGivesTheOperatorNamespaceARoleToCreateEventsForAWatchNamespaceDeploy(t *testing.T) {
	cluster := operatortest.New(t, webhooksOf(recordingDeleteHandler))
	dir := inTempProject(t)

	cluster.Operator().Command("build", "--watch-namespace=apps", "--namespace=ops").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for _, doc := range documents(t, string(data)) {
		if doc.GetKind() == "Role" && doc.GetNamespace() == "ops" && strings.Contains(documentOf(t, doc), `"events"`) {
			events = append(events, doc.GetName())
		}
	}
	if len(events) != 1 || events[0] != "caches-events" {
		t.Fatalf("roles with events in the operator namespace = %v\n%s", events, data)
	}
}
