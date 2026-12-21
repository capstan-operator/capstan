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
	eventsv1 "k8s.io/api/events/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/retry"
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
)

// Option configures a Cluster or a Reconcile call.
type Option func(testing.TB, *settings)

type settings struct {
	owned           []client.Object
	objects         []client.Object
	services        []any
	ctx             context.Context
	http            *httpclient.Client
	now             *time.Time
	timeout         time.Duration
	execs           []execAnswer
	exec            *execFake
	logAnswers      []logAnswer
	logs            *logsFake
	memberLogs      map[string]*logsFake
	memberLogAnswer map[string][]logAnswer
	memberObjects   map[string][]client.Object
	members         []string
	otherNamespace  bool
	indexes         []func(*operator.Request)
}

// Env sets environment variables for the test.
func Env(vars map[string]string) Option {
	return func(t testing.TB, _ *settings) {
		for k, v := range vars {
			t.Setenv(k, v)
		}
	}
}

// Timeout sets how long an assertion polls before it fails the test.
func Timeout(d time.Duration) Option {
	return func(_ testing.TB, s *settings) { s.timeout = d }
}

// Cluster runs an operator's commands and controllers in process.
type Cluster struct {
	t       testing.TB
	opts    operator.Options
	timeout time.Duration
	appCtx  context.Context

	connectedMu sync.Mutex
	connected   map[string]bool
	exec        *execFake
	logs        *logsFake
	metrics     *prometheus.Registry

	memberLogs map[string]*logsFake

	memberNames []string
	hasOther    bool
	other       string
	members     map[string]*Member

	start     sync.Once
	namespace string
	bootedAt  metav1.Time
	client    client.Client
	config    *rest.Config
	stopped   chan struct{}
	serveErr  error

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
		apply(t, s)
	}
	registry := prometheus.NewRegistry()
	ctx, err := operator.Boot(operator.WithMetricsRegistry(operator.Local(appContext(t, s)), registry), opts)
	if err != nil {
		t.Fatalf("boot the operator: %v", err)
	}

	c := &Cluster{
		t:       t,
		opts:    opts,
		timeout: s.timeout,
		exec:    s.exec,
		logs:    s.logs,
		metrics: registry,

		memberLogs: s.memberLogs,

		memberNames: s.members,
		hasOther:    s.otherNamespace,
	}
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
	s.exec = fakeExecOf(s.execs)
	ctx = operator.WithExec(ctx, s.exec)
	s.logs = fakeLogsOf(s.logAnswers)
	ctx = operator.WithLogs(ctx, s.logs)
	s.memberLogs = map[string]*logsFake{}
	for _, name := range s.members {
		s.memberLogs[name] = fakeLogsOf(s.memberLogAnswer[name])
	}
	for name, answers := range s.memberLogAnswer {
		if s.memberLogs[name] == nil {
			s.memberLogs[name] = fakeLogsOf(answers)
		}
	}
	for name, fake := range s.memberLogs {
		ctx = operator.WithMemberLogs(ctx, name, fake)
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

// Travel moves the operator's clock forward by d, stopping it first when it runs, and queues a reconcile of every subject.
func (c *Cluster) Travel(d time.Duration) {
	clock := scope.ClockOf(c.appCtx, "operatortest.Travel")
	clock.StopAt(clock.Now().Add(d))
	operator.Wake(c.appCtx)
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

func (c *Cluster) namespaced(obj client.Object) bool {
	c.t.Helper()
	namespaced, err := c.client.IsObjectNamespaced(obj)
	if err != nil {
		c.t.Fatalf("scope of %T: %v", obj, err)
	}

	return namespaced
}

func (c *Cluster) inTestNamespace(obj client.Object) {
	if obj.GetNamespace() == "" && c.namespaced(obj) {
		obj.SetNamespace(c.namespace)
	}
}

func (c *Cluster) keyOf(obj client.Object, name string) client.ObjectKey {
	if !c.namespaced(obj) {
		return client.ObjectKey{Name: name}
	}

	return client.ObjectKey{Namespace: c.namespace, Name: name}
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

// Create stores the object. A namespaced object with no namespace goes to the test namespace.
// A cluster-scoped object is deleted when the test ends.
func (c *Cluster) Create(obj client.Object) {
	c.t.Helper()
	c.boot()
	c.inTestNamespace(obj)
	if err := c.client.Create(c.t.Context(), obj); err != nil {
		c.t.Fatalf("create %T %s: %v", obj, obj.GetName(), err)
	}
	if !c.namespaced(obj) {
		c.t.Cleanup(func() { _ = c.client.Delete(context.WithoutCancel(c.t.Context()), obj) })
	}
}

// AssertCreateRejected fails the test unless the API server refuses to create the object with an error containing text.
func (c *Cluster) AssertCreateRejected(obj client.Object, text string) {
	c.t.Helper()
	c.boot()
	c.inTestNamespace(obj)
	c.assertRejected(fmt.Sprintf("create %T %s", obj, obj.GetName()), c.client.Create(c.t.Context(), obj), text)
}

// AssertUpdateRejected fails the test unless the API server refuses to store the change to the object of kind T with an error containing text.
func (c *Cluster) AssertUpdateRejected[T any, PT interface {
	*T
	client.Object
}](name, text string, change func(*T)) {
	c.t.Helper()
	c.Get[T, PT](name)
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		obj := PT(new(T))
		if err := c.client.Get(c.t.Context(), c.keyOf(obj, name), obj); err != nil {
			return err
		}
		change((*T)(obj))

		return c.client.Update(c.t.Context(), obj)
	})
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

// AssertExists fails the test unless an object of kind T with that name exists in the test namespace.
func (c *Cluster) AssertExists[T any, PT interface {
	*T
	client.Object
}](name string) {
	c.t.Helper()
	c.Get[T, PT](name)
}

// Get returns the object of kind T with that name once it exists, and fails the test when it does not appear.
func (c *Cluster) Get[T any, PT interface {
	*T
	client.Object
}](name string) *T {
	c.t.Helper()
	c.boot()
	obj := PT(new(T))
	c.eventually(fmt.Sprintf("%T %q to exist", obj, name), func(ctx context.Context) (bool, string) {
		err := c.client.Get(ctx, c.keyOf(obj, name), obj)

		return err == nil, fmt.Sprint(err)
	})

	return (*T)(obj)
}

// GetIn returns the object of kind T with that name in that namespace once it exists, and fails the test when it does not appear.
func (c *Cluster) GetIn[T any, PT interface {
	*T
	client.Object
}](namespace, name string) *T {
	c.t.Helper()
	c.boot()
	obj := PT(new(T))
	c.eventually(fmt.Sprintf("%T %s/%s to exist", obj, namespace, name), func(ctx context.Context) (bool, string) {
		err := c.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)

		return err == nil, fmt.Sprint(err)
	})

	return (*T)(obj)
}

// Delete removes the object of kind T with that name from the cluster.
func (c *Cluster) Delete[T any, PT interface {
	*T
	client.Object
}](name string, with ...DeleteOption) {
	c.t.Helper()
	if err := c.deleteWith(PT(new(T)), name, with); err != nil {
		c.t.Fatalf("delete %T %s: %v", new(T), name, err)
	}
}

// AssertMissing fails the test unless the object of kind T with that name is absent, polling until it is.
func (c *Cluster) AssertMissing[T any, PT interface {
	*T
	client.Object
}](name string) {
	c.t.Helper()
	c.boot()
	c.AssertMissingIn[T, PT](c.keyOf(PT(new(T)), name).Namespace, name)
}

// AssertMissingIn fails the test unless the object of kind T with that name is absent from that namespace, polling until it is.
func (c *Cluster) AssertMissingIn[T any, PT interface {
	*T
	client.Object
}](namespace, name string) {
	c.t.Helper()
	c.boot()
	c.eventually(fmt.Sprintf("%T %s/%s to be absent", new(T), namespace, name), func(ctx context.Context) (bool, string) {
		err := c.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, PT(new(T)))

		return apierrors.IsNotFound(err), fmt.Sprint(err)
	})
}

