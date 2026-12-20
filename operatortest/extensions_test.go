package operatortest_test

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/httpclient"
	"github.com/capstan-operator/capstan/httpclienttest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func TestFinalizerAddsHoldsWithStatusAndEventThenReleasesOnDelete(t *testing.T) {
	var release atomic.Bool
	reconcile := func(_ *operator.Request, cache *fixture.Cache) *operator.Result {
		cache.Status.Seen = "active"

		return operator.Apply().Ready("Active", "running")
	}
	finalize := func(_ *operator.Request, cache *fixture.Cache) *operator.Result {
		if !release.Load() {
			cache.Status.Seen = "draining"

			return operator.Apply().
				NotReadyf("Deleting", "waiting for external cleanup").
				Event(operator.Normal, "CleanupPending", "waiting for %s", cache.Name).
				RequeueAfter(50 * time.Millisecond)
		}

		return operator.Release().Event(operator.Normal, "Cleaned", "external cleanup finished")
	}

	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(reconcile).Finalize(finalize) })
	cluster.Create(cache(1))
	cluster.AssertThat[fixture.Cache]("sessions", "finalizer added", func(s *fixture.Cache) bool {
		return slices.Contains(s.Finalizers, fixture.GroupVersion.Group+"/finalizer") && s.Status.Seen == "active"
	})

	cluster.Delete[fixture.Cache]("sessions")

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionFalse, "Deleting")
	cluster.AssertThat[fixture.Cache]("sessions", "status updated while held", func(s *fixture.Cache) bool {
		return !s.DeletionTimestamp.IsZero() && s.Status.Seen == "draining"
	})
	cluster.AssertEvent("sessions", operator.Normal, "CleanupPending")

	release.Store(true)

	cluster.AssertEvent("sessions", operator.Normal, "Cleaned")
	cluster.AssertMissing[fixture.Cache]("sessions")
}

func TestUnknownReadinessDisablesPruningInCluster(t *testing.T) {
	handler := func(_ *operator.Request, cache *fixture.Cache) *operator.Result {
		cache.Status.Seen = fmt.Sprint(cache.Spec.Replicas)

		return operator.Apply().Unknown("Unreachable", "backend unavailable")
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Owns[corev1.ConfigMap]() })
	cluster.Create(cache(1))
	cluster.Create(ownedBy(cluster, notes("kept", nil)))

	cluster.Update[fixture.Cache]("sessions", func(s *fixture.Cache) { s.Spec.Replicas = 2 })

	cluster.AssertThat[fixture.Cache]("sessions", "the second reconcile", func(s *fixture.Cache) bool {
		return s.Status.Seen == "2"
	})
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionUnknown, "Unreachable")
	cluster.AssertExists[corev1.ConfigMap]("kept")
}

func TestResultEventIsRecordedInCluster(t *testing.T) {
	handler := func(_ *operator.Request, cache *fixture.Cache) *operator.Result {
		return operator.Apply().
			Ready("Synced", "all good").
			Event(operator.Normal, "Synced", "reconciled %s", cache.Name)
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })

	cluster.Create(cache(1))

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue, "Synced")
	cluster.AssertEvent("sessions", operator.Normal, "Synced")
}

func TestApplyRefusesToHijackExistingUnownedObject(t *testing.T) {
	var attempts atomic.Int32
	handler := func(_ *operator.Request, cache *fixture.Cache) *operator.Result {
		attempts.Add(1)

		return operator.Apply(notesIn(cache, "existing", map[string]string{"owner": "hijacked"}))
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Owns[corev1.ConfigMap]() })
	cluster.Create(notes("existing", map[string]string{"owner": "external"}))

	cluster.Create(cache(1))

	deadline := time.Now().Add(5 * time.Second)
	for attempts.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("expected reconcile retry after ownership conflict, attempts = %d", attempts.Load())
		}
		time.Sleep(50 * time.Millisecond)
	}

	got := cluster.Get[corev1.ConfigMap]("existing")
	if got.Data["owner"] != "external" || len(got.OwnerReferences) != 0 {
		t.Fatalf("unowned ConfigMap was altered: data=%v owners=%v", got.Data, got.OwnerReferences)
	}
}

