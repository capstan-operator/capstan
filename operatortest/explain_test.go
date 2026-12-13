package operatortest_test

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func readOf(t operator.Trace, kind, name string) *operator.TraceRead {
	for i, r := range t.Reads {
		if r.Kind == kind && r.Name == name {
			return &t.Reads[i]
		}
	}

	return nil
}

func TestATraceRecordsTheReadsTheAppliedObjectsAndHowReadyWasComputed(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		if _, err := r.Require[corev1.Secret]("creds"); err != nil {
			return operator.Fail(err)
		}
		r.Get[corev1.ConfigMap]("theme")

		return fixture.Reconcile(r, cache)
	}
	cluster := operatortest.New(t, operator.Options{
		Name:  "caches",
		Group: fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(handler).Owns[appsv1.StatefulSet]().Watches[corev1.Secret]().Reads[corev1.ConfigMap]()
		},
	})
	cluster.Create(secret("creds", "s3cret-token"))

	cluster.Create(cache(1))

	tr := cluster.Operator().AssertTrace[fixture.Cache]("sessions", "an applied StatefulSet", func(tr operator.Trace) bool {
		return len(tr.Applied) == 1 && tr.Ready != nil && tr.Ready.Reason == "Progressing"
	})
	found := cluster.Operator().Explain[fixture.Cache]("sessions")
	creds, theme := readOf(tr, "Secret", "creds"), readOf(tr, "ConfigMap", "theme")
	if creds == nil || !creds.Found || creds.Declared != "Watches" || creds.Via != "Require" {
		t.Errorf("creds read = %+v", creds)
	}
	if theme == nil || theme.Found || theme.Declared != "Reads" || theme.Via != "Get" {
		t.Errorf("theme read = %+v", theme)
	}
	applied := tr.Applied[0]
	if applied.Kind != "StatefulSet" || applied.Name != "sessions" || applied.Status != "InProgress" || applied.Message == "" || applied.Mode != "apply" {
		t.Errorf("applied = %+v", applied)
	}
	if tr.Ready.Source != operator.ReadySourceComputed || tr.Ready.Since == nil {
		t.Errorf("ready = %+v", tr.Ready)
	}
	if tr.Generation != 1 || tr.ObservedGeneration != 1 || tr.DurationMillis < 0 || tr.Started.IsZero() || tr.Error != "" || tr.Retries != 0 {
		t.Errorf("trace = %+v", tr)
	}
	if found.Subject.Kind != "Cache" || found.Subject.ReadyReason != "Progressing" {
		t.Errorf("subject = %+v", found.Subject)
	}
}

func TestATraceListsTheObjectsAnApplyPruned(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		var objs []client.Object
		for _, name := range []string{"a", "b"}[:cache.Spec.Replicas] {
			objs = append(objs, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name}})
		}

		return operator.Apply(objs...)
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Owns[corev1.ConfigMap]() })
	cluster.Create(cache(2))
	cluster.AssertExists[corev1.ConfigMap]("b")

	cluster.Update[fixture.Cache]("sessions", func(s *fixture.Cache) { s.Spec.Replicas = 1 })

	tr := cluster.Operator().AssertTrace[fixture.Cache]("sessions", "a pruned ConfigMap", func(tr operator.Trace) bool { return len(tr.Pruned) == 1 })
	pruned := tr.Pruned[0]
	if pruned.Kind != "ConfigMap" || pruned.Name != "b" || pruned.Mode != "deleted" || pruned.Reason == "" {
		t.Fatalf("pruned = %+v", pruned)
	}
}

func TestATraceKeepsTheErrorAndCountsTheRetries(t *testing.T) {
	handler := func(*operator.Request, *fixture.Cache) *operator.Result {
		return operator.Fail(errors.New("the database is gone"))
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })

	cluster.Create(cache(1))

	tr := cluster.Operator().AssertTrace[fixture.Cache]("sessions", "a second retry", func(tr operator.Trace) bool { return tr.Retries >= 2 })
	if tr.Error != "the database is gone" || tr.Next == nil || tr.Next.Cause != operator.NextError {
		t.Fatalf("trace = %+v", tr)
	}
}

func TestATraceTellsAnOverrideFromAComputedReadyAndNamesTheRequeue(t *testing.T) {
	cluster := caches(t)
	cluster.Create(cache(1, func(s *fixture.Cache) { s.Spec.Hold = true }))

	tr := cluster.Operator().AssertTrace[fixture.Cache]("sessions", "an override", func(tr operator.Trace) bool {
		return tr.Ready != nil && tr.Ready.Source == operator.ReadySourceOverride
	})

	ready := tr.Ready
	if ready.Reason != "OnHold" || ready.Computed == nil || ready.Computed.Reason != "Progressing" {
		t.Fatalf("ready = %+v", ready)
	}
}

