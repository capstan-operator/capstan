package operatortest_test

import (
	"errors"
	"maps"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func TestApplyNamesTheObjectAfterTheSubjectAndGivesItTheStandardLabelsAndAnOwner(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		return operator.Apply(&corev1.ConfigMap{Data: map[string]string{"a": "1"}})
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Owns[corev1.ConfigMap]() })

	cluster.Create(cache(1))

	owner := cluster.Get[fixture.Cache]("sessions")
	got := cluster.Get[corev1.ConfigMap]("sessions")
	if !maps.Equal(got.Labels, operator.Labels(owner)) || !metav1.IsControlledBy(got, owner) {
		t.Fatalf("labels = %v, owners = %v", got.Labels, got.OwnerReferences)
	}
}

func TestApplyDetachedLeavesNoOwnerAndSurvivesAnApplyThatPrunesEverything(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		if cache.Spec.Replicas == 1 {
			return operator.ApplyDetached(&corev1.ConfigMap{Data: map[string]string{"a": "1"}})
		}

		return operator.Apply()
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Owns[corev1.ConfigMap]() })
	cluster.Create(cache(1))
	cluster.AssertThat[corev1.ConfigMap]("sessions", "no owner", func(cm *corev1.ConfigMap) bool { return len(cm.OwnerReferences) == 0 })

	cluster.Update[fixture.Cache]("sessions", func(s *fixture.Cache) { s.Spec.Replicas = 2 })

	cluster.AssertThat[fixture.Cache]("sessions", "the second reconcile", func(s *fixture.Cache) bool { return s.Status.ObservedGeneration == s.Generation && s.Generation > 1 })
	cluster.AssertExists[corev1.ConfigMap]("sessions")
}

func TestDeleteRemovesAnObjectTheSubjectDoesNotOwn(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		return operator.Delete(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "target"}})
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })
	cluster.Create(notes("target", nil))

	cluster.Create(cache(1))

	cluster.AssertMissingIn[corev1.ConfigMap](cluster.Namespace(), "target")
}

func TestDeleteOfAnObjectThatIsAlreadyGoneIsNotAnError(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		return operator.Delete(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "gone"}}).NotReady("Cleaned", "nothing to delete")
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })

	cluster.Create(cache(1))

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionFalse, "Cleaned")
}

func TestRequireOfAMissingObjectWritesKindMissingAndAWatchedObjectLetsItGoOn(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		secret, err := r.Require[corev1.Secret]("creds")
		if err != nil {
			return operator.Fail(err)
		}
		cache.Status.Seen = string(secret.Data["token"])

		return operator.Apply()
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Watches[corev1.Secret]() })

	cluster.Create(cache(1))
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionFalse, "SecretMissing")
	cluster.Create(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "creds"}, Data: map[string][]byte{"token": []byte("s3cret")}})

	cluster.AssertThat[fixture.Cache]("sessions", "the token", func(s *fixture.Cache) bool { return s.Status.Seen == "s3cret" })
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue, "Ready")
}

func TestExistsReadsAClusterScopedKindFromTheCache(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		cache.Status.Seen = map[bool]string{true: "found", false: "absent"}[r.Exists[corev1.Namespace]("default")] +
			"/" + map[bool]string{true: "found", false: "absent"}[r.Exists[corev1.Namespace]("nowhere")]

		return operator.Apply()
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Reads[corev1.Namespace]() })

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "one namespace found and one absent", func(s *fixture.Cache) bool { return s.Status.Seen == "found/absent" })
}

func TestHasSpecChangedIsTrueOnTheFirstRunAndFalseOnceTheStatusCaughtUp(t *testing.T) {
	var mu sync.Mutex
	var changed, ready []bool
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		mu.Lock()
		defer mu.Unlock()
		changed, ready = append(changed, r.HasSpecChanged()), append(ready, r.IsReady())

		return operator.Apply().RequeueAfter(50 * time.Millisecond)
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "three runs", func(*fixture.Cache) bool {
		mu.Lock()
		defer mu.Unlock()

		return len(changed) >= 3
	})
	mu.Lock()
	defer mu.Unlock()
	if !changed[0] || ready[0] || changed[2] || !ready[2] {
		t.Fatalf("changed = %v, ready = %v", changed, ready)
	}
}

