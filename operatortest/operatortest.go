package operatortest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/httpclient"
	"github.com/capstan-operator/capstan/internal/fake"
	"github.com/capstan-operator/capstan/internal/scope"
)

const defaultTimeout = 10 * time.Second

var (
	columnBars   = strings.NewReplacer("┆", "│")
	pollInterval = 50 * time.Millisecond

	dryRunPollInterval     = 100 * time.Millisecond
	admissionSettleTimeout = 5 * time.Second
)

// Option configures a Cluster made by New.
type Option interface {
	applyToCluster(testing.TB, *settings)
}

// ReconcileOption configures a Reconcile call.
type ReconcileOption interface {
	applyToReconcile(testing.TB, *settings)
}

// SharedOption configures both a Cluster made by New and a Reconcile call.
type SharedOption interface {
	Option
	ReconcileOption
}

type clusterOption func(testing.TB, *settings)

func (f clusterOption) applyToCluster(t testing.TB, s *settings) { f(t, s) }

type reconcileOption func(testing.TB, *settings)

func (f reconcileOption) applyToReconcile(t testing.TB, s *settings) { f(t, s) }

type sharedOption func(testing.TB, *settings)

func (f sharedOption) applyToCluster(t testing.TB, s *settings) { f(t, s) }

func (f sharedOption) applyToReconcile(t testing.TB, s *settings) { f(t, s) }

type settings struct {
	owned           []client.Object
	objects         []client.Object
	services        []any
	ctx             context.Context
	http            *httpclient.Client
	now             *time.Time
	timeout         time.Duration
	execs           []execAnswer
	logAnswers      []logAnswer
	memberLogAnswer map[string][]logAnswer
	pods            *kubelet
	memberPods      map[string]*kubelet
	memberObjects   map[string][]client.Object
	members         []string
	otherNamespace  bool
	indexes         []func(*operator.Request)
}

// Env sets environment variables for the test.
func Env(vars map[string]string) SharedOption {
	return sharedOption(func(t testing.TB, _ *settings) {
		for k, v := range vars {
			t.Setenv(k, v)
		}
	})
}

// Timeout sets how long an assertion polls before it fails the test.
func Timeout(d time.Duration) Option {
	return clusterOption(func(_ testing.TB, s *settings) { s.timeout = d })
}

// Cluster runs an operator's commands and controllers in process.
type Cluster struct {
	target
	opts    operator.Options
	timeout time.Duration
	appCtx  context.Context

	connectedMu sync.Mutex
	connected   map[string]bool
	pods        *kubelet
	metrics     *prometheus.Registry

	memberPods map[string]*kubelet

	memberNames []string
	hasOther    bool
	other       string
	members     map[string]*Member

	start    sync.Once
	bootedAt metav1.Time
	stopped  chan struct{}
	serveErr error

	misuseMu sync.Mutex
	misuses  []string
}

// New prepares a Cluster for the operator described by opts.
// The API server starts on the first call that needs it.
func New(t testing.TB, opts operator.Options, with ...Option) *Cluster {
	t.Helper()
	assertCopiesOfRegisteredResources(t, opts)
	assertCELRulesCompile(t, opts)
	s := &settings{timeout: defaultTimeout}
	for _, apply := range with {
		apply.applyToCluster(t, s)
	}
	registry := prometheus.NewRegistry()
	ctx, err := operator.Boot(operator.WithMetricsRegistry(operator.Local(appContext(t, s)), registry), opts)
	if err != nil {
		t.Fatalf("boot the operator: %v", err)
	}

	c := &Cluster{
		opts:    opts,
		timeout: s.timeout,
		pods:    s.pods,
		metrics: registry,

		memberPods: s.memberPods,

		memberNames: s.members,
		hasOther:    s.otherNamespace,
	}
	c.target = target{t: t, cluster: c}
	c.appCtx = operator.WithMemberConnected(operator.WithMisuseReporter(fake.WithTest(ctx, t), c.noteMisuse), c.noteConnected)

	return c
}

func (c *Cluster) noteConnected(member, secretVersion string) {
	c.connectedMu.Lock()
	defer c.connectedMu.Unlock()
	if c.connected == nil {
		c.connected = map[string]bool{}
	}
	c.connected[member+"@"+secretVersion] = true
}

func (c *Cluster) hasConnected(member, secretVersion string) bool {
	c.connectedMu.Lock()
	defer c.connectedMu.Unlock()

	return c.connected[member+"@"+secretVersion]
}

func (c *Cluster) noteMisuse(message string) {
	c.misuseMu.Lock()
	defer c.misuseMu.Unlock()
	if !slices.Contains(c.misuses, message) {
		c.misuses = append(c.misuses, message)
	}
}