func TestATraceNamesARequeueAfterAndItsDelay(t *testing.T) {
	handler := func(*operator.Request, *fixture.Cache) *operator.Result { return operator.RequeueAfter(time.Hour) }
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })

	cluster.Create(cache(1))

	found := cluster.Operator().Explain[fixture.Cache]("sessions")
	if next := found.Traces[0].Next; next == nil || next.Cause != operator.NextRequeueAfter || next.AfterMillis != time.Hour.Milliseconds() {
		t.Fatalf("next = %+v", next)
	}
}

func TestATraceNeverHoldsASecretValue(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		creds, err := r.Require[corev1.Secret]("creds")
		if err != nil {
			return operator.Fail(err)
		}
		token := string(creds.Data["token"])
		if cache.Spec.Hold {
			return operator.Fail(errors.New("login with " + token + " failed"))
		}

		return operator.Apply(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "copy"}, Data: creds.Data}).NotReady("LoginFailed", "login with %s failed", token)
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Reads[corev1.Secret]().Owns[corev1.Secret]() })
	cluster.Create(secret("creds", "s3cret-token"))

	cluster.Create(cache(1))
	failing := cluster.Operator().AssertTrace[fixture.Cache]("sessions", "the login message", func(tr operator.Trace) bool { return tr.Ready != nil && tr.Ready.Reason == "LoginFailed" })
	cluster.Update[fixture.Cache]("sessions", func(s *fixture.Cache) { s.Spec.Hold = true })
	erroring := cluster.Operator().AssertTrace[fixture.Cache]("sessions", "the login error", func(tr operator.Trace) bool { return tr.Error != "" })

	for _, trace := range []operator.Trace{failing, erroring} {
		raw, _ := json.Marshal(trace)
		if strings.Contains(string(raw), "s3cret-token") {
			t.Fatalf("the trace holds the secret: %s", raw)
		}
	}
	if failing.Ready.Message != "login with [redacted] failed" || erroring.Error != "login with [redacted] failed" {
		t.Fatalf("messages: %q, %q", failing.Ready.Message, erroring.Error)
	}
	if got := readOf(failing, "Secret", "creds"); got == nil || !got.Found {
		t.Fatalf("the read of the Secret has its name only: %+v", got)
	}
}

func TestATraceRecordsWhatEachMemberAppliedAndSaid(t *testing.T) {
	cluster := regionalCaches(t, true, "eu-1", "us-1")

	cluster.Create(regionalCache("eu-1,us-1", "hello"))

	tr := cluster.Operator().AssertTrace[fixture.Cache]("web", "applied objects in both members", func(tr operator.Trace) bool {
		return len(tr.Members) == 2 && tr.Ready != nil
	})
	var inEU []string
	for _, o := range tr.Applied {
		if o.Member == "eu-1" {
			inEU = append(inEU, o.Kind)
		}
		if o.Status == "" {
			t.Errorf("no status for %+v", o)
		}
	}
	if strings.Join(inEU, ",") != "ConfigMap,Deployment" {
		t.Errorf("applied in eu-1 = %v", inEU)
	}
	if tr.Members[0].Name != "eu-1" || tr.Members[0].Applied != 2 || tr.Members[1].Name != "us-1" || tr.Members[1].Applied != 1 {
		t.Errorf("members = %+v", tr.Members)
	}
}

func TestATraceRecordsTheObjectsSweptFromAMember(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1", "us-1")
	cluster.Create(regionalCache("eu-1,us-1", "hello"))
	cluster.Member("us-1").AssertExists[corev1.ConfigMap]("page")

	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Annotations["regions"] = "eu-1" })

	tr := cluster.Operator().AssertTrace[fixture.Cache]("web", "a swept ConfigMap", func(tr operator.Trace) bool { return len(tr.Pruned) == 1 })
	if swept := tr.Pruned[0]; swept.Member != "us-1" || swept.Kind != "ConfigMap" || swept.Name != "page" {
		t.Fatalf("swept = %+v", swept)
	}
}

