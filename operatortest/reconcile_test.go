package operatortest_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/date"
	"github.com/capstan-operator/capstan/httpclient"
	"github.com/capstan-operator/capstan/httpclienttest"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

type fakeT struct {
	testing.TB
	msg    string
	failed bool
}

func (f *fakeT) Helper() {}

func (f *fakeT) Fatalf(format string, args ...any) {
	f.failed = true
	f.msg = fmt.Sprintf(format, args...)
	panic(f)
}

func (f *fakeT) fatal(fn func()) {
	defer func() {
		if r := recover(); r != f {
			panic(r)
		}
	}()
	fn()
}

func subject() *corev1.ConfigMap {
	return &corev1.ConfigMap{Name: "sessions"}
}

func TestReconcilePassesTheSubjectAndTheOwnedObjects(t *testing.T) {
	owned := &appsv1.StatefulSet{Name: "sessions"}
	var seenOwned *appsv1.StatefulSet
	var seenName string

	operatortest.Reconcile(t, func(r *operator.Request, cm *corev1.ConfigMap) *operator.Result {
		seenName = cm.Name
		seenOwned = r.Owned[appsv1.StatefulSet]()

		return operator.Apply()
	}, subject(), operatortest.WithOwned(owned))

	if seenName != "sessions" || seenOwned != owned {
		t.Fatalf("name = %q, owned = %v", seenName, seenOwned)
	}
}

func TestOwnedIsNilWhenTheKindIsNotThere(t *testing.T) {
	var got *appsv1.StatefulSet

	operatortest.Reconcile(t, func(r *operator.Request, cm *corev1.ConfigMap) *operator.Result {
		got = r.Owned[appsv1.StatefulSet]()

		return operator.Apply()
	}, subject(), operatortest.WithOwned(&corev1.Service{}))

	if got != nil {
		t.Fatalf("Owned = %v, want nil", got)
	}
}

func TestAppliedFindsAnObjectByKindAndName(t *testing.T) {
	outcome := operatortest.Reconcile(t, func(r *operator.Request, cm *corev1.ConfigMap) *operator.Result {
		return operator.Apply(
			&corev1.Service{Name: "sessions"},
			&appsv1.StatefulSet{Name: "sessions"},
		)
	}, subject())

	if sts := outcome.Applied[appsv1.StatefulSet]("sessions"); sts == nil {
		t.Fatal("no StatefulSet")
	}
}

func TestAppliedFailsTheTestWhenTheNameIsAbsent(t *testing.T) {
	ft := &fakeT{TB: t}
	outcome := operatortest.Reconcile(ft, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
		return operator.Apply(&appsv1.StatefulSet{Name: "other"})
	}, subject())

	ft.fatal(func() { outcome.Applied[appsv1.StatefulSet]("sessions") })

	if !ft.failed {
		t.Fatal("the test did not fail")
	}
}

func TestResultKeepsTheReadinessOverride(t *testing.T) {
	outcome := operatortest.Reconcile(t, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
		return operator.Apply().NotReady("Waiting", "%d pods", 2)
	}, subject())

	got := outcome.Result.Readiness()
	if got == nil || got.Ready || got.Reason != "Waiting" || got.Message != "2 pods" {
		t.Fatalf("readiness = %+v", got)
	}
}

func TestReadyOverridesWithATrueCondition(t *testing.T) {
	got := operator.Apply().Ready("Done", "ok").Readiness()

	if got == nil || !got.Ready || got.Reason != "Done" {
		t.Fatalf("readiness = %+v", got)
	}
}

func TestRequeueAfterIsZeroUnlessTheHandlerAsksForIt(t *testing.T) {
	asks := func(d time.Duration) *operatortest.Outcome {
		return operatortest.Reconcile(t, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
			return operator.Apply().RequeueAfter(d)
		}, subject())
	}

	if got := asks(90 * time.Second).RequeueAfter(); got != 90*time.Second {
		t.Fatalf("requeue after = %s", got)
	}
	if got := asks(-time.Second).RequeueAfter(); got != 0 {
		t.Fatalf("requeue after a negative delay = %s", got)
	}
	plain := operatortest.Reconcile(t, func(*operator.Request, *corev1.ConfigMap) *operator.Result { return operator.Apply() }, subject())
	if got := plain.RequeueAfter(); got != 0 {
		t.Fatalf("requeue after = %s", got)
	}
}

type registry struct{ Host string }