// AssertThat fails the test unless check holds for the object of kind T, polling until it does.
func (c *Cluster) AssertThat[T any, PT interface {
	*T
	client.Object
}](name, what string, check func(*T) bool) {
	c.t.Helper()
	c.boot()
	c.eventually(fmt.Sprintf("%T %q to have %s", new(T), name, what), func(ctx context.Context) (bool, string) {
		obj := PT(new(T))
		if err := c.client.Get(ctx, c.keyOf(obj, name), obj); err != nil {
			return false, err.Error()
		}

		return check((*T)(obj)), fmt.Sprintf("%+v", obj)
	})
}

// Update reads the object of kind T, applies change and writes it back, retrying on conflict.
func (c *Cluster) Update[T any, PT interface {
	*T
	client.Object
}](name string, change func(*T)) {
	c.t.Helper()
	c.Get[T, PT](name)
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		obj := PT(new(T))
		if err := c.client.Get(c.t.Context(), c.keyOf(obj, name), obj); err != nil {
			return err
		}
		change((*T)(obj))

		return c.client.Update(c.t.Context(), obj)
	})
	if err != nil {
		c.t.Fatalf("update %T %s: %v", new(T), name, err)
	}
}

// UpdateStatus reads the object of kind T, applies change and writes its status back, retrying on conflict.
func (c *Cluster) UpdateStatus[T any, PT interface {
	*T
	client.Object
}](name string, change func(*T)) {
	c.t.Helper()
	c.Get[T, PT](name)
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		obj := PT(new(T))
		if err := c.client.Get(c.t.Context(), c.keyOf(obj, name), obj); err != nil {
			return err
		}
		change((*T)(obj))

		return c.client.Status().Update(c.t.Context(), obj)
	})
	if err != nil {
		c.t.Fatalf("update the status of %T %s: %v", new(T), name, err)
	}
}

