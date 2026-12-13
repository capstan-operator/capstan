package operatortest_test

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

var reconciles = operator.Counter("operatortest_reconciles_total", "Reconciles of a cache.", "cache")

var stock = operator.Gauge("operatortest_stock", "Items in stock.", "cache")

func countAndStock(r *operator.Request, cache *fixture.Cache) *operator.Result {
	if r.HasSpecChanged() {
		reconciles.With(cache.Name).Inc()
	}
	stock.With(cache.Name).Set(float64(cache.Spec.Replicas))

	return operator.Apply().Ready("Counted", "ok")
}

func TestACounterIncrementedByTheControllerReachesTheAssertedValue(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countAndStock) })

	cluster.Create(cache(1))

	cluster.Operator().AssertMetric("operatortest_reconciles_total", 1)
}

func TestACounterCountsOnlyWhatHappenedSinceTheClusterWasCreated(t *testing.T) {
	reconciles.With("elsewhere").Add(5)
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countAndStock) })

	cluster.Create(cache(1))

	cluster.Operator().AssertMetric("operatortest_reconciles_total", 1)
}

func TestAGaugeIsAssertedAtItsCurrentValue(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countAndStock) })

	cluster.Create(cache(3))

	cluster.Operator().AssertMetric("operatortest_stock", 3)
}

func TestRegisteringAMetricTwiceReturnsTheSameSeries(t *testing.T) {
	again := operator.Counter("operatortest_reconciles_total", "Reconciles of a cache.", "cache")

	again.With("twice").Inc()

	if got := testutil.ToFloat64(reconciles.With("twice")); got != 1 {
		t.Fatalf("the first registration sees %v, want 1", got)
	}
}
