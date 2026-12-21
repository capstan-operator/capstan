package operatortest_test

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
	"github.com/capstan-operator/capstan/operatortest/internal/tbtest"
)

func caches(t testing.TB, with ...operatortest.Option) *operatortest.Cluster {
	t.Helper()
	opts := operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(fixture.Reconcile).Owns[appsv1.StatefulSet]()
		},
	}

	return operatortest.New(t, opts, with...)
}

func cache(replicas int32, modify ...func(*fixture.Cache)) *fixture.Cache {
	s := &fixture.Cache{Name: "sessions", Spec: fixture.CacheSpec{Replicas: replicas}}
	for _, m := range modify {
		m(s)
	}

	return s
}

func rollOut(cluster *operatortest.Cluster) {
	cluster.UpdateStatus[appsv1.StatefulSet]("sessions", func(s *appsv1.StatefulSet) {
		replicas := *s.Spec.Replicas
		s.Status = appsv1.StatefulSetStatus{
			ObservedGeneration: s.Generation,
			Replicas:           replicas,
			ReadyReplicas:      replicas,
			CurrentReplicas:    replicas,
			UpdatedReplicas:    replicas,
		}
	})
}

func TestTheControllerCreatesTheStatefulSetOwnedByTheSubject(t *testing.T) {
	cluster := caches(t)

	cluster.Create(cache(2))

	sts := cluster.Get[appsv1.StatefulSet]("sessions")
	owner := cluster.Get[fixture.Cache]("sessions")
	if !metav1.IsControlledBy(sts, owner) || *sts.Spec.Replicas != 2 {
		t.Fatalf("owners = %v, replicas = %d", sts.OwnerReferences, *sts.Spec.Replicas)
	}
}

func TestReadyIsFalseUntilTheStatefulSetRollsOutThenTrue(t *testing.T) {
	cluster := caches(t)
	cluster.Create(cache(2))

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionFalse, "Provisioning", "Progressing")
	rollOut(cluster)

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue, "Ready")
}

func TestTheReadyConditionCarriesTheObservedGeneration(t *testing.T) {
	cluster := caches(t)
	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "Ready at generation 1", func(s *fixture.Cache) bool {
		ready := meta.FindStatusCondition(s.Status.Conditions, "Ready")

		return ready != nil && ready.ObservedGeneration == s.Generation && !ready.LastTransitionTime.IsZero()
	})
}

func TestChangingTheSpecUpdatesTheStatefulSet(t *testing.T) {
	cluster := caches(t)
	cluster.Create(cache(1))
	cluster.AssertExists[appsv1.StatefulSet]("sessions")

	cluster.Update[fixture.Cache]("sessions", func(s *fixture.Cache) { s.Spec.Replicas = 3 })

	cluster.AssertThat[appsv1.StatefulSet]("sessions", "3 replicas", func(s *appsv1.StatefulSet) bool { return *s.Spec.Replicas == 3 })
}

func TestAnExplicitReadinessOverridesTheComputedOne(t *testing.T) {
	cluster := caches(t)
	cluster.Create(cache(1, func(s *fixture.Cache) { s.Spec.Hold = true }))

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionFalse, "OnHold")
}

func TestTheFrameworkWritesTheWholeStatusTheHandlerSet(t *testing.T) {
	cluster := caches(t)

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "seen set next to Ready", func(s *fixture.Cache) bool {
		return s.Status.Seen == "sessions" && meta.FindStatusCondition(s.Status.Conditions, "Ready") != nil
	})
}

func TestAHandlerThatAppliesNothingStillWritesItsReadiness(t *testing.T) {
	cluster := caches(t)

	cluster.Create(cache(1, func(s *fixture.Cache) { s.Spec.Freeze = true }))

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionFalse, "Frozen")
}

func TestTheControllersSeeTheServicesOfTheOptions(t *testing.T) {
	opts := operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Services:  operator.BuildServices(func(*operator.Env, *operator.App) registry { return registry{Host: "mirror.example.com"} }),
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(func(r *operator.Request, cache *fixture.Cache) *operator.Result {
				cache.Status.Seen = operator.ServicesOf[*registry](r.Context()).Host

				return operator.Apply()
			})
		},
	}
	cluster := operatortest.New(t, opts)

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the configured host", func(s *fixture.Cache) bool { return s.Status.Seen == "mirror.example.com" })
}

func TestTheAPIServerEnforcesTheRulesOfTheSpec(t *testing.T) {
	ft := tbtest.New(t)
	cluster := caches(ft)

	ft.Run(func() { cluster.Create(cache(-1)) })

	if !strings.Contains(ft.Message(), "replicas") {
		t.Fatalf("message = %q, want it to name replicas", ft.Message())
	}
}

func TestAssertCreateRejectedPassesWhenTheRulesRefuseTheObject(t *testing.T) {
	cluster := caches(t)

	cluster.AssertCreateRejected(cache(-1), "replicas")
}