// AssertCondition fails the test unless the object has the condition with that status and, when reasons are given, one of them.
func (c *Cluster) AssertCondition[T any, PT interface {
	*T
	client.Object
}](name, conditionType string, status metav1.ConditionStatus, reasons ...string) {
	c.t.Helper()
	c.boot()
	want := fmt.Sprintf("%T %q to have condition %s=%s", new(T), name, conditionType, status)
	if len(reasons) > 0 {
		want += " with reason " + strings.Join(reasons, " or ")
	}

	c.eventually(want, func(ctx context.Context) (bool, string) {
		obj := PT(new(T))
		if err := c.client.Get(ctx, c.keyOf(obj, name), obj); err != nil {
			return false, err.Error()
		}
		conditions := operator.ConditionsOf(obj)
		if conditions == nil {
			return false, "the object has no Status.Conditions"
		}
		found := findCondition(*conditions, conditionType)
		if found == nil {
			return false, fmt.Sprintf("conditions %s", describe(*conditions))
		}
		ok := found.Status == status && (len(reasons) == 0 || slices.Contains(reasons, found.Reason))

		return ok, fmt.Sprintf("%s=%s reason %s message %q", found.Type, found.Status, found.Reason, found.Message)
	})
}

// AssertReady fails the test unless the object has its Ready condition True with that reason, polling until it does.
func (c *Cluster) AssertReady[T any, PT interface {
	*T
	client.Object
}](name, reason string) {
	c.t.Helper()
	c.AssertCondition[T, PT](name, "Ready", metav1.ConditionTrue, reason)
}

// AssertNotReady fails the test unless the object has its Ready condition False with that reason, polling until it does.
func (c *Cluster) AssertNotReady[T any, PT interface {
	*T
	client.Object
}](name, reason string) {
	c.t.Helper()
	c.AssertCondition[T, PT](name, "Ready", metav1.ConditionFalse, reason)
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

// AssertEvent fails the test unless an event of that type and reason was recorded for name, polling until it appears.
func (c *Cluster) AssertEvent(name string, kind operator.EventType, reason string) {
	c.t.Helper()
	c.boot()
	want := fmt.Sprintf("event %s/%s for %q", kind, reason, name)
	c.eventually(want, func(ctx context.Context) (bool, string) {
		events, err := c.eventsAbout(ctx)
		if err != nil {
			return false, err.Error()
		}
		var seen []string
		for _, ev := range events {
			if ev.Regarding.Name == name && ev.Type == string(kind) && ev.Reason == reason {
				return true, ""
			}
			seen = append(seen, fmt.Sprintf("%s %s/%s", ev.Regarding.Name, ev.Type, ev.Reason))
		}
		if len(seen) == 0 {
			return false, "no events"
		}

		return false, strings.Join(seen, ", ")
	})
}

func findCondition(conditions []metav1.Condition, conditionType string) *metav1.Condition {
	for i := range conditions {
		if conditions[i].Type == conditionType {
			return &conditions[i]
		}
	}

	return nil
}

func describe(conditions []metav1.Condition) string {
	if len(conditions) == 0 {
		return "none"
	}
	parts := make([]string, len(conditions))
	for i, c := range conditions {
		parts[i] = c.Type + "=" + string(c.Status)
	}

	return strings.Join(parts, ", ")
}

func (c *Cluster) eventsAbout(ctx context.Context) ([]eventsv1.Event, error) {
	var events []eventsv1.Event
	for _, namespace := range []string{c.namespace, metav1.NamespaceDefault} {
		var list eventsv1.EventList
		if err := c.client.List(ctx, &list, client.InNamespace(namespace)); err != nil {
			return nil, err
		}
		for _, ev := range list.Items {
			if namespace == c.namespace || !ev.CreationTimestamp.Before(&c.bootedAt) {
				events = append(events, ev)
			}
		}
	}

	return events, nil
}