func TestRequestGetReadsScopedObjectAndReturnsNilWhenMissing(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		sec, err := r.Get[corev1.Secret]("creds")
		if err != nil {
			return operator.Apply().NotReadyf("GetFailed", "%v", err)
		}
		if sec == nil {
			cache.Status.Seen = "missing"

			return operator.Apply().NotReadyf("Waiting", "secret missing").RequeueAfter(50 * time.Millisecond)
		}
		cache.Status.Seen = string(sec.Data["token"])

		return operator.Apply().Ready("Found", "secret loaded")
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Reads[corev1.Secret]() })
	cluster.Create(cache(1))
	cluster.AssertThat[fixture.Cache]("sessions", "missing status", func(s *fixture.Cache) bool {
		return s.Status.Seen == "missing"
	})

	cluster.Create(&corev1.Secret{
		Name: "creds",
		Data: map[string][]byte{"token": []byte("abc123")},
	})

	cluster.AssertThat[fixture.Cache]("sessions", "secret value in status", func(s *fixture.Cache) bool {
		return s.Status.Seen == "abc123"
	})
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue, "Found")
}

func TestRequestGetOfUndeclaredKindReturnsError(t *testing.T) {
	handler := func(r *operator.Request, _ *fixture.Cache) *operator.Result {
		if _, err := r.Get[corev1.Secret]("creds"); err != nil {
			return operator.Apply().NotReadyf("GetFailed", "%v", err)
		}

		return operator.Apply()
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })

	cluster.Create(cache(1))

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionFalse, "GetFailed")
}

type clusterFailError struct {
	cond  metav1.Condition
	retry time.Duration
	event operator.Event
}

func (e *clusterFailError) Error() string               { return e.cond.Message }
func (e *clusterFailError) Condition() metav1.Condition { return e.cond }
func (e *clusterFailError) RequeueAfter() time.Duration { return e.retry }
func (e *clusterFailError) Event() operator.Event       { return e.event }

func TestFailConditionErrorWritesConditionEventAndRequeuesInCluster(t *testing.T) {
	var attempts atomic.Int32
	var recovered atomic.Bool
	handler := func(_ *operator.Request, _ *fixture.Cache) *operator.Result {
		attempts.Add(1)
		if !recovered.Load() {
			return operator.Fail(&clusterFailError{
				cond: metav1.Condition{
					Type:    "Ready",
					Status:  metav1.ConditionUnknown,
					Reason:  "UpstreamDown",
					Message: "503 unavailable",
				},
				retry: 50 * time.Millisecond,
				event: operator.Event{
					Type:    operator.Warning,
					Reason:  "UpstreamDown",
					Message: "503 unavailable",
				},
			})
		}

		return operator.Apply().Ready("Synced", "back online")
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })

	cluster.Create(cache(1))

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionUnknown, "UpstreamDown")
	cluster.AssertEvent("sessions", operator.Warning, "UpstreamDown")

	deadline := time.Now().Add(5 * time.Second)
	for attempts.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("expected RequeueAfter retry from Fail, attempts = %d", attempts.Load())
		}
		time.Sleep(25 * time.Millisecond)
	}

	recovered.Store(true)
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue, "Synced")
}

func TestFailPlainErrorRequeuesWithBackoffWithoutPruningInCluster(t *testing.T) {
	var failReconcile atomic.Bool
	var reconcileAttempts atomic.Int32
	var finalizerAttempts atomic.Int32

	reconcile := func(_ *operator.Request, cache *fixture.Cache) *operator.Result {
		if failReconcile.Load() {
			reconcileAttempts.Add(1)

			return operator.Fail(errors.New("transient failure"))
		}

		return operator.Apply(notesIn(cache, "kept", map[string]string{"v": "1"})).Ready("Synced", "ok")
	}
	finalize := func(_ *operator.Request, _ *fixture.Cache) *operator.Result {
		if finalizerAttempts.Add(1) < 2 {
			return operator.Fail(errors.New("transient finalize failure"))
		}

		return operator.Release()
	}

	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(reconcile).Owns[corev1.ConfigMap]().Finalize(finalize) })
	cluster.Create(cache(1))
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue, "Synced")
	cluster.AssertExists[corev1.ConfigMap]("kept")

	failReconcile.Store(true)
	cluster.Update[fixture.Cache]("sessions", func(s *fixture.Cache) { s.Spec.Replicas = 2 })

	deadline := time.Now().Add(5 * time.Second)
	for reconcileAttempts.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("expected backoff retry after plain Fail error, attempts = %d", reconcileAttempts.Load())
		}
		time.Sleep(25 * time.Millisecond)
	}

	cluster.AssertExists[corev1.ConfigMap]("kept")

	failReconcile.Store(false)
	cluster.Delete[fixture.Cache]("sessions")
	cluster.AssertMissing[fixture.Cache]("sessions")
	if finalizerAttempts.Load() < 2 {
		t.Fatalf("finalizerAttempts = %d, want >= 2", finalizerAttempts.Load())
	}
}

