package operator

import (
	"strconv"
	"testing"
	"time"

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