func TestEveryRunsTheReconcileAgainWithoutAnyChange(t *testing.T) {
	var runs atomic.Int32
	handler := func(*operator.Request, *fixture.Cache) *operator.Result {
		runs.Add(1)

		return operator.Apply()
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Every(50 * time.Millisecond) })

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "three runs", func(*fixture.Cache) bool { return runs.Load() >= 3 })
}

func TestARequeueAfterOfTheResultWinsOverEvery(t *testing.T) {
	var runs atomic.Int32
	handler := func(*operator.Request, *fixture.Cache) *operator.Result {
		runs.Add(1)

		return operator.Apply().RequeueAfter(time.Hour)
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Every(50 * time.Millisecond) })

	cluster.Create(cache(1))
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue)
	time.Sleep(500 * time.Millisecond)

	if got := runs.Load(); got > 2 {
		t.Fatalf("ran %d times, Every should not have fired", got)
	}
}

func TestANotReadyResultUnderEveryRetriesWithBackoffInsteadOfEveryDelay(t *testing.T) {
	var runs atomic.Int32
	handler := func(*operator.Request, *fixture.Cache) *operator.Result {
		runs.Add(1)

		return operator.NotReady("Waiting", "not yet")
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Every(time.Hour) })

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "a retry", func(*fixture.Cache) bool { return runs.Load() >= 2 })
}

func TestANotReadyResultWithAnErrorRetriesUntilTheRunSucceedsWithoutAnyWatchEvent(t *testing.T) {
	var runs atomic.Int32
	handler := func(*operator.Request, *fixture.Cache) *operator.Result {
		if runs.Add(1) <= 2 {
			return operator.NotReady("Unavailable", errors.New("backend down"))
		}

		return operator.Apply().Ready("Synced", "backend answered")
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })

	cluster.Create(cache(1))

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue, "Synced")
	if got := runs.Load(); got != 3 {
		t.Fatalf("ran %d times, want 3", got)
	}
}

func TestANotReadyResultWithAFormatWaitsForAWatchEventInsteadOfRetrying(t *testing.T) {
	var runs atomic.Int32
	handler := func(*operator.Request, *fixture.Cache) *operator.Result {
		runs.Add(1)

		return operator.NotReady("Waiting", "backend is %s", "down")
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })

	cluster.Create(cache(1))
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionFalse, "Waiting")
	time.Sleep(500 * time.Millisecond)

	if got := runs.Load(); got != 1 {
		t.Fatalf("ran %d times, want 1", got)
	}
}

func TestARequeueAfterWinsOverTheBackoffOfANotReadyError(t *testing.T) {
	var runs atomic.Int32
	handler := func(*operator.Request, *fixture.Cache) *operator.Result {
		runs.Add(1)

		return operator.NotReady("Unavailable", errors.New("backend down")).RequeueAfter(time.Hour)
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })

	cluster.Create(cache(1))
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionFalse, "Unavailable")
	time.Sleep(500 * time.Millisecond)

	if got := runs.Load(); got != 1 {
		t.Fatalf("ran %d times, want 1", got)
	}
}

func TestARequeueOnlyResultKeepsTheStoredReadyCondition(t *testing.T) {
	var runs atomic.Int32
	handler := func(*operator.Request, *fixture.Cache) *operator.Result {
		if runs.Add(1) == 1 {
			return operator.Apply().Ready("Synced", "first run")
		}

		return operator.RequeueAfter(50 * time.Millisecond)
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })
	cluster.Create(cache(1))
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue, "Synced")
	cluster.Update[fixture.Cache]("sessions", func(s *fixture.Cache) { s.Spec.Replicas = 2 })

	cluster.AssertThat[fixture.Cache]("sessions", "more runs", func(*fixture.Cache) bool { return runs.Load() >= 3 })

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue, "Synced")
}

func TestAFinalizerThatDeletesAnObjectAndReleasesLetsTheSubjectGo(t *testing.T) {
	reconcile := func(*operator.Request, *fixture.Cache) *operator.Result { return operator.Apply() }
	finalize := func(*operator.Request, *fixture.Cache) *operator.Result {
		return operator.Delete(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "remote"}}).Release()
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(reconcile).Finalize(finalize) })
	cluster.Create(notes("remote", nil))
	cluster.Create(cache(1))
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue)

	cluster.Delete[fixture.Cache]("sessions")

	cluster.AssertMissing[fixture.Cache]("sessions")
	cluster.AssertMissingIn[corev1.ConfigMap](cluster.Namespace(), "remote")
}