func TestReconcileGivesTheHandlerTheServicesInItsContext(t *testing.T) {
	var host string

	operatortest.Reconcile(t, func(r *operator.Request, cm *corev1.ConfigMap) *operator.Result {
		host = operator.ServicesOf[*registry](r.Context()).Host

		return operator.Apply()
	}, subject(), operatortest.WithServices(&registry{Host: "mirror.example.com"}))

	if host != "mirror.example.com" {
		t.Fatalf("host = %q", host)
	}
}

func TestPatchedFindsAnObjectByKindAndNameAndIsNotApplied(t *testing.T) {
	outcome := operatortest.Reconcile(t, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
		return operator.Apply().Patch(&corev1.Service{Name: "sessions"})
	}, subject())

	if outcome.Patched[corev1.Service]("sessions") == nil || len(outcome.Result.Applied()) != 0 {
		t.Fatalf("patched = %v, applied = %v", outcome.Result.Patched(), outcome.Result.Applied())
	}
}

func TestPatchedFailsTheTestWhenTheNameIsAbsent(t *testing.T) {
	ft := &fakeT{TB: t}
	outcome := operatortest.Reconcile(ft, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
		return operator.Apply().Patch(&corev1.Service{Name: "other"})
	}, subject())

	ft.fatal(func() { outcome.Patched[corev1.Service]("sessions") })

	if !ft.failed {
		t.Fatal("the test did not fail")
	}
}

func TestPrunedIsEmptyWhenTheResultIsNotReady(t *testing.T) {
	existing := &appsv1.StatefulSet{Name: "old"}
	prune := func(finish func(*operator.Result) *operator.Result) []string {
		return operatortest.Reconcile(t, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
			return finish(operator.Apply())
		}, subject(), operatortest.WithOwned(existing)).Pruned[appsv1.StatefulSet]()
	}

	notReady := prune(func(r *operator.Result) *operator.Result { return r.NotReady("Waiting", "later") })
	unknown := prune(func(r *operator.Result) *operator.Result { return r.Unknown("Offline", "retry") })
	ready := prune(func(r *operator.Result) *operator.Result { return r.Ready("Done", "ok") })

	if len(notReady) != 0 || len(unknown) != 0 || len(ready) != 1 {
		t.Fatalf("not ready = %v, unknown = %v, ready = %v", notReady, unknown, ready)
	}
}

func TestUnknownReadinessSetsConditionUnknown(t *testing.T) {
	outcome := operatortest.Reconcile(t, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
		return operator.Apply().Unknown("BackendDown", "code %d", 503)
	}, subject())

	got := outcome.Result.Readiness()
	if got == nil || got.Status != metav1.ConditionUnknown || got.Ready || got.Reason != "BackendDown" ||
		got.Message != "code 503" {
		t.Fatalf("readiness = %+v", got)
	}
}

func TestReleaseAndEventsAreExposedOnOutcome(t *testing.T) {
	outcome := operatortest.Reconcile(t, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
		return operator.Release().
			Event(operator.Normal, "Deleted", "removed %s", "bucket").
			Event(operator.Warning, "Slow", "took long")
	}, subject())

	if !outcome.Released() {
		t.Fatal("Released() = false, want true")
	}
	evs := outcome.Events()
	if len(evs) != 2 || evs[0].Type != operator.Normal || evs[0].Reason != "Deleted" ||
		evs[0].Message != "removed bucket" || evs[1].Type != operator.Warning {
		t.Fatalf("Events() = %+v", evs)
	}
	if operatortest.Reconcile(t, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
		return operator.Apply()
	}, subject()).Released() {
		t.Fatal("Apply().Released() = true, want false")
	}
}

func TestRequestGetReadsOwnedAndReadingObjectsInMemory(t *testing.T) {
	subj := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "sessions", Namespace: "team-a"}}
	owned := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "creds", Namespace: "team-a"}}
	shared := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "shared", Namespace: "team-a"}}
	otherNS := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "foreign", Namespace: "team-b"}}

	operatortest.Reconcile(t, func(r *operator.Request, cm *corev1.ConfigMap) *operator.Result {
		gotOwned, err := r.Get[corev1.Secret]("creds")
		if err != nil || gotOwned != owned {
			t.Fatalf("Get(creds) = %v, %v", gotOwned, err)
		}
		gotShared, err := r.Get[corev1.Secret]("shared")
		if err != nil || gotShared != shared {
			t.Fatalf("Get(shared) = %v, %v", gotShared, err)
		}
		gotForeign, err := r.Get[corev1.Secret]("foreign")
		if err != nil || gotForeign != nil {
			t.Fatalf("Get(foreign) = %v, %v, want nil", gotForeign, err)
		}
		gotMissing, err := r.Get[corev1.Secret]("missing")
		if err != nil || gotMissing != nil {
			t.Fatalf("Get(missing) = %v, %v, want nil", gotMissing, err)
		}

		return operator.Apply()
	}, subj, operatortest.WithOwned(owned), operatortest.WithObjects(shared, otherNS))
}

