package operatortest_test

import (
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
	"github.com/capstan-operator/capstan/operatortest/internal/tbtest"
)

const readyAfterNotReady = `Ready("Counted") after NotReady("OnHold") is ignored, NotReady wins: return early instead`

func readyAfterHold(_ *operator.Request, cache *fixture.Cache) *operator.Result {
	return operator.Apply().NotReady("OnHold", "held by %s", cache.Name).Ready("Counted", "ok")
}

func TestOutcomeFailsWhenAResultCallsReadyAfterNotReady(t *testing.T) {
	ft := tbtest.New(t)

	ft.Run(func() {
		operatortest.Reconcile(ft, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
			return operator.Apply().NotReady("OnHold", "held").Ready("Counted", "ok")
		}, subject())
	})

	if ft.Message() != readyAfterNotReady {
		t.Fatalf("message = %q, want %q", ft.Message(), readyAfterNotReady)
	}
}

func TestAClusterRunFailsWhenAReconcileCallsReadyAfterNotReady(t *testing.T) {
	ct := tbtest.New(t)
	cluster := cachesWith(ct, func(c *operator.Router) { c.Reconcile(readyAfterHold) })
	cluster.Create(cache(1))
	cluster.AssertNotReady[fixture.Cache]("sessions", "OnHold")

	ct.Finish()

	if !slices.Equal(ct.Errors(), []string{readyAfterNotReady}) {
		t.Fatalf("errors = %q, want one %q", ct.Errors(), readyAfterNotReady)
	}
}

const nilError = `NotReady("OnHold", nil) has no error or format: pass the error or a format string`

func TestOutcomeFailsWhenAResultCallsNotReadyWithANilError(t *testing.T) {
	ft := tbtest.New(t)

	ft.Run(func() {
		operatortest.Reconcile(ft, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
			return operator.NotReady("OnHold", nil)
		}, subject())
	})

	if ft.Message() != nilError {
		t.Fatalf("message = %q, want %q", ft.Message(), nilError)
	}
}

func TestAClusterRunFailsWhenAReconcileCallsNotReadyWithANilError(t *testing.T) {
	ct := tbtest.New(t)
	cluster := cachesWith(ct, func(c *operator.Router) {
		c.Reconcile(func(*operator.Request, *fixture.Cache) *operator.Result { return operator.NotReady("OnHold", nil) })
	})
	cluster.Create(cache(1))
	cluster.AssertNotReady[fixture.Cache]("sessions", "OnHold")

	ct.Finish()

	if !slices.Equal(ct.Errors(), []string{nilError}) {
		t.Fatalf("errors = %q, want one %q", ct.Errors(), nilError)
	}
}

func TestReconcileFailsTheResultWhenExistsReadsAnUnknownMember(t *testing.T) {
	outcome := operatortest.Reconcile(t, func(r *operator.Request, _ *corev1.ConfigMap) *operator.Result {
		r.Member("nowhere").Exists[corev1.ConfigMap]("settings")

		return operator.Apply().Ready("Counted", "ok")
	}, subject())

	if err := outcome.Result.Err(); err == nil || !strings.Contains(err.Error(), "member nowhere") {
		t.Fatalf("Err() = %v, want the failed read of member nowhere", err)
	}
}

func TestAssertNotReadyFailsOnAnUnknownReadiness(t *testing.T) {
	ft := tbtest.New(t)

	ft.Run(func() {
		operatortest.Reconcile(ft, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
			return operator.Unknown("Waiting", "not yet")
		}, subject()).AssertNotReady("Waiting")
	})

	if !ft.Failed() {
		t.Fatal("AssertNotReady passed on Ready=Unknown")
	}
}
