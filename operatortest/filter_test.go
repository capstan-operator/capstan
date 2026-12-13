package operatortest_test

import (
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func labelled(name string, labels map[string]string) *fixture.Cache {
	return cache(1, func(s *fixture.Cache) { s.Name, s.Labels = name, labels })
}

func annotated(name string, annotations map[string]string) *fixture.Cache {
	return cache(1, func(s *fixture.Cache) { s.Name, s.Annotations = name, annotations })
}

func countingHandler(log *runLog) func(*operator.Request, *fixture.Cache) *operator.Result {
	return func(_ *operator.Request, s *fixture.Cache) *operator.Result {
		log.add(s.Name)
		s.Status.Seen = s.Name

		return operator.Apply()
	}
}

func settle() { time.Sleep(400 * time.Millisecond) }

func TestAMatchingObjectIsReconciled(t *testing.T) {
	var log runLog
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countingHandler(&log)).Matching("env=prod,tier!=db") })

	cluster.Create(labelled("web", map[string]string{"env": "prod", "tier": "web"}))

	cluster.AssertThat[fixture.Cache]("web", "reconciled", func(s *fixture.Cache) bool { return s.Status.Seen == "web" })
}

func TestANonMatchingObjectIsIgnored(t *testing.T) {
	var log runLog
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countingHandler(&log)).Matching("env=prod,tier!=db") })

	cluster.Create(labelled("db", map[string]string{"env": "prod", "tier": "db"}))
	cluster.Create(labelled("dev", map[string]string{"env": "dev"}))
	cluster.Create(labelled("web", map[string]string{"env": "prod"}))
	cluster.AssertThat[fixture.Cache]("web", "reconciled", func(s *fixture.Cache) bool { return s.Status.Seen == "web" })
	settle()

	if log.count("db") != 0 || log.count("dev") != 0 {
		t.Fatalf("runs: db %d, dev %d, want none", log.count("db"), log.count("dev"))
	}
}

func TestAnObjectThatLosesTheLabelIsNoLongerReconciled(t *testing.T) {
	var log runLog
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countingHandler(&log)).Matching("env=prod") })
	cluster.Create(labelled("web", map[string]string{"env": "prod"}))
	cluster.AssertThat[fixture.Cache]("web", "reconciled", func(s *fixture.Cache) bool { return s.Status.Seen == "web" })
	settle()

	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Labels = map[string]string{"env": "dev"} })
	settle()
	runs := log.count("web")
	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Spec.Replicas = 3 })
	settle()

	if got := log.count("web"); got != runs {
		t.Fatalf("web ran %d times after the label change, want %d", got, runs)
	}
}

func TestAnObjectThatGetsTheLabelIsReconciled(t *testing.T) {
	var log runLog
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countingHandler(&log)).Matching("env=prod") })
	cluster.Create(labelled("web", map[string]string{"env": "dev"}))
	settle()

	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Labels = map[string]string{"env": "prod"} })

	cluster.AssertThat[fixture.Cache]("web", "reconciled", func(s *fixture.Cache) bool { return s.Status.Seen == "web" })
}

func TestTheFinalizerStillRunsWhenANonMatchingObjectIsDeleted(t *testing.T) {
	var finalized atomic.Int32
	finalize := func(*operator.Request, *fixture.Cache) *operator.Result {
		finalized.Add(1)

		return operator.Release()
	}
	var log runLog
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Reconcile(countingHandler(&log)).Matching("env=prod").Finalize(finalize)
	})
	cluster.Create(labelled("web", map[string]string{"env": "prod"}))
	cluster.AssertThat[fixture.Cache]("web", "finalizer added", func(s *fixture.Cache) bool {
		return slices.Contains(s.Finalizers, fixture.GroupVersion.Group+"/finalizer")
	})
	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Labels = map[string]string{"env": "dev"} })
	settle()

	cluster.Delete[fixture.Cache]("web")

	cluster.AssertMissing[fixture.Cache]("web")
	if finalized.Load() == 0 {
		t.Fatal("the finalizer did not run")
	}
}

