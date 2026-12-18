package operatortest

import (
	"context"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

type totals map[string]float64

func gatherTotals(registry prometheus.Gatherer) (counted, current totals, err error) {
	families, err := registry.Gather()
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
// A counter or a histogram counts what this cluster did, and a gauge is its current value. Each cluster has its own registry.
func (o *Operator) AssertMetric(name string, value float64) {
	c := o.cluster
	c.t.Helper()
	c.boot()
	c.eventually(fmt.Sprintf("metric %s to be %v", name, value), func(context.Context) (bool, string) {
		counted, current, err := gatherTotals(c.metrics)
		if err != nil {
			return false, err.Error()
		}
		if got, ok := counted[name]; ok {
			return got == value, fmt.Sprint(got)
		}
		if got, ok := current[name]; ok {
			return got == value, fmt.Sprint(got)
		}

		return false, "no metric with that name"
	})
}

// AssertNoMetric fails the test unless the cluster has no series of the metric, polling until none is left.
// A gauge whose series were all deleted is not gathered at all, so this holds after Delete on every series.
func (o *Operator) AssertNoMetric(name string) {
	c := o.cluster
	c.t.Helper()
	c.boot()
	c.eventually(fmt.Sprintf("metric %s to have no series", name), func(context.Context) (bool, string) {
		families, err := c.metrics.Gather()
		if err != nil {
			return false, err.Error()
		}
		for _, family := range families {
			if family.GetName() == name {
				return false, fmt.Sprintf("%d series", len(family.GetMetric()))
			}
		}

		return true, ""
	})
}
