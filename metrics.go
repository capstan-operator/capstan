package operator

import (
	"errors"
	"fmt"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

// CounterMetric is a counter with labels.
type CounterMetric struct{ vec *prometheus.CounterVec }

// GaugeMetric is a gauge with labels.
type GaugeMetric struct{ vec *prometheus.GaugeVec }

// HistogramMetric is a histogram with labels.
type HistogramMetric struct{ vec *prometheus.HistogramVec }

// Counter registers a counter on the metrics registry of controller-runtime, which the metrics port serves.
func Counter(name, help string, labels ...string) *CounterMetric {
	return &CounterMetric{vec: register(prometheus.NewCounterVec(prometheus.CounterOpts{Name: name, Help: help}, labels))}
}

// Gauge registers a gauge on the metrics registry of controller-runtime, which the metrics port serves.
func Gauge(name, help string, labels ...string) *GaugeMetric {
	return &GaugeMetric{vec: register(prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: name, Help: help}, labels))}
}

// Histogram registers a histogram with the default buckets on the metrics registry of controller-runtime, which the metrics port serves.
func Histogram(name, help string, labels ...string) *HistogramMetric {
	return &HistogramMetric{vec: register(prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: name, Help: help, Buckets: prometheus.DefBuckets}, labels))}
}

// With returns the counter for the label values, in the order Counter declared the labels.
func (m *CounterMetric) With(values ...string) prometheus.Counter {
	return m.vec.WithLabelValues(values...)
}

// With returns the gauge for the label values, in the order Gauge declared the labels.
func (m *GaugeMetric) With(values ...string) prometheus.Gauge {
	return m.vec.WithLabelValues(values...)
}

// With returns the histogram for the label values, in the order Histogram declared the labels.
func (m *HistogramMetric) With(values ...string) prometheus.Observer {
	return m.vec.WithLabelValues(values...)
}

// Since observes the seconds elapsed since start for the label values, in the order Histogram declared the labels.
func (m *HistogramMetric) Since(start time.Time, values ...string) {
	m.With(values...).Observe(time.Since(start).Seconds())
}

func register[C prometheus.Collector](c C) C {
	if err := metrics.Registry.Register(c); err != nil {
		if exists, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
			if same, ok := exists.ExistingCollector.(C); ok {
				return same
			}
		}
		panic(fmt.Sprintf("operator: register metric: %v", err))
	}

	return c
}
