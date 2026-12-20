package operatortest

import (
	"context"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

type recordedFailure struct {
	testing.TB
	message chan string
}

func (r recordedFailure) Fatalf(format string, _ ...any) {
	r.message <- strings.TrimSpace(format)
	panic(r)
}

func webhookCluster(t *testing.T) (*Cluster, string, environment) {
	t.Helper()
	cluster := New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Validate(func(*operator.Request, *fixture.Cache, *fixture.Cache) error { return nil })
		},
	})
	cluster.boot()
	env, err := sharedEnvironment()
	if err != nil {
		t.Fatal(err)
	}

	return cluster, "https://" + net.JoinHostPort(env.listener.Host, strconv.Itoa(env.listener.Port)), env
}

func waiterFor(cluster *Cluster, tb testing.TB, timeout time.Duration) *Cluster {
	return &Cluster{t: tb, client: cluster.client, namespace: cluster.namespace, timeout: timeout, stopped: cluster.stopped}
}

func TestTheWebhookWaitFailsWhenTheAPIServerNeverCallsTheWebhook(t *testing.T) {
	cluster, _, _ := webhookCluster(t)
	failure := recordedFailure{TB: t, message: make(chan string, 1)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		waiterFor(cluster, failure, 300*time.Millisecond).waitWebhookRouted("never-applied")
	}()

	<-done

	select {
	case message := <-failure.message:
		if !strings.Contains(message, "did not hold") {
			t.Fatalf("message = %q", message)
		}
	default:
		t.Fatal("the wait returned although no webhook was applied")
	}
}

func TestTheWebhookWaitReturnsOnlyOnceTheAPIServerCallsTheWebhook(t *testing.T) {
	cluster, base, env := webhookCluster(t)
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		waiterFor(cluster, t, 30*time.Second).waitWebhookRouted("delayed")
	}()

	select {
	case <-returned:
		t.Fatal("the wait returned before the webhook was applied")
	case <-time.After(300 * time.Millisecond):
	}

	configuration := &admissionregistrationv1.ValidatingWebhookConfiguration{}
	configuration.Name = "delayed-probe-" + cluster.namespace
	configuration.Webhooks = []admissionregistrationv1.ValidatingWebhook{validatingProbe(base, env.caData, cluster.probeKind("delayed"), cluster.namespace)}
	if err := cluster.client.Create(t.Context(), configuration); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cluster.client.Delete(context.WithoutCancel(t.Context()), configuration) })

	select {
	case <-returned:
	case <-time.After(20 * time.Second):
		t.Fatal("the wait did not return after the webhook was applied")
	}
}

func TestEveryWebhookIsScopedToTheNamespaceOfItsTest(t *testing.T) {
	selector := scopedTo(&metav1.LabelSelector{MatchLabels: map[string]string{"quiet": "true"}}, "test-a", "extra-b")

	if selector.MatchLabels["quiet"] != "true" || len(selector.MatchExpressions) != 1 ||
		selector.MatchExpressions[0].Key != namespaceNameLabel || !slices.Equal(selector.MatchExpressions[0].Values, []string{"test-a", "extra-b"}) {
		t.Fatalf("selector = %+v", selector)
	}
}

func TestTwoWebhookClustersRunningInParallelDoNotShareAListener(t *testing.T) {
	for _, name := range []string{"first", "second"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cluster := New(t, operator.Options{
				Resources: fixture.Resources,
				Name:      "caches",
				Group:     fixture.GroupVersion.Group,
				Controllers: func(c *operator.Router, _ *operator.Config) {
					c.Validate(func(_ *operator.Request, _, _ *fixture.Cache) error { return operator.Invalid("spec", "no") })
				},
			})
			cluster.AssertCreateRejected(&fixture.Cache{Name: "sessions"}, "no")
		})
	}
}

func TestAnOldEventInDefaultForTheSameNameIsNotMatched(t *testing.T) {
	env, err := sharedEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	api, err := client.New(env.cfg, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	stale := &eventsv1.Event{
		GenerateName: "stale-", Namespace: metav1.NamespaceDefault,
		EventTime: metav1.NewMicroTime(time.Now()), Type: "Normal", Reason: "Seen", Action: "Seen",
		ReportingController: "test", ReportingInstance: "test",
		Regarding: corev1.ObjectReference{Kind: "CacheSettings", Name: "cluster"},
	}
	if err := api.Create(t.Context(), stale); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = api.Delete(context.WithoutCancel(t.Context()), stale) })
	time.Sleep(1100 * time.Millisecond)

	cluster := New(t, operator.Options{Resources: fixture.Resources, Name: "caches", Group: fixture.GroupVersion.Group})
	cluster.boot()
	events, err := cluster.eventsAbout(t.Context())

	if err != nil || slices.ContainsFunc(events, func(ev eventsv1.Event) bool { return ev.Name == stale.Name }) {
		t.Fatalf("events = %d, err = %v", len(events), err)
	}
}