func TestAssertCreateRejectedFailsWhenTheObjectIsAccepted(t *testing.T) {
	ft := tbtest.New(t)
	cluster := caches(ft)

	ft.Run(func() { cluster.AssertCreateRejected(cache(1), "replicas") })

	if !strings.Contains(ft.Message(), "was accepted") {
		t.Fatalf("message = %q", ft.Message())
	}
}

func TestAssertCreateRejectedFailsWhenTheMessageIsAnother(t *testing.T) {
	ft := tbtest.New(t)
	cluster := caches(ft)

	ft.Run(func() { cluster.AssertCreateRejected(cache(-1), "storage") })

	if !strings.Contains(ft.Message(), `want it to contain "storage"`) {
		t.Fatalf("message = %q", ft.Message())
	}
}

func TestAssertUpdateRejectedPassesWhenTheRulesRefuseTheChange(t *testing.T) {
	cluster := caches(t)
	cluster.Create(cache(1))

	cluster.AssertUpdateRejected[fixture.Cache]("sessions", "replicas", func(s *fixture.Cache) { s.Spec.Replicas = -1 })
}

func TestAssertUpdateRejectedFailsWhenTheChangeIsAccepted(t *testing.T) {
	ft := tbtest.New(t)
	cluster := caches(ft)
	cluster.Create(cache(1))

	ft.Run(func() {
		cluster.AssertUpdateRejected[fixture.Cache]("sessions", "replicas", func(s *fixture.Cache) { s.Spec.Replicas = 2 })
	})

	if !strings.Contains(ft.Message(), "was accepted") {
		t.Fatalf("message = %q", ft.Message())
	}
}

func TestAnAssertionThatNeverHoldsFailsWithWhatItLastSaw(t *testing.T) {
	ft := tbtest.New(t)
	cluster := caches(ft, operatortest.Timeout(300*time.Millisecond))
	cluster.Create(cache(1))

	ft.Run(func() {
		cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionUnknown)
	})

	if !strings.Contains(ft.Message(), "last seen") || !strings.Contains(ft.Message(), "Ready=") {
		t.Fatalf("message = %q", ft.Message())
	}
}

func TestEachTestGetsItsOwnNamespace(t *testing.T) {
	first, second := caches(t), caches(t)

	if first.Namespace() == second.Namespace() {
		t.Fatalf("both tests use %s", first.Namespace())
	}
}

func TestAnObjectWithoutANamespaceIsCreatedInTheTestNamespace(t *testing.T) {
	cluster := caches(t)
	obj := cache(1)

	cluster.Create(obj)

	if obj.Namespace != cluster.Namespace() {
		t.Fatalf("namespace = %q, want %q", obj.Namespace, cluster.Namespace())
	}
}

func TestAnObjectWithANamespaceKeepsIt(t *testing.T) {
	cluster := caches(t)
	obj := cache(1, func(s *fixture.Cache) { s.Namespace = "default" })

	cluster.Create(obj)

	if obj.Namespace != "default" {
		t.Fatalf("namespace = %q, want default", obj.Namespace)
	}
}

func TestAHandlerThatAsksToBeRequeuedRunsAgainWithoutAnyChange(t *testing.T) {
	var runs atomic.Int32
	opts := operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(func(*operator.Request, *fixture.Cache) *operator.Result {
				runs.Add(1)

				return operator.Apply().RequeueAfter(100 * time.Millisecond)
			})
		},
	}
	cluster := operatortest.New(t, opts)

	cluster.Create(cache(1))

	deadline := time.Now().Add(10 * time.Second)
	for runs.Load() < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("the handler ran %d times, want at least 3", runs.Load())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestWithoutPruneAnOwnedObjectThatIsNotAppliedStays(t *testing.T) {
	cluster := caches(t)
	cluster.Create(cache(1))
	cluster.Get[appsv1.StatefulSet]("sessions")

	cluster.Update[fixture.Cache]("sessions", func(s *fixture.Cache) { s.Spec.Freeze = true })

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionFalse, "Frozen")
	cluster.AssertExists[appsv1.StatefulSet]("sessions")
}

func TestAboutListsThePortsAndProbePathsTheDeploymentMustMatch(t *testing.T) {
	cluster := caches(t)

	cluster.Operator().Command("about").AssertSuccess().
		AssertRow("Metrics port", "8080").
		AssertRow("Health port", "8081").
		AssertRow("Debug port", "8082, 127.0.0.1 only").
		AssertRow("Probe paths", "/healthz, /readyz")
}

func TestAboutListsTheKindsWithVersionAndScope(t *testing.T) {
	cluster := caches(t)

	out := cluster.Operator().Command("about").AssertSuccess().Stdout

	for _, want := range []string{"Kind", "Short names", "Scope", "Cache", "cache.example.com/v1", "Namespaced", "CacheSettings", "Cluster"} {
		if !strings.Contains(out, want) {
			t.Errorf("about has no %q:\n%s", want, out)
		}
	}
}