func TestRequestImplementsContextForClockAndServices(t *testing.T) {
	var host string
	var now time.Time
	var ctxErr error

	operatortest.Reconcile(t, func(r *operator.Request, cm *corev1.ConfigMap) *operator.Result {
		host = operator.ServicesOf[*registry](r).Host
		now = date.Now(r)
		ctxErr = r.Err()
		_, _ = r.Deadline()
		_ = r.Done()

		return operator.Apply()
	}, subject(), operatortest.WithServices(&registry{Host: "mirror.example.com"}))

	if host != "mirror.example.com" || now.IsZero() || ctxErr != nil {
		t.Fatalf("host=%q now=%v err=%v", host, now, ctxErr)
	}
}

type classifiedError struct {
	cond  metav1.Condition
	retry time.Duration
	event operator.Event
}

func (e *classifiedError) Error() string               { return e.cond.Message }
func (e *classifiedError) Condition() metav1.Condition { return e.cond }
func (e *classifiedError) RequeueAfter() time.Duration { return e.retry }
func (e *classifiedError) Event() operator.Event       { return e.event }

func TestFailTranslatesConditionErrorWithRequeueAndEvent(t *testing.T) {
	ce := &classifiedError{
		cond: metav1.Condition{
			Type:    "Ready",
			Status:  metav1.ConditionUnknown,
			Reason:  "ApiUnavailable",
			Message: "503 service unavailable",
		},
		retry: 15 * time.Second,
		event: operator.Event{
			Type:    operator.Warning,
			Reason:  "ApiUnavailable",
			Message: "503 service unavailable",
		},
	}

	res := operator.Fail(fmt.Errorf("sync bucket: %w", ce))

	if res.Err() != nil {
		t.Fatalf("Err() = %v, want nil", res.Err())
	}
	got := res.Readiness()
	if got == nil || got.Status != metav1.ConditionUnknown || got.Ready ||
		got.Reason != "ApiUnavailable" || got.Message != "503 service unavailable" {
		t.Fatalf("Readiness() = %+v", got)
	}
	if res.Requeue() != 15*time.Second {
		t.Fatalf("Requeue() = %s, want 15s", res.Requeue())
	}
	if evs := res.Events(); len(evs) != 1 || evs[0] != ce.event {
		t.Fatalf("Events() = %+v, want [%+v]", evs, ce.event)
	}
	if res.Pruning() {
		t.Fatal("Pruning() = true, want false")
	}

	noEvent := operator.Fail(&classifiedError{
		cond: metav1.Condition{Status: metav1.ConditionFalse, Reason: "Missing", Message: "not found"},
	})
	if len(noEvent.Events()) != 0 {
		t.Fatalf("Events() = %+v, want empty when Event().Reason is empty", noEvent.Events())
	}

	if nilRes := operator.Fail(nil); nilRes.Err() != nil || nilRes.Readiness() != nil {
		t.Fatalf("Fail(nil) = err:%v readiness:%+v", nilRes.Err(), nilRes.Readiness())
	}
}

func TestFailPreservesPlainErrorForBackoff(t *testing.T) {
	plain := errors.New("boom")
	res := operator.Fail(plain)

	if !errors.Is(res.Err(), plain) {
		t.Fatalf("Err() = %v, want %v", res.Err(), plain)
	}
	if res.Readiness() != nil || res.Requeue() != 0 || len(res.Events()) != 0 || res.Pruning() {
		t.Fatalf("unexpected fields on plain Fail result: %+v", res)
	}
}

