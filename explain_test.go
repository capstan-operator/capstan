package operator

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
)

func renderedText(err error) string {
	var out strings.Builder
	diag.Render(&out, err, false)

	return out.String()
}

type Lantern struct {
	Resource
	Spec   struct{} `json:"spec,omitempty"`
	Status Status   `json:"status,omitempty"`
}

func (l *Lantern) DeepCopyObject() runtime.Object { return Copy(l) }

func (Lantern) ShortNames() []string { return []string{"ln"} }

type Beacon struct {
	Resource
	Spec   struct{} `json:"spec,omitempty"`
	Status Status   `json:"status,omitempty"`
}

func (b *Beacon) DeepCopyObject() runtime.Object { return Copy(b) }

func lanternOptions() Options {
	gv := schema.GroupVersion{Group: "light.example.com", Version: "v1"}

	return Options{
		Name:      "lights",
		Resources: []Kind{KindOf(gv, &Lantern{}), KindOf(gv, &Beacon{})},
		Controllers: func(c *Router, _ *Config) {
			c.Reconcile(func(*Request, *Lantern) *Result { return nil })
			c.Reconcile(func(*Request, *Beacon) *Result { return nil })
		},
	}
}

func TestExplainArgumentsAcceptASlashOrASpace(t *testing.T) {
	for _, tc := range []struct {
		args       []string
		kind, name string
	}{
		{[]string{"lantern/porch"}, "lantern", "porch"},
		{[]string{"lantern", "porch"}, "lantern", "porch"},
		{[]string{"lantern"}, "lantern", ""},
		{nil, "", ""},
		{[]string{"lantern/porch", "-n", "yard"}, "lantern", "porch"},
		{[]string{"-n", "yard", "lantern/porch"}, "lantern", "porch"},
	} {
		got, err := parseExplainArgs(tc.args)
		if err != nil || got.kind != tc.kind || got.name != tc.name {
			t.Errorf("%v: kind=%q name=%q err=%v", tc.args, got.kind, got.name, err)
		}
	}
}

func TestExplainArgumentsReadTheNamespaceAndTheOutput(t *testing.T) {
	got, err := parseExplainArgs([]string{"lantern/porch", "--namespace=yard", "-o", "json"})

	if err != nil || got.namespace != "yard" || !got.namespaceGiven || !got.json {
		t.Fatalf("got %+v err=%v", got, err)
	}
}

func TestExplainArgumentsRejectWhatTheyCannotRead(t *testing.T) {
	for _, args := range [][]string{{"-o", "yaml"}, {"a", "b", "c"}, {"a/b", "c"}, {"/b"}, {"--nope"}} {
		_, err := parseExplainArgs(args)
		if err == nil || !strings.Contains(renderedText(err), "= help: usage: explain [<kind>[/<name>]] [flags]") {
			t.Errorf("%v accepted, err=%v", args, err)
		}
	}
}

func TestAKindAnswersToItsNameItsPluralItsShortNameAndItsQualifiedPlural(t *testing.T) {
	kinds, err := explainKindsOf(lanternOptions())
	if err != nil {
		t.Fatal(err)
	}

	for _, word := range []string{"Lantern", "lanterns", "LN", "lanterns.light.example.com", "Lantern.light.example.com"} {
		got, err := resolveKind(kinds, word, "explain")
		if err != nil || got.Kind != "Lantern" || !got.Namespaced {
			t.Errorf("%q: got %+v err=%v", word, got, err)
		}
	}
}

func TestAnUnknownKindNamesTheKindsOfTheOperator(t *testing.T) {
	kinds, _ := explainKindsOf(lanternOptions())

	_, err := resolveKind(kinds, "lamp", "explain")

	matchSnapshot(t, renderedText(err))
}

func TestTwoKindsWithTheSameNameAreAmbiguousUntilTheGroupIsGiven(t *testing.T) {
	kinds := []explainKind{{Kind: "Gate", Group: "a.io", Plural: "gates"}, {Kind: "Gate", Group: "b.io", Plural: "gates"}}

	_, err := resolveKind(kinds, "gate", "explain")
	got, resolved := resolveKind(kinds, "gates.b.io", "explain")

	if resolved != nil || got.Group != "b.io" {
		t.Fatalf("got=%+v resolved=%v", got, resolved)
	}
	matchSnapshot(t, renderedText(err))
}

