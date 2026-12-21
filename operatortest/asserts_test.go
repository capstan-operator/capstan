package operatortest_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
	"github.com/capstan-operator/capstan/operatortest/internal/tbtest"
)

var held = operator.Gauge("operatortest_held", "Caches on hold.", "cache")

func readyUnlessHeld(r *operator.Request, cache *fixture.Cache) *operator.Result {
	if cache.Spec.Hold {
		return operator.Apply().NotReadyf("OnHold", "held by %s", cache.Name)
	}
	held.With(r, cache.Name).Set(1)

	return operator.Apply().Ready("Counted", "ok")
}

func impatient(t testing.TB, bind func(*operator.Router)) *operatortest.Cluster {
	t.Helper()

	return operatortest.New(t, operator.Options{
		Resources:   fixture.Resources,
		Name:        "caches",
		Group:       fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) { bind(c) },
	}, operatortest.Timeout(2*time.Second))
}

func TestAssertReadyWaitsForTheReadyConditionToBeTrueWithThatReason(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(readyUnlessHeld) })

	cluster.Create(cache(1))

	cluster.AssertReady[fixture.Cache]("sessions", "Counted")
}

func TestAssertNotReadyWaitsForTheReadyConditionToBeFalseWithThatReason(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(readyUnlessHeld) })

	cluster.Create(cache(1, func(c *fixture.Cache) { c.Spec.Hold = true }))

	cluster.AssertNotReady[fixture.Cache]("sessions", "OnHold")
}

func TestAssertReadyFailsWhenTheReasonDiffersAndShowsTheConditionItSaw(t *testing.T) {
	ft := tbtest.New(t)
	cluster := impatient(ft, func(c *operator.Router) { c.Reconcile(readyUnlessHeld) })
	cluster.Create(cache(1))

	ft.Run(func() { cluster.AssertReady[fixture.Cache]("sessions", "Other") })

	if !strings.Contains(ft.Message(), "last seen") || !strings.Contains(ft.Message(), "Ready=True reason Counted") {
		t.Fatalf("message = %q", ft.Message())
	}
}

func TestAssertNotReadyFailsWhenTheObjectIsReady(t *testing.T) {
	ft := tbtest.New(t)
	cluster := impatient(ft, func(c *operator.Router) { c.Reconcile(readyUnlessHeld) })
	cluster.Create(cache(1))
	cluster.AssertReady[fixture.Cache]("sessions", "Counted")

	ft.Run(func() { cluster.AssertNotReady[fixture.Cache]("sessions", "Counted") })

	if !strings.Contains(ft.Message(), "Ready=True") {
		t.Fatalf("message = %q", ft.Message())
	}
}

func TestAssertReconciledWaitsForTheOperatorToHandleTheLatestGeneration(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(readyUnlessHeld) })
	cluster.Create(cache(1))
	cluster.AssertReconciled[fixture.Cache]("sessions")

	cluster.Update[fixture.Cache]("sessions", func(c *fixture.Cache) { c.Spec.Replicas = 2 })
	cluster.AssertReconciled[fixture.Cache]("sessions")

	got := cluster.Get[fixture.Cache]("sessions")
	if got.Generation != 2 || got.Status.ObservedGeneration != 2 {
		t.Fatalf("generation %d, observed %d, want both 2", got.Generation, got.Status.ObservedGeneration)
	}
}

func TestAssertReconciledFailsWhenNoControllerHandlesTheObject(t *testing.T) {
	ft := tbtest.New(t)
	cluster := impatient(ft, func(c *operator.Router) {
		c.Reconcile(func(*operator.Request, *fixture.Cache) *operator.Result { return operator.Fail(errors.New("boom")) })
	})
	cluster.Create(cache(1))

	ft.Run(func() { cluster.AssertReconciled[fixture.Cache]("sessions") })

	if !strings.Contains(ft.Message(), "to be reconciled") || !strings.Contains(ft.Message(), "generation 1, observed 0") {
		t.Fatalf("message = %q", ft.Message())
	}
}

func TestAssertNoMetricWaitsUntilEverySeriesIsDeleted(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Reconcile(func(r *operator.Request, cache *fixture.Cache) *operator.Result {
			if cache.Spec.Freeze {
				held.Delete(r, cache.Name)
			} else {
				held.With(r, cache.Name).Set(1)
			}

			return operator.Apply().Ready("Counted", "ok")
		})
	})
	cluster.Create(cache(1))
	cluster.Operator().AssertMetric("operatortest_held", 1)

	cluster.Update[fixture.Cache]("sessions", func(c *fixture.Cache) { c.Spec.Freeze = true })

	cluster.Operator().AssertNoMetric("operatortest_held")
}

func TestAssertNoMetricFailsWhileASeriesRemainsAndSaysHowMany(t *testing.T) {
	ft := tbtest.New(t)
	cluster := impatient(ft, func(c *operator.Router) { c.Reconcile(readyUnlessHeld) })
	cluster.Create(cache(1))
	cluster.Operator().AssertMetric("operatortest_held", 1)

	ft.Run(func() { cluster.Operator().AssertNoMetric("operatortest_held") })

	if !strings.Contains(ft.Message(), "1 series") {
		t.Fatalf("message = %q", ft.Message())
	}
}

func TestAnOutcomeAssertsReadyWithTheReasonOfTheResult(t *testing.T) {
	outcome := operatortest.Reconcile(t, func(*operator.Request, *fixture.Cache) *operator.Result {
		return operator.Apply().Ready("Counted", "ok")
	}, cache(1))

	outcome.AssertReady("Counted")
}

func TestAnOutcomeAssertsNotReadyWithTheReasonOfTheResult(t *testing.T) {
	outcome := operatortest.Reconcile(t, func(*operator.Request, *fixture.Cache) *operator.Result {
		return operator.Apply().NotReadyf("OnHold", "held")
	}, cache(1))

	outcome.AssertNotReady("OnHold")
}

func TestAnOutcomeAssertReadyFailsWhenTheResultIsNotReadyAndShowsItsMessage(t *testing.T) {
	ft := tbtest.New(t)
	outcome := operatortest.Reconcile(ft, func(*operator.Request, *fixture.Cache) *operator.Result {
		return operator.Apply().NotReadyf("OnHold", "held")
	}, cache(1))

	ft.Run(func() { outcome.AssertReady("OnHold") })

	if !strings.Contains(ft.Message(), `message "held"`) {
		t.Fatalf("message = %q", ft.Message())
	}
}

func TestAnOutcomeAssertNotReadyFailsWhenTheResultSetsNoReadiness(t *testing.T) {
	ft := tbtest.New(t)
	outcome := operatortest.Reconcile(ft, func(*operator.Request, *fixture.Cache) *operator.Result {
		return operator.Apply()
	}, cache(1))

	ft.Run(func() { outcome.AssertNotReady("OnHold") })

	if !strings.Contains(ft.Message(), "no Ready override") {
		t.Fatalf("message = %q", ft.Message())
	}
}