func (c *Cluster) failOnMisuse() {
	c.misuseMu.Lock()
	defer c.misuseMu.Unlock()
	for _, message := range c.misuses {
		c.t.Errorf("%s", message)
	}
}

func appContext(t testing.TB, s *settings) context.Context {
	ctx := t.Context()
	if s.ctx != nil {
		ctx = s.ctx
	}
	if s.http != nil {
		ctx = operator.WithHTTP(ctx, s.http)
	} else {
		ctx = operator.NewContext(ctx)
	}
	if s.now != nil {
		scope.ClockOf(ctx, "operatortest.WithNow").StopAt(*s.now)
	}
	s.pods = newKubelet(s.execs, s.logAnswers)
	ctx = operator.WithExec(ctx, s.pods)
	ctx = operator.WithLogs(ctx, s.pods)
	s.memberPods = map[string]*kubelet{}
	for _, name := range s.members {
		s.memberPods[name] = newKubelet(nil, s.memberLogAnswer[name])
	}
	for name, answers := range s.memberLogAnswer {
		if s.memberPods[name] == nil {
			s.memberPods[name] = newKubelet(nil, answers)
		}
	}
	for name, pods := range s.memberPods {
		ctx = operator.WithMemberLogs(ctx, name, pods)
	}
	if len(s.services) > 0 {
		ctx = operator.WithServices(ctx, s.services...)
	}

	return ctx
}

// FreezeTime stops the operator's clock at the current time and returns that time.
// The API server keeps real time.
func (c *Cluster) FreezeTime() time.Time {
	clock := scope.ClockOf(c.appCtx, "operatortest.FreezeTime")
	now := clock.Now()
	clock.StopAt(now)

	return clock.Now()
}

// Travel moves the operator's clock forward by d, stopping it first when it runs, queues a reconcile of every subject and returns c.
func (c *Cluster) Travel(d time.Duration) *Cluster {
	clock := scope.ClockOf(c.appCtx, "operatortest.Travel")
	clock.StopAt(clock.Now().Add(d))
	operator.Wake(c.appCtx)

	return c
}

// TravelTo stops the operator's clock at at, queues a reconcile of every subject and returns c.
func (c *Cluster) TravelTo(at time.Time) *Cluster {
	scope.ClockOf(c.appCtx, "operatortest.TravelTo").StopAt(at)
	operator.Wake(c.appCtx)

	return c
}

// Output is what a command wrote and how it ended.
type Output struct {
	t      testing.TB
	Code   int
	Stdout string
	Stderr string
}

// AssertSuccess fails the test unless the command exited with status 0.
func (o *Output) AssertSuccess() *Output {
	o.t.Helper()
	if o.Code != 0 {
		o.t.Errorf("command exited with status %d, stderr: %s", o.Code, o.Stderr)
	}

	return o
}

// AssertRow fails the test unless a table row in stdout has key and value as its first two cells.
func (o *Output) AssertRow(key, value string) *Output {
	o.t.Helper()
	for line := range strings.SplitSeq(o.Stdout, "\n") {
		cells := strings.Split(columnBars.Replace(line), "│")
		if len(cells) >= 4 && strings.TrimSpace(cells[1]) == key && strings.TrimSpace(cells[2]) == value {
			return o
		}
	}
	o.t.Errorf("no table row %q = %q in stdout:\n%s", key, value, o.Stdout)

	return o
}

// Namespace returns the namespace that belongs to this test.
func (c *Cluster) Namespace() string {
	c.t.Helper()
	c.boot()

	return c.namespace
}

// Client returns the direct API client for the test cluster, booting the cluster if needed.
func (c *Cluster) Client() client.Client {
	c.t.Helper()
	c.boot()

	return c.client
}

// RESTConfig returns the connection settings of the test API server.
func (c *Cluster) RESTConfig() *rest.Config {
	c.t.Helper()
	c.boot()

	return rest.CopyConfig(c.config)
}