func TestATraceNamesThePodsOfACall(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		set := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: cache.Name}, Spec: appsv1.StatefulSetSpec{Selector: &metav1.LabelSelector{MatchLabels: operator.Labels(cache)}}}
		_, err := r.PodsOf(set)
		if err != nil {
			return operator.Fail(err)
		}

		return operator.Apply()
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Reads[corev1.Pod]() })

	cluster.Create(cache(1))

	found := cluster.Operator().Explain[fixture.Cache]("sessions")
	if pods := found.Traces[0].Pods; len(pods) != 1 || pods[0].Workload != "StatefulSet" || pods[0].Name != "sessions" || pods[0].Count != 0 {
		t.Fatalf("pods = %+v", pods)
	}
}

func TestTheNewestTraceComesFirstAndOnlyFiveStay(t *testing.T) {
	cluster := caches(t)
	cluster.Create(cache(1))
	for i := int32(2); i < 10; i++ {
		cluster.Update[fixture.Cache]("sessions", func(s *fixture.Cache) { s.Spec.Replicas = i })
		cluster.Operator().AssertTrace[fixture.Cache]("sessions", "the new generation", func(tr operator.Trace) bool { return tr.Generation == int64(i) })
	}

	found := cluster.Operator().Explain[fixture.Cache]("sessions")

	if len(found.Traces) != 5 || found.Traces[0].Generation < found.Traces[4].Generation {
		t.Fatalf("traces = %d, newest generation %d, oldest %d", len(found.Traces), found.Traces[0].Generation, found.Traces[len(found.Traces)-1].Generation)
	}
}

func explainDir(t *testing.T, cluster *operatortest.Cluster) {
	t.Helper()
	server := httptest.NewServer(operator.ExplainHandler(cluster.Operator().Context()))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bin", "dev"), 0o755); err != nil {
		t.Fatal(err)
	}
	port := server.URL[strings.LastIndex(server.URL, ":")+1:]
	if err := os.WriteFile(filepath.Join(dir, "bin", "dev", "health"), []byte(port+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
}

func TestTheExplainCommandReadsTheLocalOperatorOfTheDevCommand(t *testing.T) {
	cluster := caches(t)
	cluster.Create(cache(1))
	cluster.Operator().Explain[fixture.Cache]("sessions")
	explainDir(t, cluster)

	out := cluster.Operator().Command("explain", "cache/sessions", "-n", cluster.Namespace())

	out.AssertSuccess()
	if !strings.HasPrefix(out.Stdout, "source: the local operator of the dev command, on localhost:") ||
		!strings.Contains(out.Stdout, "Cache "+cluster.Namespace()+"/sessions") || !strings.Contains(out.Stdout, "StatefulSet") || !strings.Contains(out.Stdout, "Applied") {
		t.Fatalf("stdout:\n%s", out.Stdout)
	}
}

func TestTheExplainCommandPrintsTheRawTraceAsJSON(t *testing.T) {
	cluster := caches(t)
	cluster.Create(cache(1))
	cluster.Operator().Explain[fixture.Cache]("sessions")
	explainDir(t, cluster)

	out := cluster.Operator().Command("explain", "caches.cache.example.com/sessions", "-n", cluster.Namespace(), "-o", "json")

	out.AssertSuccess()
	var got struct {
		Source string
		Traces []operator.Trace
	}
	if err := json.Unmarshal([]byte(out.Stdout), &got); err != nil || got.Source == "" || len(got.Traces) == 0 {
		t.Fatalf("err=%v stdout:\n%s", err, out.Stdout)
	}
}

func TestTheExplainCommandSaysWhenTheOperatorHasNoTraceForTheObject(t *testing.T) {
	cluster := caches(t)
	cluster.Create(cache(1))
	cluster.Operator().Explain[fixture.Cache]("sessions")
	explainDir(t, cluster)

	out := cluster.Operator().Command("explain", "cache/ghost", "-n", cluster.Namespace())

	if out.Code == 0 || !strings.Contains(out.Stderr, "no trace") {
		t.Fatalf("code=%d stderr=%q", out.Code, out.Stderr)
	}
}

func TestTheSubjectsEndpointListsTheObjectsWithTheirReadyReason(t *testing.T) {
	cluster := caches(t)
	cluster.Create(cache(1))
	cluster.Operator().AssertTrace[fixture.Cache]("sessions", "a Ready condition", func(tr operator.Trace) bool { return tr.Ready != nil })

	rec := httptest.NewRecorder()
	operator.ExplainHandler(cluster.Operator().Context()).ServeHTTP(rec, httptest.NewRequest("GET", "/debug/explain/subjects?kind=cache", nil))

	var list operator.SubjectList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Subjects) != 1 || list.Subjects[0].Name != "sessions" || list.Subjects[0].ReadyReason != "Progressing" {
		t.Fatalf("err=%v body=%s", err, rec.Body)
	}
}
