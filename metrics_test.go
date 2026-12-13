package operator

import (
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func TestHistogramSinceObservesTheSecondsElapsedForTheLabels(t *testing.T) {
	h := Histogram("operator_since_seconds", "Test.", "result")

	h.Since(time.Now().Add(-3*time.Second), "ok")

	var m dto.Metric
	if err := h.With("ok").(prometheus.Metric).Write(&m); err != nil {
		t.Fatal(err)
	}
	if m.GetHistogram().GetSampleCount() != 1 || m.GetHistogram().GetSampleSum() < 3 {
		t.Fatalf("count %d sum %v, want one observation of at least 3 seconds", m.GetHistogram().GetSampleCount(), m.GetHistogram().GetSampleSum())
	}
}
