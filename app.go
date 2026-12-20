package operator

import (
	"context"
	"maps"
	"slices"
	"sync"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/metrics"

	"github.com/capstan-operator/capstan/httpclient"
	"github.com/capstan-operator/capstan/internal/otel"
	"github.com/capstan-operator/capstan/internal/scope"
)

type clientKey struct{}

type application struct {
	clock   *scope.Clock
	kinds   *kindSet
	metrics metrics.RegistererGatherer
	vecs    *vecSet
	http    *httpclient.Client

	mu             sync.RWMutex
	client         client.Client
	services       []any
	exec           Executor
	override       Executor
	logs           LogReader
	logsFake       LogReader
	memberLogsFake map[string]LogReader

	traces  *traceStore
	tracing *otel.Tracing

	wakeMu sync.Mutex
	wakes  []chan event.TypedGenericEvent[client.Object]

	bootMu sync.Mutex
	booted bool
}

func (a *application) subscribeWake() <-chan event.TypedGenericEvent[client.Object] {
	ch := make(chan event.TypedGenericEvent[client.Object], 1)
	a.wakeMu.Lock()
	defer a.wakeMu.Unlock()
	a.wakes = append(a.wakes, ch)

	return ch
}

func (a *application) wake() {
	a.wakeMu.Lock()
	defer a.wakeMu.Unlock()
	for _, ch := range a.wakes {
		select {
		case ch <- event.TypedGenericEvent[client.Object]{Object: &metav1.PartialObjectMetadata{}}:
		default:
		}
	}
}

// Wake queues a reconcile of every subject of every controller of the application that ctx carries.
func Wake(ctx context.Context) {
	scope.Get[*application](ctx, "operator.Wake").wake()
}

func (a *application) metricsRegistry() metrics.RegistererGatherer {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.metrics == nil {
		return metrics.Registry
	}

	return a.metrics
}

func (a *application) setMetrics(registry metrics.RegistererGatherer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.metrics = registry
	a.vecs = nil
}

func (a *application) vecSet() *vecSet {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.vecs == nil {
		a.vecs = &vecSet{vecs: map[any]any{}}
	}

	return a.vecs
}

func (a *application) scheme() *runtime.Scheme {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.kinds == nil {
		return newScheme()
	}

	return a.kinds.scheme
}

func (a *application) Clock() *scope.Clock { return a.clock }

func (a *application) HTTP() *httpclient.Client { return a.http }

func (a *application) getClient() client.Client {
	a.mu.RLock()
	defer a.mu.RUnlock()

	return a.client
}

func (a *application) setClient(c client.Client) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.client = c
}

func (a *application) executor() Executor {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.override != nil {
		return a.override
	}

	return a.exec
}

func (a *application) setExec(e Executor) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.exec = e
}

func (a *application) setExecOverride(e Executor) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.override = e
}

func (a *application) logReader() LogReader {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.logsFake != nil {
		return a.logsFake
	}

	return a.logs
}

func (a *application) setLogs(l LogReader) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logs = l
}

func (a *application) setLogsOverride(l LogReader) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logsFake = l
}

func (a *application) memberLogReader(member string) LogReader {
	a.mu.RLock()
	defer a.mu.RUnlock()

	return a.memberLogsFake[member]
}

func (a *application) setMemberLogsOverride(member string, l LogReader) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.memberLogsFake == nil {
		a.memberLogsFake = map[string]LogReader{}
	}
	a.memberLogsFake[member] = l
}

func (a *application) getServices() []any {
	a.mu.RLock()
	defer a.mu.RUnlock()

	return a.services
}

func (a *application) addServices(services ...any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.services = append(a.services, services...)
}

func (a *application) clone(httpClient *httpclient.Client) *application {
	a.bootMu.Lock()
	defer a.bootMu.Unlock()
	a.mu.RLock()
	defer a.mu.RUnlock()
	a.wakeMu.Lock()
	defer a.wakeMu.Unlock()

	return &application{
		clock:          a.clock,
		kinds:          a.kinds,
		metrics:        a.metrics,
		wakes:          slices.Clone(a.wakes),
		http:           httpClient,
		client:         a.client,
		services:       slices.Clone(a.services),
		exec:           a.exec,
		override:       a.override,
		logs:           a.logs,
		logsFake:       a.logsFake,
		memberLogsFake: maps.Clone(a.memberLogsFake),
		traces:         a.traces,
		tracing:        a.tracing,
		booted:         a.booted,
	}
}

// NewContext returns ctx carrying an application scope when it does not already carry one.
func NewContext(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}

	return withApplication(ctx)
}

// WithClient returns ctx carrying c for ClientFrom.
func WithClient(ctx context.Context, c client.Client) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}

	return context.WithValue(ctx, clientKey{}, c)
}

// ClientFrom returns the Kubernetes client carried by ctx, or nil when none is attached.
func ClientFrom(ctx context.Context) client.Client {
	if ctx == nil {
		return nil
	}
	if c, ok := ctx.Value(clientKey{}).(client.Client); ok && c != nil {
		return c
	}
	if app, ok := scope.Find[*application](ctx); ok {
		return app.getClient()
	}

	return nil
}

// WithHTTP returns ctx carrying an application scope whose HTTP client is httpClient.
func WithHTTP(ctx context.Context, httpClient *httpclient.Client) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if httpClient == nil {
		httpClient = httpclient.New(httpclient.Options{})
	}
	if prev, ok := scope.Find[*application](ctx); ok {
		return scope.With(ctx, prev.clone(httpClient))
	}

	return scope.With(ctx, &application{clock: &scope.Clock{}, http: httpClient, traces: newTraceStore(traceSubjects)})
}

func attachClient(ctx context.Context, c client.Client) {
	if app, ok := scope.Find[*application](ctx); ok {
		app.setClient(c)
	}
}

func attachExec(ctx context.Context, e Executor) {
	if app, ok := scope.Find[*application](ctx); ok {
		app.setExec(e)
	}
}

func attachLogs(ctx context.Context, l LogReader) {
	if app, ok := scope.Find[*application](ctx); ok {
		app.setLogs(l)
	}
}

func withApplication(ctx context.Context) context.Context {
	if _, ok := scope.Find[*application](ctx); ok {
		return ctx
	}

	return scope.With(ctx, &application{
		clock:          &scope.Clock{},
		http:           httpclient.New(httpclient.Options{}),
		memberLogsFake: map[string]LogReader{},
		traces:         newTraceStore(traceSubjects),
	})
}
