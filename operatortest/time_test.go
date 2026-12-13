package operatortest_test

import (
	"testing"
	"time"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/date"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func stamp(r *operator.Request, cache *fixture.Cache) *operator.Result {
	cache.Status.Seen = date.Now(r).UTC().Format(time.RFC3339)

	return operator.Apply().Ready("Stamped", "ok")
}

func stampedWith(t *testing.T) *operatortest.Cluster {
	t.Helper()

	return cachesWith(t, func(c *operator.Router) { c.Reconcile(stamp) })
}

func assertStamped(cluster *operatortest.Cluster, at time.Time) {
	cluster.AssertThat[fixture.Cache]("sessions", "the stamp "+at.UTC().Format(time.RFC3339), func(s *fixture.Cache) bool {
		return s.Status.Seen == at.UTC().Format(time.RFC3339)
	})
}

func TestFreezeTimeReturnsTheTimeTheReconcileSees(t *testing.T) {
	cluster := stampedWith(t)

	frozen := cluster.FreezeTime()
	cluster.Create(cache(1))

	assertStamped(cluster, frozen)
}

func TestTravelWakesASubjectWithNoOtherChange(t *testing.T) {
	cluster := stampedWith(t)
	frozen := cluster.FreezeTime()
	cluster.Create(cache(1))
	assertStamped(cluster, frozen)

	cluster.Travel(2 * time.Hour)

	assertStamped(cluster, frozen.Add(2*time.Hour))
}

func TestTravelFreezesARunningClockFirst(t *testing.T) {
	cluster := stampedWith(t)
	cluster.Create(cache(1))
	before := time.Now()

	cluster.Travel(time.Hour)

	cluster.AssertThat[fixture.Cache]("sessions", "a stamp an hour ahead", func(s *fixture.Cache) bool {
		seen, err := time.Parse(time.RFC3339, s.Status.Seen)

		return err == nil && !seen.Before(before.Add(time.Hour).Truncate(time.Second)) && seen.Before(before.Add(time.Hour+time.Minute))
	})
}

func TestTravelToWakesASubjectWithNoOtherChange(t *testing.T) {
	cluster := stampedWith(t)
	frozen := cluster.FreezeTime()
	cluster.Create(cache(1))
	assertStamped(cluster, frozen)
	later := frozen.Add(26 * time.Hour)

	cluster.TravelTo(later)

	assertStamped(cluster, later)
}
