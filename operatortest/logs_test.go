package operatortest_test

import (
	"strings"
	"testing"
	"time"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func tailOf(r *operator.Request, cache *fixture.Cache) *operator.Result {
	out, err := r.Logs(cache.Name+"-0", operator.LogContainer("cache"), operator.LogTail(20), operator.LogSince(time.Minute), operator.LogPrevious())
	if err != nil {
		return operator.NotReadyf("LogsFailed", "%v", err)
	}
	cache.Status.Seen = strings.TrimSpace(out)

	return operator.Apply().Ready("Read", "ok")
}

func TestFakedLogsAnswerWhatTheControllerReadsFromAPod(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(tailOf).ReadsLogs() })
	cluster.Pod("sessions-0").Logs("panic: out of memory\n")

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the log in the status", func(s *fixture.Cache) bool { return s.Status.Seen == "panic: out of memory" })
}

func TestLogsOfAPodWithNoFakeFailNamingThePod(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(tailOf).ReadsLogs() })
	cluster.Pod("other-0").Logs("unused")

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the unfaked pod named", func(s *fixture.Cache) bool {
		ready := readyOf(s)

		return ready != nil && ready.Reason == "LogsFailed" && strings.Contains(ready.Message, "sessions-0")
	})
}

func TestAControllerThatDoesNotDeclareReadsLogsCannotReadLogs(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(tailOf) })
	cluster.Pod("sessions-0").Logs("anything")

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the refusal", func(s *fixture.Cache) bool {
		ready := readyOf(s)

		return ready != nil && ready.Reason == "LogsFailed" && strings.Contains(ready.Message, "ReadsLogs()")
	})
}

func TestLogsInAUnitReconcileAnswerFromWithLogs(t *testing.T) {
	subject := cache(1)
	subject.Namespace = "caches"

	outcome := operatortest.Reconcile(t, tailOf, subject, operatortest.WithLogs("sessions-0", "boom\n"))

	if got := subject.Status.Seen; got != "boom" {
		t.Fatalf("seen = %q, outcome %v", got, outcome.Result)
	}
}

func TestTheLastLogsOfAPodWinSoATestCanChangeThemMidway(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(tailOf).ReadsLogs() })
	cluster.Pod("sessions-0").Logs("crashing")
	cluster.Pod("sessions-0").Logs("recovered")

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the newest log", func(s *fixture.Cache) bool { return s.Status.Seen == "recovered" })
}