func TestOnlyTheRegisteredSubjectsCanBeExplained(t *testing.T) {
	kinds, _ := explainKindsOf(lanternOptions())

	var names []string
	for _, k := range kinds {
		names = append(names, k.Kind)
	}

	if strings.Join(names, ",") != "Beacon,Lantern" {
		t.Fatalf("kinds = %v", names)
	}
}

func devSetup(t *testing.T, store *traceStore, elected bool) (clusterSetup, *httptest.Server) {
	t.Helper()
	h := &healthServer{part: servesDebug, store: store, elected: func() bool { return elected }, leader: func(context.Context) string { return "lights-b" }, now: time.Now}
	server := httptest.NewServer(h.handler())
	t.Cleanup(server.Close)
	dir := t.TempDir()
	u, _ := url.Parse(server.URL)
	if err := os.MkdirAll(filepath.Join(dir, "bin", "dev"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, devHealthFile), []byte(u.Port()+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	return clusterSetup{dir: dir, restCfg: func(clusterFlags) (*rest.Config, error) { t.Fatal("the cluster was used"); return nil, nil }}, server
}

func lanternTrace(ready, reason string) Trace {
	return Trace{
		Phase: PhaseReconcile, Started: time.Now().Add(-12 * time.Second), DurationMillis: 84, Generation: 7, ObservedGeneration: 7,
		Reads: []TraceRead{
			{Kind: "Secret", Namespace: "default", Name: "porch-tls", Found: true, Declared: "Watches", Via: "Get"},
			{Kind: "ConfigMap", Namespace: "default", Name: "theme", Declared: "Watches", Via: "Require"},
		},
		Applied: []TraceObject{{Kind: "Deployment", Namespace: "default", Name: "porch", Mode: "apply", Status: "InProgress", Message: "1/3 replicas available"}},
		Pruned:  []TraceObject{{Kind: "Service", Namespace: "default", Name: "porch-old", Mode: "deleted", Reason: "the handler did not list it"}},
		Ready:   &TraceReady{Status: ready, Reason: reason, Message: "Deployment porch is InProgress", Source: ReadySourceComputed},
		Next:    &TraceNext{AfterMillis: 30000, Cause: NextRequeueAfter},
	}
}

func lanternStore() *traceStore {
	store := newTraceStore(10)
	store.add(subjectKey{"light.example.com", "Lantern", "default", "porch"}, lanternTrace("False", "Progressing"))
	store.add(subjectKey{"light.example.com", "Lantern", "yard", "gate"}, lanternTrace("True", "Ready"))

	return store
}

func explainOutput(t *testing.T, setup clusterSetup, stdin string, args ...string) (string, error) {
	t.Helper()
	var stdout, stderr strings.Builder
	c := console.New(strings.NewReader(stdin), &stdout, &stderr)
	c.Args = args
	err := explain{lanternOptions()}.runWith(t.Context(), c, setup)

	return stdout.String(), err
}

func TestExplainPrintsTheSourceFirstThenTheLayout(t *testing.T) {
	setup, _ := devSetup(t, lanternStore(), true)

	out, err := explainOutput(t, setup, "", "lantern/porch", "-n", "default")

	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out, "\n")
	if !strings.HasPrefix(lines[0], "source: the local operator of the dev command, on localhost:") {
		t.Fatalf("first line = %q", lines[0])
	}
	for _, want := range []string{
		"Lantern default/porch", "Ready=False", "Progressing",
		"generation 7, observed 7", "took 84ms", "next in 30s (RequeueAfter)",
		"Read", "Secret", "default/porch-tls", "found", "(Watches)",
		"ConfigMap", "missing", "(Require, Watches: creating it runs this again)",
		"Applied", "InProgress", "1/3 replicas available",
		"Pruned", "default/porch-old", "deleted",
		"Ready\n", "computed by kstatus",
		"Errors", "none in the last 1 reconciles",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestExplainJSONNamesTheSourceAndKeepsTheTrace(t *testing.T) {
	setup, _ := devSetup(t, lanternStore(), true)

	out, err := explainOutput(t, setup, "", "ln/porch", "-n", "default", "-o", "json")

	if err != nil || !strings.HasPrefix(out, "{") || !strings.Contains(out, `"source": "the local operator of the dev command`) || !strings.Contains(out, `"generation": 7`) {
		t.Fatalf("err=%v out=\n%s", err, out)
	}
}

func TestExplainMenuAsksForTheKindThenTheObjectAndAnswersByNumber(t *testing.T) {
	setup, _ := devSetup(t, lanternStore(), true)

	out, err := explainOutput(t, setup, "2\n1\n")

	if err != nil || !strings.Contains(out, "Lantern default/porch") {
		t.Fatalf("err=%v out=\n%s", err, out)
	}
}

func TestExplainMenuListsTheObjectsOfTheKindWithTheirReadyReason(t *testing.T) {
	setup, _ := devSetup(t, lanternStore(), true)
	var stdout, stderr strings.Builder
	c := console.New(strings.NewReader("1\n"), &stdout, &stderr)
	c.Args = []string{"lantern"}

	err := explain{lanternOptions()}.runWith(t.Context(), c, setup)

	if err != nil || !strings.Contains(stderr.String(), "default/porch") || !strings.Contains(stderr.String(), "Ready=False Progressing") || !strings.Contains(stderr.String(), "yard/gate") {
		t.Fatalf("err=%v stderr=\n%s", err, stderr.String())
	}
}

func TestExplainWithoutATerminalNeedsItsArgumentsAndNeverAsks(t *testing.T) {
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = devNull.Close() }()
	for _, args := range [][]string{nil, {"lantern"}} {
		c := console.New(devNull, &strings.Builder{}, &strings.Builder{})
		c.Args = args

		err := explain{lanternOptions()}.runWith(t.Context(), c, clusterSetup{dir: t.TempDir()})

		matchSnapshot(t, renderedText(err))
	}
}

func TestExplainReadsTheDefaultNamespaceFromTheKubeconfig(t *testing.T) {
	file := filepath.Join(t.TempDir(), "kubeconfig")
	config := kubeconfigFixture(t)
	if err := os.WriteFile(file, config, 0o600); err != nil {
		t.Fatal(err)
	}

	got := defaultNamespace(clusterFlags{kubeconfig: file})
	none := defaultNamespace(clusterFlags{kubeconfig: filepath.Join(t.TempDir(), "missing")})

	if got != "yard" || none != "default" {
		t.Fatalf("got %q and %q", got, none)
	}
}

func TestExplainUsesTheKubeconfigOfTheDevCommandForTheDefaultNamespace(t *testing.T) {
	setup, _ := devSetup(t, lanternStore(), true)
	config := kubeconfigFixture(t)
	if err := os.WriteFile(filepath.Join(setup.dir, "bin", "dev", "kubeconfig"), config, 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := explainOutput(t, setup, "", "lantern/gate")

	if err != nil || !strings.Contains(out, "Lantern yard/gate") {
		t.Fatalf("err=%v out=\n%s", err, out)
	}
}

func TestExplainFallsBackToTheClusterWhenNoDevOperatorRuns(t *testing.T) {
	asked := false
	setup := clusterSetup{dir: t.TempDir(), restCfg: func(clusterFlags) (*rest.Config, error) {
		asked = true

		return nil, os.ErrInvalid
	}}

	_, err := explainOutput(t, setup, "", "lantern/porch")

	if !asked || err == nil || !strings.Contains(err.Error(), "no local operator from the dev command") {
		t.Fatalf("asked=%v err=%v", asked, err)
	}
}

func TestExplainSaysAStaleDevFileIsIgnoredAndTriesTheCluster(t *testing.T) {
	setup, server := devSetup(t, lanternStore(), true)
	server.Close()
	asked := false
	setup.restCfg = func(clusterFlags) (*rest.Config, error) { asked = true; return nil, os.ErrInvalid }
	var stdout, stderr strings.Builder
	c := console.New(strings.NewReader(""), &stdout, &stderr)
	c.Args = []string{"lantern/porch"}

	err := explain{lanternOptions()}.runWith(t.Context(), c, setup)

	if !asked || err == nil || !strings.Contains(stderr.String(), "nothing answers on localhost:") {
		t.Fatalf("asked=%v err=%v stderr=%q", asked, err, stderr.String())
	}
}

func TestANonLeaderAnswersThatItIsNotTheLeaderAndNamesTheLeader(t *testing.T) {
	setup, _ := devSetup(t, lanternStore(), false)

	_, err := explainOutput(t, setup, "", "lantern/porch", "-n", "default")

	if err == nil || !strings.Contains(err.Error(), "not the leader, the leader is lights-b") {
		t.Fatalf("err = %v", err)
	}
}

func TestANonLeaderWithAnUnknownLeaderSaysSo(t *testing.T) {
	h := &healthServer{store: newTraceStore(1), elected: func() bool { return false }, leader: func(context.Context) string { return "" }, now: time.Now}
	rec := httptest.NewRecorder()

	h.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, subjectsPath, nil))

	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"error":"not the leader"`) || strings.Contains(rec.Body.String(), `"leader"`) {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body)
	}
}

func TestTheExplainEndpointsAreReadOnly(t *testing.T) {
	h := &healthServer{store: newTraceStore(1), elected: func() bool { return true }, now: time.Now}

	for _, method := range []string{http.MethodPost, http.MethodDelete, http.MethodPut} {
		rec := httptest.NewRecorder()
		h.handler().ServeHTTP(rec, httptest.NewRequest(method, explainPath+"?kind=Lantern&name=a", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s answered %d", method, rec.Code)
		}
	}
}

func TestTheHealthServerStillServesTheProbes(t *testing.T) {
	h := &healthServer{store: newTraceStore(1), elected: func() bool { return false }, now: time.Now}

	for _, path := range []string{"/healthz", "/readyz", "/healthz/healthz"} {
		rec := httptest.NewRecorder()
		h.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s answered %d", path, rec.Code)
		}
	}
}

func TestAnExplainRequestNeedsAKindAndAName(t *testing.T) {
	h := &healthServer{store: newTraceStore(1), elected: func() bool { return true }, now: time.Now}
	rec := httptest.NewRecorder()

	h.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, explainPath+"?kind=Lantern", nil))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code = %d", rec.Code)
	}
}

func TestTheLeaderIsNamedByTheHolderOfTheLease(t *testing.T) {
	holder := "lights-6f7c9_0a4b6c1e-5d7a"
	lease := &coordinationv1.Lease{Name: "lights", Namespace: "ops", Spec: coordinationv1.LeaseSpec{HolderIdentity: &holder}}
	reader := ctrlfake.NewClientBuilder().WithScheme(Options{}.Scheme()).WithObjects(lease).Build()

	named := leaderOf(reader, "ops", "lights")(t.Context())
	missing := leaderOf(reader, "ops", "other")(t.Context())

	if named != "lights-6f7c9" || missing != "" {
		t.Fatalf("named=%q missing=%q", named, missing)
	}
}

func readyPod(name string) *corev1.Pod {
	return &corev1.Pod{
		Name: name, Namespace: "ops", Labels: map[string]string{"app.kubernetes.io/name": "lights"},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
	}
}

func TestTheLeaderPodIsTheHolderOfTheLease(t *testing.T) {
	holder := "lights-b_1234"
	lease := &coordinationv1.Lease{Name: "lights", Namespace: "ops", Spec: coordinationv1.LeaseSpec{HolderIdentity: &holder}}
	kube := fake.NewClientset(lease, readyPod("lights-a"), readyPod("lights-b"))

	pod, err := leaderPod(t.Context(), kube, clusterTarget{namespace: "ops", lease: "lights", app: "lights"})

	if err != nil || pod != "lights-b" {
		t.Fatalf("pod=%q err=%v", pod, err)
	}
}

func TestWithoutALeaseTheFirstReadyPodByNameIsAsked(t *testing.T) {
	notReady := readyPod("lights-0")
	notReady.Status.Conditions[0].Status = corev1.ConditionFalse
	kube := fake.NewClientset(notReady, readyPod("lights-c"), readyPod("lights-b"))

	pod, err := leaderPod(t.Context(), kube, clusterTarget{namespace: "ops", lease: "lights", app: "lights"})

	if err != nil || pod != "lights-b" {
		t.Fatalf("pod=%q err=%v", pod, err)
	}
}

func TestTheGivenPodWinsOverTheLease(t *testing.T) {
	pod, err := leaderPod(t.Context(), fake.NewClientset(), clusterTarget{namespace: "ops", lease: "lights", app: "lights", pod: "lights-z"})

	if err != nil || pod != "lights-z" {
		t.Fatalf("pod=%q err=%v", pod, err)
	}
}

func TestAnAnswerFromANonLeaderMovesTheForwardToTheNamedLeader(t *testing.T) {
	leader := &healthServer{store: lanternStore(), elected: func() bool { return true }, now: time.Now}
	leaderServer := httptest.NewServer(leader.handler())
	defer leaderServer.Close()
	follower := &healthServer{store: newTraceStore(1), elected: func() bool { return false }, leader: func(context.Context) string { return "lights-b" }, now: time.Now}
	followerServer := httptest.NewServer(follower.handler())
	defer followerServer.Close()
	ports := map[string]string{"lights-a": followerServer.URL, "lights-b": leaderServer.URL}
	var asked []string
	source := &clusterSource{target: clusterTarget{namespace: "ops"}}
	source.forward = func(_ context.Context, pod string) (*forwardedPort, error) {
		asked = append(asked, pod)
		u, _ := url.Parse(ports[pod])
		port, _ := strconv.Atoi(u.Port())

		return &forwardedPort{port: port, stop: func() {}}, nil
	}
	if err := source.connect(t.Context(), "lights-a"); err != nil {
		t.Fatal(err)
	}
	kinds, _ := explainKindsOf(lanternOptions())

	got, err := source.Explain(t.Context(), kinds[1], "default", "porch")

	if err != nil || got.Subject.Name != "porch" || strings.Join(asked, ",") != "lights-a,lights-b" || !strings.Contains(source.Describe(), "ops/lights-b") {
		t.Fatalf("err=%v got=%+v asked=%v describe=%s", err, got.Subject, asked, source.Describe())
	}
}

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()

	return l.Addr().(*net.TCPAddr).Port
}

func nonLoopbackIP(t *testing.T) string {
	t.Helper()
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.To4() != nil && !ipnet.IP.IsLoopback() {
			return ipnet.IP.String()
		}
	}
	t.Skip("no interface besides the loopback")

	return ""
}

func TestTheDebugListenerAnswersOnTheLoopbackOnly(t *testing.T) {
	port := freeLoopbackPort(t)
	h := &healthServer{addr: loopbackAddr(port), part: servesDebug, store: lanternStore(), elected: func() bool { return true }, now: time.Now}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { _ = h.Start(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	want := "127.0.0.1:" + strconv.Itoa(port)
	var conn net.Conn
	var err error
	for range 100 {
		if conn, err = net.DialTimeout("tcp", want, time.Second); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("the loopback does not answer: %v", err)
	}
	_ = conn.Close()

	other, err := net.DialTimeout("tcp", net.JoinHostPort(nonLoopbackIP(t), strconv.Itoa(port)), time.Second)

	if err == nil {
		_ = other.Close()
		t.Fatal("the debug listener answers on a non-loopback address")
	}
}

func TestTheDebugPortServesNoProbeAndTheHealthPortServesNoTrace(t *testing.T) {
	debug := &healthServer{part: servesDebug, store: lanternStore(), elected: func() bool { return true }, now: time.Now}
	health := &healthServer{part: servesProbes, store: newTraceStore(1), elected: func() bool { return true }, now: time.Now}

	for _, tc := range []struct {
		server *healthServer
		path   string
		want   int
	}{
		{debug, "/healthz", http.StatusNotFound},
		{debug, explainPath + "?kind=Lantern&namespace=default&name=porch", http.StatusOK},
		{health, explainPath + "?kind=Lantern&namespace=default&name=porch", http.StatusNotFound},
		{health, subjectsPath, http.StatusNotFound},
		{health, "/healthz", http.StatusOK},
	} {
		rec := httptest.NewRecorder()
		tc.server.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.want {
			t.Errorf("%d for %s, want %d", rec.Code, tc.path, tc.want)
		}
	}
}

func TestTheDebugPortIsFixedInAClusterAndOffInALocalRun(t *testing.T) {
	cluster := servedPorts(t.Context()).debug
	local := servedPorts(Local(t.Context())).debug
	ctx, err := runContext(t.Context(), []string{"--debug-port=9200"})

	if cluster != 8082 || local != 0 || err != nil || servedPorts(ctx).debug != 9200 {
		t.Fatalf("cluster=%d local=%d given=%d err=%v", cluster, local, servedPorts(ctx).debug, err)
	}
}

func TestExplainAcceptsTheDebugPortAndTheNamespaceInEveryDocumentedForm(t *testing.T) {
	for _, tc := range []struct {
		args      []string
		debugPort int
		namespace string
	}{
		{[]string{"--debug-port=9000"}, 9000, ""},
		{[]string{"--debug-port", "9000"}, 9000, ""},
		{[]string{"-n", "ns"}, debugPort, "ns"},
		{[]string{"-n=ns"}, debugPort, "ns"},
		{[]string{"--namespace", "ns", "lantern/porch"}, debugPort, "ns"},
	} {
		got, err := parseExplainArgs(tc.args)

		if err != nil || got.debugPort != tc.debugPort || got.namespace != tc.namespace || !got.namespaceGiven == (tc.namespace != "") {
			t.Errorf("%v: got %+v err=%v", tc.args, got, err)
		}
	}
}

func TestExplainWithADebugPortReachesAStandaloneLocalOperatorWithoutTheDevFile(t *testing.T) {
	_, server := devSetup(t, lanternStore(), true)
	u, _ := url.Parse(server.URL)
	setup := clusterSetup{dir: t.TempDir(), restCfg: func(clusterFlags) (*rest.Config, error) { t.Fatal("the cluster was used"); return nil, nil }}

	out, err := explainOutput(t, setup, "", "lantern/porch", "-n", "default", "--debug-port="+u.Port())

	if err != nil || !strings.HasPrefix(out, "source: the local operator of `run --local`, on localhost:"+u.Port()) || !strings.Contains(out, "Lantern default/porch") {
		t.Fatalf("err=%v out=%s", err, out)
	}
}

func TestExplainWithADebugPortNothingListensOnFallsBackToTheCluster(t *testing.T) {
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(free.Addr().(*net.TCPAddr).Port)
	_ = free.Close()
	asked := false
	setup := clusterSetup{dir: t.TempDir(), restCfg: func(clusterFlags) (*rest.Config, error) { asked = true; return nil, errors.New("no kubeconfig") }}

	_, err = explainOutput(t, setup, "", "lantern/porch", "--debug-port="+port)

	if !asked || err == nil {
		t.Fatalf("asked=%v err=%v", asked, err)
	}
}

func kubeconfigFixture(t *testing.T) []byte {
	t.Helper()
	config, err := os.ReadFile(filepath.Join("testdata", "kubeconfig.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return config
}

func TestAServerThatAnswersHealthzWithAnErrorIsNotTakenForTheOperator(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	number, _ := strconv.Atoi(port)

	_, err := probeLocalSource(t.Context(), number, "local")

	if err == nil || !strings.Contains(err.Error(), "not the operator") {
		t.Fatalf("got %v", err)
	}
}

func TestExplainOfAKindTwoGroupsShareAsksForTheGroupInsteadOfPickingOne(t *testing.T) {
	store := newTraceStore(10)
	store.add(subjectKey{"a.example.com", "Lantern", "default", "porch"}, lanternTrace("True", "Ready"))
	store.add(subjectKey{"b.example.com", "Lantern", "default", "porch"}, lanternTrace("True", "Ready"))
	h := &healthServer{store: store, elected: func() bool { return true }, now: time.Now}

	for range 20 {
		rec := httptest.NewRecorder()
		h.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, explainPath+"?kind=Lantern&namespace=default&name=porch", nil))

		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "a.example.com, b.example.com") {
			t.Fatalf("code=%d body=%s", rec.Code, rec.Body)
		}
	}

	rec := httptest.NewRecorder()
	h.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, explainPath+"?kind=Lantern&group=b.example.com&namespace=default&name=porch", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("with the group: code=%d body=%s", rec.Code, rec.Body)
	}
}

func TestABuiltInClusterScopedSubjectIsNotNamespaced(t *testing.T) {
	opts := Options{Name: "nodes", Controllers: func(c *Router, _ *Config) {
		c.Reconcile(func(*Request, *corev1.Node) *Result { return nil })
	}}

	kinds, err := explainKindsOf(opts)

	if err != nil || len(kinds) != 1 || kinds[0].Namespaced {
		t.Fatalf("kinds=%+v err=%v", kinds, err)
	}
}

func TestExplainWithAClusterFlagSkipsTheRunningDevOperator(t *testing.T) {
	for _, flag := range []string{"--context=staging", "--kubeconfig=/nowhere", "--pod=lights-a", "--operator-namespace=ops"} {
		setup, _ := devSetup(t, lanternStore(), true)
		asked := false
		setup.restCfg = func(clusterFlags) (*rest.Config, error) { asked = true; return nil, errors.New("no kubeconfig") }

		out, err := explainOutput(t, setup, "", "lantern/porch", flag)

		if !asked || err == nil || strings.Contains(out, "the local operator") {
			t.Errorf("%s: asked=%v err=%v out=%q", flag, asked, err, out)
		}
	}
}
