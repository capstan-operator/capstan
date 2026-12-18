package operatortest_test

import (
	"fmt"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

var reconciles = operator.Counter("operatortest_reconciles_total", "Reconciles of a cache.", "cache")

var stock = operator.Gauge("operatortest_stock", "Items in stock.", "cache")

func countAndStock(r *operator.Request, cache *fixture.Cache) *operator.Result {
	if r.HasSpecChanged() {
		reconciles.With(r, cache.Name).Inc()
	}
	stock.With(r, cache.Name).Set(float64(cache.Spec.Replicas))

	return operator.Apply().Ready("Counted", "ok")
}

func TestACounterIncrementedByTheControllerReachesTheAssertedValue(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countAndStock) })

	cluster.Create(cache(1))

	cluster.Operator().AssertMetric("operatortest_reconciles_total", 1)
}

func TestACounterCountsOnlyWhatHappenedInItsOwnCluster(t *testing.T) {
	reconciles.With(t.Context(), "elsewhere").Add(5)
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countAndStock) })

	cluster.Create(cache(1))

	cluster.Operator().AssertMetric("operatortest_reconciles_total", 1)
}

func TestTwoClustersRunningTogetherCountTheSameCounterApart(t *testing.T) {
	for _, tc := range []struct {
		name   string
		caches int
	}{{"one", 1}, {"two", 2}, {"three", 3}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countAndStock) })

			for i := range tc.caches {
				cluster.Create(cache(1, func(c *fixture.Cache) { c.Name = fmt.Sprintf("cache-%d", i) }))
			}

			cluster.Operator().AssertMetric("operatortest_reconciles_total", float64(tc.caches))
		})
	}
}

func TestTwoClustersRunningTogetherSetTheSameGaugeApart(t *testing.T) {
	for _, tc := range []struct {
		name     string
		replicas int32
	}{{"three", 3}, {"seven", 7}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countAndStock) })

			cluster.Create(cache(tc.replicas))

			cluster.Operator().AssertMetric("operatortest_stock", float64(tc.replicas))
		})
	}
}

func TestAGaugeIsAssertedAtItsCurrentValue(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countAndStock) })

	cluster.Create(cache(3))

	cluster.Operator().AssertMetric("operatortest_stock", 3)
}

func TestDescribingAMetricTwiceReturnsTheSameSeriesInOneApplication(t *testing.T) {
	ctx := operator.WithMetricsRegistry(t.Context(), prometheus.NewRegistry())
	again := operator.Counter("operatortest_reconciles_total", "Reconciles of a cache.", "cache")

	reconciles.With(ctx, "twice").Inc()
	again.With(ctx, "twice").Inc()

	if got := testutil.ToFloat64(reconciles.With(ctx, "twice")); got != 2 {
		t.Fatalf("the series holds %v, want 2", got)
	}
}
