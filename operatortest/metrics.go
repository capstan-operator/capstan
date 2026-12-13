package operatortest

import (
	"context"
	"fmt"

	dto "github.com/prometheus/client_model/go"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

type totals map[string]float64

func gatherTotals() (counted, current totals, err error) {
	families, err := metrics.Registry.Gather()
	if err != nil {
		return nil, nil, err
	}
	counted, current = totals{}, totals{}
	for _, family := range families {
		for _, m := range family.GetMetric() {
			switch family.GetType() {
			case dto.MetricType_COUNTER:
				counted[family.GetName()] += m.GetCounter().GetValue()
			case dto.MetricType_HISTOGRAM:
				counted[family.GetName()] += float64(m.GetHistogram().GetSampleCount())
			case dto.MetricType_GAUGE:
				current[family.GetName()] += m.GetGauge().GetValue()
			}
		}
	}

	return counted, current, nil
}

// AssertMetric fails the test unless the metric, summed over its labels, reaches value, polling until it does.
// A counter or a histogram counts what happened since the cluster was created. A gauge is its current value.
func (o *Operator) AssertMetric(name string, value float64) {
	c := o.cluster
	c.t.Helper()
	c.boot()
	c.eventually(fmt.Sprintf("metric %s to be %v", name, value), func(context.Context) (bool, string) {
		counted, current, err := gatherTotals()
		if err != nil {
			return false, err.Error()
		}
		if got, ok := counted[name]; ok {
			got -= c.baseline[name]

			return got == value, fmt.Sprint(got)
		}
		if got, ok := current[name]; ok {
			return got == value, fmt.Sprint(got)
		}

		return false, "no metric with that name"
	})
}