func (c *Cluster) boot() {
	c.t.Helper()
	c.start.Do(func() {
		env, err := sharedEnvironment()
		if err != nil {
			c.t.Fatalf("%v", err)
		}
		cfg := env.cfg
		c.config = cfg
		if err := env.installCRDs(c.opts); err != nil {
			c.t.Fatalf("install the CRDs: %v", err)
		}
		if c.client, err = client.New(cfg, client.Options{Scheme: c.opts.Scheme()}); err != nil {
			c.t.Fatalf("API client: %v", err)
		}

		ns := &corev1.Namespace{GenerateName: "test-"}
		if err := c.client.Create(c.t.Context(), ns); err != nil {
			c.t.Fatalf("create the test namespace: %v", err)
		}
		c.namespace = ns.Name
		c.bootedAt = ns.CreationTimestamp
		c.opts = c.opts.WithEnv(map[string]string{"WATCH_NAMESPACE": c.namespace, "POD_NAMESPACE": c.namespace})
		c.createExtraNamespaces()
		c.startMembers()

		serving := c.needsWebhookServer()
		serveCtx := c.appCtx
		if serving {
			webhookListener.Lock()
			c.t.Cleanup(webhookListener.Unlock)
			serveCtx = operator.WithWebhookListener(serveCtx, env.listener)
		}
		ctx, cancel := context.WithCancel(serveCtx)
		c.stopped = make(chan struct{})
		go func() {
			defer close(c.stopped)
			c.serveErr = operator.Serve(ctx, c.opts, cfg)
		}()
		c.waitReady()
		c.t.Cleanup(func() {
			cancel()
			<-c.stopped
			c.failOnMisuse()
			if c.serveErr != nil && !errors.Is(c.serveErr, context.Canceled) {
				c.t.Errorf("the controllers stopped with an error: %v", c.serveErr)
			}
			_ = c.client.Delete(context.WithoutCancel(ctx), ns)
		})
		if serving {
			c.installWebhooks(env)
		}
	})
}

func (c *Cluster) waitReady() {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for operator.ClientFrom(c.appCtx) == nil {
		select {
		case <-c.stopped:
			return
		case <-c.t.Context().Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *Cluster) eventually(what string, check func(ctx context.Context) (bool, string)) {
	c.t.Helper()
	deadline := time.Now().Add(c.timeout)
	var seen string
	for {
		ok, last := check(c.t.Context())
		if ok {
			return
		}
		seen = last
		select {
		case <-c.stopped:
			c.t.Fatalf("%s: the controllers stopped: %v", what, c.serveErr)
		case <-time.After(pollInterval):
		}
		if time.Now().After(deadline) {
			c.t.Fatalf("%s did not hold within %s, last seen: %s", what, c.timeout, seen)
		}
	}
}

// AssertCreateRejected fails the test unless the API server refuses to create the object with an error containing text.
func (c *Cluster) AssertCreateRejected(obj client.Object, text string) {
	c.t.Helper()
	c.boot()
	c.inTestNamespace(obj)
	c.waitForDryRunRejection(obj)
	c.assertRejected(fmt.Sprintf("create %T %s", obj, obj.GetName()), c.client.Create(c.t.Context(), obj), text)
}

func (c *Cluster) waitForDryRunRejection(obj client.Object) {
	deadline := time.Now().Add(admissionSettleTimeout)
	for time.Now().Before(deadline) {
		probe, ok := obj.DeepCopyObject().(client.Object)
		if !ok || c.client.Create(c.t.Context(), probe, client.DryRunAll) != nil {
			return
		}
		select {
		case <-c.stopped:
			return
		case <-time.After(dryRunPollInterval):
		}
	}
}

// AssertUpdateRejected fails the test unless the API server refuses to store the change to the object of kind T with an error containing text.
func (c *Cluster) AssertUpdateRejected[T any, PT interface {
	*T
	client.Object
}](name, text string, change func(*T)) {
	c.t.Helper()
	err := c.mutate[T, PT](name, change, writeObject)
	c.assertRejected(fmt.Sprintf("update %T %s", new(T), name), err, text)
}

func (c *Cluster) assertRejected(what string, err error, text string) {
	c.t.Helper()
	switch {
	case err == nil:
		c.t.Fatalf("%s was accepted, want a rejection containing %q", what, text)
	case !apierrors.IsInvalid(err) && !apierrors.IsForbidden(err) && !apierrors.IsBadRequest(err):
		c.t.Fatalf("%s failed, want a rejection by validation: %v", what, err)
	case !strings.Contains(err.Error(), text):
		c.t.Fatalf("%s was rejected with %q, want it to contain %q", what, err.Error(), text)
	}
}

// AssertReconciled fails the test unless the operator has handled the current generation of the object, polling until status.observedGeneration equals metadata.generation.
func (c *Cluster) AssertReconciled[T any, PT interface {
	*T
	client.Object
}](name string) {
	c.t.Helper()
	c.boot()
	c.eventually(fmt.Sprintf("%T %q to be reconciled", new(T), name), func(ctx context.Context) (bool, string) {
		obj := PT(new(T))
		if err := c.client.Get(ctx, c.keyOf(obj, name), obj); err != nil {
			return false, err.Error()
		}
		fields, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
		if err != nil {
			return false, err.Error()
		}
		observed, _, _ := unstructured.NestedInt64(fields, "status", "observedGeneration")

		return obj.GetGeneration() > 0 && observed == obj.GetGeneration(), fmt.Sprintf("generation %d, observed %d", obj.GetGeneration(), observed)
	})
}
