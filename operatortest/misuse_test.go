package operatortest_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

const readyAfterNotReady = `Ready("Counted") after NotReady("OnHold") is ignored, NotReady wins: return early instead`

type cleanupT struct {
	testing.TB
	cleanups []func()
	errors   []string
}

func (c *cleanupT) Helper() {}

func (c *cleanupT) Cleanup(f func()) { c.cleanups = append(c.cleanups, f) }

func (c *cleanupT) Errorf(format string, args ...any) {
	c.errors = append(c.errors, strings.TrimSpace(fmt.Sprintf(format, args...)))
}

func (c *cleanupT) finish() {
	for _, f := range slices.Backward(c.cleanups) {
		f()
	}
}

func readyAfterHold(_ *operator.Request, cache *fixture.Cache) *operator.Result {
	return operator.Apply().NotReadyf("OnHold", "held by %s", cache.Name).Ready("Counted", "ok")
}

func TestOutcomeFailsWhenAResultCallsReadyAfterNotReady(t *testing.T) {
	ft := &fakeT{TB: t}

	ft.fatal(func() {
		operatortest.Reconcile(ft, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
			return operator.Apply().NotReadyf("OnHold", "held").Ready("Counted", "ok")
		}, subject())
	})

	if ft.msg != readyAfterNotReady {
		t.Fatalf("message = %q, want %q", ft.msg, readyAfterNotReady)
	}
}

func TestAResultThatCallsReadyAfterNotReadyStillReportsNotReady(t *testing.T) {
	result := operator.Apply().NotReadyf("OnHold", "held").Ready("Counted", "ok")

	got := result.Readiness()
	if got.Ready || got.Reason != "OnHold" {
		t.Fatalf("readiness = %+v, want NotReady OnHold", got)
	}
}

func TestAClusterRunFailsWhenAReconcileCallsReadyAfterNotReady(t *testing.T) {
	ct := &cleanupT{TB: t}
	cluster := cachesWith(ct, func(c *operator.Router) { c.Reconcile(readyAfterHold) })
	cluster.Create(cache(1))
	cluster.AssertNotReady[fixture.Cache]("sessions", "OnHold")

	ct.finish()

	if !slices.Equal(ct.errors, []string{readyAfterNotReady}) {
		t.Fatalf("errors = %q, want one %q", ct.errors, readyAfterNotReady)
	}
}

const nilError = `NotReady("OnHold", nil) has no error: pass the error, or use NotReadyf`

func TestOutcomeFailsWhenAResultCallsNotReadyWithANilError(t *testing.T) {
	ft := &fakeT{TB: t}

	ft.fatal(func() {
		operatortest.Reconcile(ft, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
			return operator.NotReady("OnHold", nil)
		}, subject())
	})

	if ft.msg != nilError {
		t.Fatalf("message = %q, want %q", ft.msg, nilError)
	}
}

func TestAClusterRunFailsWhenAReconcileCallsNotReadyWithANilError(t *testing.T) {
	ct := &cleanupT{TB: t}
	cluster := cachesWith(ct, func(c *operator.Router) {
		c.Reconcile(func(*operator.Request, *fixture.Cache) *operator.Result { return operator.NotReady("OnHold", nil) })
	})
	cluster.Create(cache(1))
	cluster.AssertNotReady[fixture.Cache]("sessions", "OnHold")

	ct.finish()

	if !slices.Equal(ct.errors, []string{nilError}) {
		t.Fatalf("errors = %q, want one %q", ct.errors, nilError)
	}
}