func TestAppScopedHTTPClientWorksWithHTTPClientTestInCluster(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		res, err := httpclient.Get(r, "https://api.example.test/caches/"+cache.Name)
		if err != nil {
			return operator.Fail(operator.UnknownError("ApiDown", "%v", err).Warn().RetryAfter(50 * time.Millisecond))
		}
		cache.Status.Seen = res.Text()

		return operator.Apply().Ready("Synced", "fetched from upstream")
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })
	api := httpclienttest.New(cluster.Operator()).
		PreventStrayRequests().
		Respond("api.example.test/caches/sessions", httpclienttest.Text("remote-ok"))

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "response body in status", func(s *fixture.Cache) bool {
		return s.Status.Seen == "remote-ok"
	})
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue, "Synced")
	api.AssertSent(func(req *httpclienttest.Request) bool {
		return req.Method == http.MethodGet && req.URL == "https://api.example.test/caches/sessions"
	})
}

func TestBuiltInConditionErrorWritesConditionEventAndRequeuesInCluster(t *testing.T) {
	var attempts atomic.Int32
	var recovered atomic.Bool
	handler := func(_ *operator.Request, _ *fixture.Cache) *operator.Result {
		attempts.Add(1)
		if !recovered.Load() {
			return operator.Fail(
				operator.UnknownError("BackendDown", "status %d", 503).
					Wrap(errors.New("503 unavailable")).
					Warn().
					RetryAfter(50 * time.Millisecond),
			)
		}

		return operator.Apply().Ready("Synced", "recovered")
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })

	cluster.Create(cache(1))

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionUnknown, "BackendDown")
	cluster.AssertEvent("sessions", operator.Warning, "BackendDown")

	deadline := time.Now().Add(5 * time.Second)
	for attempts.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("expected retry from ConditionError, attempts = %d", attempts.Load())
		}
		time.Sleep(25 * time.Millisecond)
	}

	recovered.Store(true)
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue, "Synced")
}

func TestWriteStatusAutoSyncsObservedGenerationInCluster(t *testing.T) {
	handler := func(_ *operator.Request, _ *fixture.Cache) *operator.Result {
		return operator.Apply().Ready("Synced", "ok")
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })

	cluster.Create(cache(1))
	cluster.AssertThat[fixture.Cache]("sessions", "ObservedGeneration 1", func(s *fixture.Cache) bool {
		return s.Generation == 1 && s.Status.ObservedGeneration == 1
	})

	cluster.Update[fixture.Cache]("sessions", func(s *fixture.Cache) { s.Spec.Replicas = 3 })
	cluster.AssertThat[fixture.Cache]("sessions", "ObservedGeneration 2", func(s *fixture.Cache) bool {
		return s.Generation == 2 && s.Status.ObservedGeneration == 2
	})
}

func TestAnEventOnAClusterScopedObjectIsFoundWhereTheAPIServerRecordsIt(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Reconcile(func(r *operator.Request, s *fixture.CacheSettings) *operator.Result {
			r.Event(operator.Normal, "Seen", "settings %s seen", s.Name)

			return nil
		})
	})
	cluster.Create(&fixture.CacheSettings{Name: "cluster"})

	cluster.AssertEvent("cluster", operator.Normal, "Seen")
	cluster.AssertEventMessage("cluster", operator.Normal, "Seen", "settings cluster seen")
}
