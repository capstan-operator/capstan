package operator

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"

	"github.com/capstan-operator/capstan/internal/scope"
)

type series[V prometheus.Collector] struct {
	labels int
	build  func() V
}

type vecSet struct {
	mu   sync.Mutex
	vecs map[any]any
}

var sharedVecs = &vecSet{vecs: map[any]any{}}

func newSeries[V prometheus.Collector](labels []string, build func() V) *series[V] {
	return &series[V]{labels: len(labels), build: build}
}

func vecsOf(ctx context.Context) *vecSet {
	if app, ok := scope.Find[*application](ctx); ok {
		return app.vecSet()
	}

	return sharedVecs
}

func (s *series[V]) delete(ctx context.Context, values []string, drop func(V, ...string) bool) bool {
	if len(values) != s.labels {
		panic(fmt.Sprintf("operator: metric has %d labels, got %d values", s.labels, len(values)))
	}
	set := vecsOf(ctx)
	set.mu.Lock()
	vec, ok := set.vecs[s].(V)
	set.mu.Unlock()

	return ok && drop(vec, values...)
}

func (s *series[V]) in(ctx context.Context) V {
	set := vecsOf(ctx)
	set.mu.Lock()
	defer set.mu.Unlock()
	if vec, ok := set.vecs[s].(V); ok {
		return vec
	}
	vec := register(metricsRegistryOf(ctx), s.build())
	set.vecs[s] = vec

	return vec
}

// CounterMetric is a counter with labels.
type CounterMetric struct {
	series *series[*prometheus.CounterVec]
}

// GaugeMetric is a gauge with labels.
type GaugeMetric struct{ series *series[*prometheus.GaugeVec] }

// HistogramMetric is a histogram with labels.
type HistogramMetric struct {
	series *series[*prometheus.HistogramVec]
}

// Counter describes a counter. The first use in an application creates it on the registry of that application.
func Counter(name, help string, labels ...string) *CounterMetric {
	return &CounterMetric{series: newSeries(labels, func() *prometheus.CounterVec {
		return prometheus.NewCounterVec(prometheus.CounterOpts{Name: name, Help: help}, labels)
	})}
}

// Gauge describes a gauge. The first use in an application creates it on the registry of that application.
func Gauge(name, help string, labels ...string) *GaugeMetric {
	return &GaugeMetric{series: newSeries(labels, func() *prometheus.GaugeVec {
		return prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: name, Help: help}, labels)
	})}
}

// Histogram describes a histogram with the default buckets. The first use in an application creates it on the registry of that application.
func Histogram(name, help string, labels ...string) *HistogramMetric {
	return &HistogramMetric{series: newSeries(labels, func() *prometheus.HistogramVec {
		return prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: name, Help: help, Buckets: prometheus.DefBuckets}, labels)
	})}
}

// With returns the counter of the application that ctx carries, for the label values, in the order Counter declared the labels.
func (m *CounterMetric) With(ctx context.Context, values ...string) prometheus.Counter {
	return m.series.in(ctx).WithLabelValues(values...)
}

// With returns the gauge of the application that ctx carries, for the label values, in the order Gauge declared the labels.
func (m *GaugeMetric) With(ctx context.Context, values ...string) prometheus.Gauge {
	return m.series.in(ctx).WithLabelValues(values...)
}

// With returns the histogram of the application that ctx carries, for the label values, in the order Histogram declared the labels.
func (m *HistogramMetric) With(ctx context.Context, values ...string) prometheus.Observer {
	return m.series.in(ctx).WithLabelValues(values...)
}

// Since observes the seconds elapsed since start for the label values, in the order Histogram declared the labels.
func (m *HistogramMetric) Since(ctx context.Context, start time.Time, values ...string) {
	m.With(ctx, values...).Observe(time.Since(start).Seconds())
}

// WithMetricsRegistry returns ctx for an application whose metrics live in registry. Without it, an application uses the registry of controller-runtime, which the metrics port serves.
func WithMetricsRegistry(ctx context.Context, registry metrics.RegistererGatherer) context.Context {
	ctx = withApplication(ctx)
	scope.Get[*application](ctx, "operator.WithMetricsRegistry").setMetrics(registry)

	return ctx
}

func metricsRegistryOf(ctx context.Context) metrics.RegistererGatherer {
	if app, ok := scope.Find[*application](ctx); ok {
		return app.metricsRegistry()
	}

	return metrics.Registry
}

func register[C prometheus.Collector](registry prometheus.Registerer, c C) C {
	if err := registry.Register(c); err != nil {
		if exists, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
			if same, ok := exists.ExistingCollector.(C); ok {
				return same
			}
		}
		panic(fmt.Sprintf("operator: register metric: %v", err))
	}

	return c
}

// Delete removes the series for the label values from the application that ctx carries, and reports whether it existed.
func (m *CounterMetric) Delete(ctx context.Context, values ...string) bool {
	return m.series.delete(ctx, values, (*prometheus.CounterVec).DeleteLabelValues)
}

// Delete removes the series for the label values from the application that ctx carries, and reports whether it existed.
func (m *GaugeMetric) Delete(ctx context.Context, values ...string) bool {
	return m.series.delete(ctx, values, (*prometheus.GaugeVec).DeleteLabelValues)
}

// Delete removes the series for the label values from the application that ctx carries, and reports whether it existed.
func (m *HistogramMetric) Delete(ctx context.Context, values ...string) bool {
	return m.series.delete(ctx, values, (*prometheus.HistogramVec).DeleteLabelValues)
}