func TestAnObjectWithoutTheFinalizerIsNotFinalizedWhenItIsDeletedWithoutMatching(t *testing.T) {
	var finalized atomic.Int32
	finalize := func(*operator.Request, *fixture.Cache) *operator.Result {
		finalized.Add(1)

		return operator.Release()
	}
	var log runLog
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Reconcile(countingHandler(&log)).Matching("env=prod").Finalize(finalize)
	})
	cluster.Create(labelled("dev", map[string]string{"env": "dev"}))
	settle()

	cluster.Delete[fixture.Cache]("dev")

	cluster.AssertMissing[fixture.Cache]("dev")
	if finalized.Load() != 0 || log.count("dev") != 0 {
		t.Fatalf("finalizer ran %d times, reconcile %d times, want none", finalized.Load(), log.count("dev"))
	}
}

func TestAnnotationsMatchByKeyAndValue(t *testing.T) {
	var log runLog
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Reconcile(countingHandler(&log)).MatchingAnnotations(map[string]string{"team": "core", "managed": ""})
	})

	cluster.Create(annotated("wrong-value", map[string]string{"team": "edge", "managed": "yes"}))
	cluster.Create(annotated("missing-key", map[string]string{"team": "core"}))
	cluster.Create(annotated("any-value", map[string]string{"team": "core", "managed": "whatever"}))
	cluster.AssertThat[fixture.Cache]("any-value", "reconciled", func(s *fixture.Cache) bool { return s.Status.Seen == "any-value" })
	settle()

	if log.count("wrong-value") != 0 || log.count("missing-key") != 0 {
		t.Fatalf("runs: wrong-value %d, missing-key %d, want none", log.count("wrong-value"), log.count("missing-key"))
	}
}

func TestAnObjectMustMatchTheLabelsAndTheAnnotations(t *testing.T) {
	var log runLog
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Reconcile(countingHandler(&log)).Matching("env=prod").MatchingAnnotations(map[string]string{"team": "core"})
	})

	cluster.Create(cache(1, func(s *fixture.Cache) { s.Name, s.Labels = "labels-only", map[string]string{"env": "prod"} }))
	cluster.Create(cache(1, func(s *fixture.Cache) { s.Name, s.Annotations = "annotations-only", map[string]string{"team": "core"} }))
	cluster.Create(cache(1, func(s *fixture.Cache) {
		s.Name, s.Labels, s.Annotations = "both", map[string]string{"env": "prod"}, map[string]string{"team": "core"}
	}))
	cluster.AssertThat[fixture.Cache]("both", "reconciled", func(s *fixture.Cache) bool { return s.Status.Seen == "both" })
	settle()

	if log.count("labels-only") != 0 || log.count("annotations-only") != 0 {
		t.Fatalf("runs: labels-only %d, annotations-only %d, want none", log.count("labels-only"), log.count("annotations-only"))
	}
}

func TestEveryStopsForAnObjectThatLosesTheLabel(t *testing.T) {
	var log runLog
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Reconcile(countingHandler(&log)).Matching("env=prod").Every(50 * time.Millisecond)
	})
	cluster.Create(labelled("web", map[string]string{"env": "prod"}))
	cluster.AssertThat[fixture.Cache]("web", "three runs", func(*fixture.Cache) bool { return log.count("web") >= 3 })

	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Labels = map[string]string{"env": "dev"} })
	settle()
	runs := log.count("web")
	settle()

	if got := log.count("web"); got != runs {
		t.Fatalf("web ran %d more times after losing the label", got-runs)
	}
}

func TestTravelDoesNotWakeANonMatchingObject(t *testing.T) {
	var log runLog
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countingHandler(&log)).Matching("env=prod") })
	cluster.FreezeTime()
	cluster.Create(labelled("web", map[string]string{"env": "prod"}))
	cluster.Create(labelled("dev", map[string]string{"env": "dev"}))
	cluster.AssertThat[fixture.Cache]("web", "reconciled", func(s *fixture.Cache) bool { return s.Status.Seen == "web" })
	webRuns := log.count("web")

	cluster.Travel(time.Hour)

	cluster.AssertThat[fixture.Cache]("web", "woken", func(*fixture.Cache) bool { return log.count("web") > webRuns })
	if log.count("dev") != 0 {
		t.Fatalf("dev ran %d times, want none", log.count("dev"))
	}
}

func TestReconcileRunsTheHandlerOnAnySubjectBecauseTheFilterBelongsToTheController(t *testing.T) {
	var ran bool

	operatortest.Reconcile(t, func(*operator.Request, *fixture.Cache) *operator.Result {
		ran = true

		return operator.Apply()
	}, labelled("dev", map[string]string{"env": "dev"}))

	if !ran {
		t.Fatal("the handler did not run")
	}
}