func TestNotReadyAndUnknownShorthandsAndWarn(t *testing.T) {
	nr := operator.NotReady("Pending", "waiting %d", 2).Warn()
	gotNR := nr.Readiness()
	if gotNR == nil || gotNR.Status != metav1.ConditionFalse || gotNR.Ready ||
		gotNR.Reason != "Pending" || gotNR.Message != "waiting 2" {
		t.Fatalf("NotReady readiness = %+v", gotNR)
	}
	wantNR := operator.Event{Type: operator.Warning, Reason: "Pending", Message: "waiting 2"}
	if evs := nr.Events(); len(evs) != 1 || evs[0] != wantNR {
		t.Fatalf("NotReady.Warn events = %+v, want [%+v]", evs, wantNR)
	}

	uk := operator.Unknown("ApiDown", "status %d", 503).Warn()
	gotUK := uk.Readiness()
	if gotUK == nil || gotUK.Status != metav1.ConditionUnknown || gotUK.Ready ||
		gotUK.Reason != "ApiDown" || gotUK.Message != "status 503" {
		t.Fatalf("Unknown readiness = %+v", gotUK)
	}
	wantUK := operator.Event{Type: operator.Warning, Reason: "ApiDown", Message: "status 503"}
	if evs := uk.Events(); len(evs) != 1 || evs[0] != wantUK {
		t.Fatalf("Unknown.Warn events = %+v, want [%+v]", evs, wantUK)
	}

	if evs := operator.Apply().Warn().Events(); len(evs) != 0 {
		t.Fatalf("Apply().Warn() events = %+v, want empty", evs)
	}
	if evs := operator.NotReady("", "no reason").Warn().Events(); len(evs) != 0 {
		t.Fatalf("NotReady empty reason Warn() events = %+v, want empty", evs)
	}
}

func TestBuiltInConditionErrorsTranslateThroughFail(t *testing.T) {
	cause := errors.New("connection refused")
	nrErr := operator.NotReadyError("SecretConflict", "owned by %s", "other").
		Warn().
		RetryAfter(15 * time.Second)
	nrRes := operator.Fail(nrErr)
	if nrRes.Err() != nil {
		t.Fatalf("Err() = %v, want nil", nrRes.Err())
	}
	if got := nrRes.Readiness(); got == nil || got.Status != metav1.ConditionFalse ||
		got.Reason != "SecretConflict" || got.Message != "owned by other" {
		t.Fatalf("NotReadyError readiness = %+v", got)
	}
	if nrRes.Requeue() != 15*time.Second {
		t.Fatalf("NotReadyError Requeue() = %s, want 15s", nrRes.Requeue())
	}
	wantNREvent := operator.Event{
		Type:    operator.Warning,
		Reason:  "SecretConflict",
		Message: "owned by other",
	}
	if evs := nrRes.Events(); len(evs) != 1 || evs[0] != wantNREvent {
		t.Fatalf("NotReadyError events = %+v, want [%+v]", evs, wantNREvent)
	}

	ukErr := operator.UnknownError("UpstreamDown", "code %d", 503).
		Wrap(cause).
		Warn().
		RetryAfter(30 * time.Second)
	wrapped := fmt.Errorf("sync bucket: %w", ukErr)
	if !errors.Is(wrapped, cause) {
		t.Fatal("wrapped UnknownError does not match cause with errors.Is")
	}
	ukRes := operator.Fail(wrapped)
	if ukRes.Err() != nil {
		t.Fatalf("Err() = %v, want nil", ukRes.Err())
	}
	if got := ukRes.Readiness(); got == nil || got.Status != metav1.ConditionUnknown ||
		got.Reason != "UpstreamDown" || got.Message != "code 503" {
		t.Fatalf("UnknownError readiness = %+v", got)
	}
	if ukRes.Requeue() != 30*time.Second {
		t.Fatalf("UnknownError Requeue() = %s, want 30s", ukRes.Requeue())
	}
	wantUKEvent := operator.Event{
		Type:    operator.Warning,
		Reason:  "UpstreamDown",
		Message: "code 503",
	}
	if evs := ukRes.Events(); len(evs) != 1 || evs[0] != wantUKEvent {
		t.Fatalf("UnknownError events = %+v, want [%+v]", evs, wantUKEvent)
	}

	quiet := operator.NotReadyError("Silent", "").Wrap(cause).RetryAfter(-time.Second)
	if quiet.Error() != cause.Error() {
		t.Fatalf("Error() = %q, want %q", quiet.Error(), cause.Error())
	}
	quietRes := operator.Fail(quiet)
	if quietRes.Requeue() != 0 || len(quietRes.Events()) != 0 {
		t.Fatalf("quiet result: requeue=%s events=%+v", quietRes.Requeue(), quietRes.Events())
	}
}

