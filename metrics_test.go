package operator

import (
	"context"
	"runtime"
	"strconv"
	"testing"
	"time"
	"weak"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

func TestHistogramSinceObservesTheSecondsElapsedForTheLabels(t *testing.T) {
	h := Histogram("operator_since_seconds", "Test.", "result")
	ctx := WithMetricsRegistry(t.Context(), prometheus.NewRegistry())

	result := "ok-" + strconv.FormatInt(time.Now().UnixNano(), 10)

	h.Since(ctx, time.Now().Add(-3*time.Second), result)

	var m dto.Metric
	if err := h.With(ctx, result).(prometheus.Metric).Write(&m); err != nil {
		t.Fatal(err)
	}
	if m.GetHistogram().GetSampleCount() != 1 || m.GetHistogram().GetSampleSum() < 3 {
		t.Fatalf("count %d sum %v, want one observation of at least 3 seconds", m.GetHistogram().GetSampleCount(), m.GetHistogram().GetSampleSum())
	}
}

func TestTwoApplicationsKeepTheSameCounterApart(t *testing.T) {
	c := Counter("operator_apps_total", "Test.", "kind")
	first := WithMetricsRegistry(t.Context(), prometheus.NewRegistry())
	second := WithMetricsRegistry(t.Context(), prometheus.NewRegistry())

	c.With(first, "a").Inc()
	c.With(second, "a").Add(4)

	if got, other := testutil.ToFloat64(c.With(first, "a")), testutil.ToFloat64(c.With(second, "a")); got != 1 || other != 4 {
		t.Fatalf("first = %v, second = %v, want 1 and 4", got, other)
	}
}

func TestAMetricUsedWithoutAnApplicationCountsOnTheRegistryOfControllerRuntime(t *testing.T) {
	c := Counter("operator_no_app_total", "Test.")

	c.With(t.Context()).Inc()

	if got, err := testutil.GatherAndCount(metrics.Registry, "operator_no_app_total"); err != nil || got != 1 {
		t.Fatalf("series on the registry of controller-runtime = %d, err = %v, want 1", got, err)
	}
}

func gatheredSeries(t *testing.T, registry *prometheus.Registry, name string) int {
	t.Helper()
	n, err := testutil.GatherAndCount(registry, name)
	if err != nil {
		t.Fatal(err)
	}

	return n
}

func TestAGaugeSetThenDeletedIsAbsentFromTheGatherOfItsApplication(t *testing.T) {
	g := Gauge("operator_delete_gauge", "Test.", "name")
	registry := prometheus.NewRegistry()
	ctx := WithMetricsRegistry(t.Context(), registry)
	g.With(ctx, "a").Set(1)

	if !g.Delete(ctx, "a") {
		t.Fatal("Delete = false, want true for a series that existed")
	}
	if got := gatheredSeries(t, registry, "operator_delete_gauge"); got != 0 {
		t.Fatalf("series after Delete = %d, want 0", got)
	}
}

func TestADeleteInOneApplicationLeavesTheSameSeriesOfAnotherApplication(t *testing.T) {
	g := Gauge("operator_delete_apps", "Test.", "name")
	firstRegistry, secondRegistry := prometheus.NewRegistry(), prometheus.NewRegistry()
	first := WithMetricsRegistry(t.Context(), firstRegistry)
	second := WithMetricsRegistry(t.Context(), secondRegistry)
	g.With(first, "a").Set(1)
	g.With(second, "a").Set(1)

	g.Delete(first, "a")

	if a, b := gatheredSeries(t, firstRegistry, "operator_delete_apps"), gatheredSeries(t, secondRegistry, "operator_delete_apps"); a != 0 || b != 1 {
		t.Fatalf("series in first = %d, in second = %d, want 0 and 1", a, b)
	}
}

func TestADeleteBeforeAnyUseInTheApplicationReturnsFalseAndCreatesNothing(t *testing.T) {
	c := Counter("operator_delete_unused_total", "Test.", "name")
	h := Histogram("operator_delete_unused_seconds", "Test.", "name")
	registry := prometheus.NewRegistry()
	ctx := WithMetricsRegistry(t.Context(), registry)

	if c.Delete(ctx, "a") || h.Delete(ctx, "a") {
		t.Fatal("Delete = true, want false before any With")
	}
	families, err := registry.Gather()
	if err != nil || len(families) != 0 {
		t.Fatalf("families = %d, err = %v, want none", len(families), err)
	}
}

func TestDeletingACounterOrHistogramSeriesReportsWhetherItExisted(t *testing.T) {
	c := Counter("operator_delete_counter_total", "Test.", "name")
	h := Histogram("operator_delete_histogram_seconds", "Test.", "name")
	ctx := WithMetricsRegistry(t.Context(), prometheus.NewRegistry())
	c.With(ctx, "a").Inc()
	h.With(ctx, "a").Observe(1)

	if !c.Delete(ctx, "a") || c.Delete(ctx, "a") || !h.Delete(ctx, "a") || h.Delete(ctx, "a") {
		t.Fatal("Delete must report true once, then false, for a counter and a histogram")
	}
}

func TestDeleteWithTheWrongNumberOfValuesPanicsAsWithDoes(t *testing.T) {
	g := Gauge("operator_delete_arity", "Test.", "name")
	ctx := WithMetricsRegistry(t.Context(), prometheus.NewRegistry())

	defer func() {
		if recover() == nil {
			t.Fatal("Delete with two values for one label did not panic")
		}
	}()
	g.Delete(ctx, "a", "b")
}

func TestAnApplicationRegistryIsReleasedOnceNothingUsesIt(t *testing.T) {
	c := Counter("operator_released_total", "Test.")
	released := func() weak.Pointer[prometheus.Registry] {
		registry := prometheus.NewRegistry()
		c.With(WithMetricsRegistry(context.Background(), registry)).Inc()

		return weak.Make(registry)
	}()

	for range 5 {
		runtime.GC()
	}

	if released.Value() != nil {
		t.Fatal("the registry is still referenced after its application is gone")
	}
}
