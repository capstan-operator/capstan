package operatortest_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func probe(r *operator.Request, cache *fixture.Cache) *operator.Result {
	out, err := r.Exec(cache.Name+"-0", "cache", "pg_isready", "-U", "postgres")
	if err != nil {
		return operator.NotReadyf("ExecFailed", "%v", err)
	}
	cache.Status.Seen = strings.TrimSpace(out)

	return operator.Apply().Ready("Probed", "ok")
}

func TestAFakedCommandAnswersWhatTheControllerAsksInAPod(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(probe).Execs() })
	cluster.Pod("sessions-0").Answers("pg_isready", "accepting connections")

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the command output in the status", func(s *fixture.Cache) bool {
		return s.Status.Seen == "accepting connections"
	})
}

func TestACommandWithNoFakeFailsNamingTheCommandAndThePod(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(probe).Execs() })
	cluster.Pod("sessions-0").Answers("psql", "unused")

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the unfaked command named", func(s *fixture.Cache) bool {
		ready := readyOf(s)

		return ready != nil && ready.Reason == "ExecFailed" && strings.Contains(ready.Message, `"pg_isready -U postgres"`) && strings.Contains(ready.Message, "sessions-0")
	})
}

func TestAControllerThatDoesNotDeclareExecsCannotRunACommand(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(probe) })
	cluster.Pod("sessions-0").Answers("pg_isready", "accepting connections")

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the refusal", func(s *fixture.Cache) bool {
		ready := readyOf(s)

		return ready != nil && ready.Reason == "ExecFailed" && strings.Contains(ready.Message, "Execs()")
	})
}

func TestAReconcileWithoutAClusterAnswersFromWithExec(t *testing.T) {
	outcome := operatortest.Reconcile(t, probe, cache(1, func(s *fixture.Cache) { s.Namespace = "caches" }), operatortest.WithExec("pg_isready", "accepting connections"))

	if outcome.Result.Readiness().Reason != "Probed" {
		t.Fatalf("readiness = %+v", outcome.Result.Readiness())
	}
}

func TestTheRealExecutorAsksTheAPIServerForThePod(t *testing.T) {
	cluster := caches(t)
	executor, err := operator.NewPodExecutor(cluster.RESTConfig())
	if err != nil {
		t.Fatal(err)
	}

	_, err = executor.Exec(context.Background(), cluster.Namespace(), "ghost-0", "cache", []string{"true"})

	if err == nil || !strings.Contains(err.Error(), `pods "ghost-0" not found`) {
		t.Fatalf("err = %v", err)
	}
}

func readyOf(s *fixture.Cache) *metav1.Condition {
	for i := range s.Status.Conditions {
		if s.Status.Conditions[i].Type == "Ready" {
			return &s.Status.Conditions[i]
		}
	}

	return nil
}

func TestAnAnswerOfAnotherPodDoesNotAnswerThisPod(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(probe).Execs() })
	cluster.Pod("other-0").Answers("pg_isready", "accepting connections")

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the unanswered pod named", func(s *fixture.Cache) bool {
		ready := readyOf(s)

		return ready != nil && ready.Reason == "ExecFailed" && strings.Contains(ready.Message, "sessions-0")
	})
}

func TestTheLastAnswerToACommandWinsSoATestCanChangeItMidway(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(probe).Execs() })
	cluster.Pod("sessions-0").Answers("pg_isready", "starting")
	cluster.Pod("sessions-0").Answers("pg_isready", "accepting connections")

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the newest answer", func(s *fixture.Cache) bool {
		return s.Status.Seen == "accepting connections"
	})
}

func TestAnAnswerOfThePodInTheTestNamespaceDoesNotAnswerThePodOfTheSameNameInAnotherNamespace(t *testing.T) {
	record := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		_, err := r.Exec(cache.Name+"-0", "cache", "pg_isready")

		return operator.Apply(&corev1.ConfigMap{Name: "outcome", Data: map[string]string{"error": fmt.Sprint(err)}})
	}
	cluster := operatortest.New(t, operator.Options{
		Resources:   fixture.Resources,
		Name:        "caches",
		Group:       fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) { c.Reconcile(record).Execs() },
	}, operatortest.WithExtraNamespace())
	cluster.Pod("sessions-0").Answers("pg_isready", "accepting connections")
	other := cluster.OtherNamespace()

	cluster.Create(cache(1, func(s *fixture.Cache) { s.Namespace = other }))

	got := cluster.GetIn[corev1.ConfigMap](other, "outcome").Data["error"]
	if !strings.Contains(got, other+"/sessions-0") {
		t.Fatalf("error = %q, want it to name %s/sessions-0", got, other)
	}
}