func TestRequestConditionAndReadyDurationWithFrozenClock(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	t.Run("matching false condition with frozen clock", func(t *testing.T) {
		s := &fixture.Cache{
			ObjectMeta: metav1.ObjectMeta{Name: "sessions"},
			Status: fixture.CacheStatus{
				Conditions: []metav1.Condition{{
					Type:               "Ready",
					Status:             metav1.ConditionFalse,
					Reason:             "Pending",
					LastTransitionTime: metav1.NewTime(now.Add(-6 * time.Minute)),
				}},
			},
		}
		var cond, missing *metav1.Condition
		var pendingDur, otherDur time.Duration

		operatortest.Reconcile(t, func(r *operator.Request, cache *fixture.Cache) *operator.Result {
			cond = r.Condition("Ready")
			missing = r.Condition("Other")
			pendingDur = r.ReadyDuration("Pending")
			otherDur = r.ReadyDuration("Different")

			return operator.Apply()
		}, s, operatortest.WithNow(now))

		if cond == nil || cond.Reason != "Pending" || missing != nil {
			t.Fatalf("cond=%+v missing=%+v", cond, missing)
		}
		if pendingDur != 6*time.Minute || otherDur != 0 {
			t.Fatalf("pendingDur=%s otherDur=%s, want 6m and 0s", pendingDur, otherDur)
		}
	})

	t.Run("non-false, zero time, future time and no conditions return zero", func(t *testing.T) {
		cases := map[string]fixture.CacheStatus{
			"true": {Conditions: []metav1.Condition{{
				Type:               "Ready",
				Status:             metav1.ConditionTrue,
				Reason:             "Pending",
				LastTransitionTime: metav1.NewTime(now.Add(-5 * time.Minute)),
			}}},
			"unknown": {Conditions: []metav1.Condition{{
				Type:               "Ready",
				Status:             metav1.ConditionUnknown,
				Reason:             "Pending",
				LastTransitionTime: metav1.NewTime(now.Add(-5 * time.Minute)),
			}}},
			"zero transition": {Conditions: []metav1.Condition{{
				Type:   "Ready",
				Status: metav1.ConditionFalse,
				Reason: "Pending",
			}}},
			"future transition": {Conditions: []metav1.Condition{{
				Type:               "Ready",
				Status:             metav1.ConditionFalse,
				Reason:             "Pending",
				LastTransitionTime: metav1.NewTime(now.Add(2 * time.Minute)),
			}}},
		}
		cluster := operatortest.New(t, operator.Options{}).TravelTo(now)
		for name, st := range cases {
			t.Run(name, func(t *testing.T) {
				s := &fixture.Cache{ObjectMeta: metav1.ObjectMeta{Name: "sessions"}, Status: st}
				var got time.Duration
				operatortest.Reconcile(t, func(r *operator.Request, cache *fixture.Cache) *operator.Result {
					got = r.ReadyDuration("Pending")

					return operator.Apply()
				}, s, operatortest.WithContext(cluster.Operator().Context()))
				if got != 0 {
					t.Fatalf("ReadyDuration = %s, want 0", got)
				}
			})
		}

		operatortest.Reconcile(t, func(r *operator.Request, cm *corev1.ConfigMap) *operator.Result {
			if r.Condition("Ready") != nil || r.ReadyDuration("Pending") != 0 {
				t.Fatal("expected nil condition and zero duration for ConfigMap")
			}

			return operator.Apply()
		}, subject(), operatortest.WithNow(now))
	})
}

func TestReconcileInterceptsPackageLevelHTTPClient(t *testing.T) {
	t.Run("with WithHTTP", func(t *testing.T) {
		httpClient, fake := operatortest.HTTP(t)
		fake.Respond("api.example.test/ping", httpclienttest.Text("pong"))
		var body string

		operatortest.Reconcile(t, func(r *operator.Request, cm *corev1.ConfigMap) *operator.Result {
			res, err := httpclient.Get(r, "https://api.example.test/ping")
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			body = res.Text()

			return operator.Apply()
		}, subject(), operatortest.WithHTTP(httpClient))

		if body != "pong" {
			t.Fatalf("body = %q, want pong", body)
		}
		fake.AssertSentCount(1)
	})

	t.Run("with WithContext from cluster", func(t *testing.T) {
		cluster := operatortest.New(t, operator.Options{})
		fake := httpclienttest.New(cluster.Operator()).
			PreventStrayRequests().
			Respond("api.example.test/ping", httpclienttest.Text("from-cluster"))
		var body string

		operatortest.Reconcile(t, func(r *operator.Request, cm *corev1.ConfigMap) *operator.Result {
			res, err := httpclient.Get(r, "https://api.example.test/ping")
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			body = res.Text()

			return operator.Apply()
		}, subject(), operatortest.WithContext(cluster.Operator().Context()))

		if body != "from-cluster" {
			t.Fatalf("body = %q, want from-cluster", body)
		}
		fake.AssertSentCount(1)
	})
}
