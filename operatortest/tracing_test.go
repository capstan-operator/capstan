package operatortest_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/httpclient"
	"github.com/capstan-operator/capstan/httpclienttest"
	"github.com/capstan-operator/capstan/internal/telemetry"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
	"github.com/capstan-operator/capstan/tracing"
)

func tracedCaches(t *testing.T, reconcile func(*operator.Request, *fixture.Cache) *operator.Result, with ...operatortest.Option) (*operatortest.Cluster, *tracetest.InMemoryExporter) {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)).Tracer("test")
	with = append(with, operatortest.WithContext(telemetry.WithTracer(t.Context(), tracer)))

	return operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(reconcile).Owns[appsv1.StatefulSet]()
		},
	}, with...), exporter
}

func awaitSpans(t *testing.T, exporter *tracetest.InMemoryExporter, what string, done func(tracetest.SpanStubs) bool) tracetest.SpanStubs {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if spans := exporter.GetSpans(); done(spans) {
			return spans
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s, spans: %v", what, spanTree(exporter.GetSpans()))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func hasSpans(names ...string) func(tracetest.SpanStubs) bool {
	return func(spans tracetest.SpanStubs) bool {
		return !slices.ContainsFunc(names, func(name string) bool {
			return !slices.ContainsFunc(spans, func(s tracetest.SpanStub) bool { return s.Name == name })
		})
	}
}

func firstSpan(t *testing.T, spans tracetest.SpanStubs, name string) tracetest.SpanStub {
	t.Helper()
	var found []tracetest.SpanStub
	for _, s := range spans {
		if s.Name == name {
			found = append(found, s)
		}
	}
	if len(found) == 0 {
		t.Fatalf("no span named %q in %v", name, spanTree(spans))
	}
	slices.SortFunc(found, func(a, b tracetest.SpanStub) int { return a.StartTime.Compare(b.StartTime) })

	return found[0]
}

func childrenOf(spans tracetest.SpanStubs, parent tracetest.SpanStub) []tracetest.SpanStub {
	var out []tracetest.SpanStub
	for _, s := range spans {
		if s.Parent.SpanID() == parent.SpanContext.SpanID() && s.Parent.TraceID() == parent.SpanContext.TraceID() {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b tracetest.SpanStub) int { return a.StartTime.Compare(b.StartTime) })

	return out
}

func describe(span tracetest.SpanStub, namespace string) string {
	attrs := make([]string, 0, len(span.Attributes))
	for _, kv := range span.Attributes {
		value := kv.Value.String()
		if value == namespace {
			value = "<namespace>"
		}
		attrs = append(attrs, fmt.Sprintf("%s=%s", kv.Key, value))
	}
	slices.Sort(attrs)

	return span.Name + " [" + strings.Join(attrs, " ") + "]"
}

func renderTree(spans tracetest.SpanStubs, root tracetest.SpanStub, namespace string) string {
	var out strings.Builder
	var walk func(span tracetest.SpanStub, depth int)
	walk = func(span tracetest.SpanStub, depth int) {
		out.WriteString(strings.Repeat("  ", depth) + describe(span, namespace) + "\n")
		for _, child := range childrenOf(spans, span) {
			walk(child, depth+1)
		}
	}
	walk(root, 0)

	return out.String()
}

func spanTree(spans tracetest.SpanStubs) []string {
	names := make([]string, len(spans))
	for i, s := range spans {
		names[i] = describe(s, "")
	}

	return names
}

func TestAReconcileIsOneSpanWithTheApplyAndTheStatusWriteAsChildren(t *testing.T) {
	cluster, exporter := tracedCaches(t, fixture.Reconcile)

	cluster.Create(cache(1))

	spans := awaitSpans(t, exporter, "a reconcile that writes the status", hasSpans("status Cache", "reconcile Cache"))
	root := firstSpan(t, spans, "reconcile Cache")
	operatortest.AssertSnapshot(t, renderTree(spans, root, cluster.Namespace()))
}

func TestAReconcileThatFailsRecordsTheErrorOnItsSpan(t *testing.T) {
	cluster, exporter := tracedCaches(t, func(*operator.Request, *fixture.Cache) *operator.Result {
		return operator.Fail(errors.New("the quota service is down"))
	})

	cluster.Create(cache(1))

	spans := awaitSpans(t, exporter, "a failed reconcile", func(spans tracetest.SpanStubs) bool {
		return slices.ContainsFunc(spans, func(s tracetest.SpanStub) bool { return s.Name == "reconcile Cache" && s.Status.Code == codes.Error })
	})
	root := firstSpan(t, spans, "reconcile Cache")
	if !strings.Contains(describe(root, ""), "result=error") || !strings.Contains(root.Status.Description, "the quota service is down") {
		t.Fatalf("span = %s, status = %v", describe(root, ""), root.Status)
	}
}

func TestASpanOfTheHandlerNestsUnderTheReconcileSpan(t *testing.T) {
	cluster, exporter := tracedCaches(t, func(r *operator.Request, c *fixture.Cache) *operator.Result {
		_, span := tracing.Start(r, "ResolveQuota", "cache", c.Name)
		span.End()

		return fixture.Reconcile(r, c)
	})

	cluster.Create(cache(1))

	spans := awaitSpans(t, exporter, "the handler span", hasSpans("ResolveQuota", "reconcile Cache"))
	root := firstSpan(t, spans, "reconcile Cache")
	if got := firstSpan(t, spans, "ResolveQuota"); got.Parent.SpanID() != root.SpanContext.SpanID() {
		t.Fatalf("tree:\n%s", renderTree(spans, root, cluster.Namespace()))
	}
}

func TestAnHTTPCallMadeWithTheRequestIsAChildOfTheReconcileSpan(t *testing.T) {
	client, fake := operatortest.HTTP(t)
	fake.Respond("quota.example.test/*", httpclienttest.Status(200))
	cluster, exporter := tracedCaches(t, func(r *operator.Request, c *fixture.Cache) *operator.Result {
		if _, err := httpclient.Get(r, "https://quota.example.test/limits"); err != nil {
			return operator.Fail(err)
		}

		return fixture.Reconcile(r, c)
	}, operatortest.WithHTTP(client))

	cluster.Create(cache(1))

	spans := awaitSpans(t, exporter, "the HTTP span", hasSpans("GET", "reconcile Cache"))
	root := firstSpan(t, spans, "reconcile Cache")
	if got := firstSpan(t, spans, "GET"); got.Parent.SpanID() != root.SpanContext.SpanID() {
		t.Fatalf("tree:\n%s", renderTree(spans, root, cluster.Namespace()))
	}
}

func TestACommandRunByTheClusterIsOneSpan(t *testing.T) {
	cluster, exporter := tracedCaches(t, fixture.Reconcile)

	cluster.Operator().Command("about").AssertSuccess()

	spans := exporter.GetSpans()
	if got := firstSpan(t, spans, "command about"); got.Parent.IsValid() {
		t.Fatalf("the command span has a parent: %v", spanTree(spans))
	}
}

func tracerOption(t *testing.T) (operatortest.Option, *tracetest.InMemoryExporter) {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)).Tracer("test")

	return operatortest.WithContext(telemetry.WithTracer(t.Context(), tracer)), exporter
}

func spanWith(spans tracetest.SpanStubs, name, attr, value string) (tracetest.SpanStub, bool) {
	for _, s := range spans {
		if s.Name != name {
			continue
		}
		for _, kv := range s.Attributes {
			if string(kv.Key) == attr && kv.Value.String() == value {
				return s, true
			}
		}
	}

	return tracetest.SpanStub{}, false
}

func hasSpanWith(name, attr, value string) func(tracetest.SpanStubs) bool {
	return func(spans tracetest.SpanStubs) bool {
		_, ok := spanWith(spans, name, attr, value)

		return ok && hasSpans("reconcile Cache")(spans)
	}
}

func TestReadsFromAMemberAreSpansOfTheReconcileNamingTheMember(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		got, err := r.Member("eu-1").Require[corev1.ConfigMap]("settings")
		if err != nil {
			return "", err
		}
		listed, err := r.Member("us-1").List[corev1.ConfigMap](nil)
		if err != nil {
			return "", err
		}

		return got.Data["region"] + "/" + fmt.Sprint(len(listed)), nil
	}
	option, exporter := tracerOption(t)
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.ReadsInMembers[corev1.ConfigMap]() }, operatortest.WithMember("eu-1"), operatortest.WithMember("us-1"), option)
	inMember(t, cluster, "eu-1", settingsOf("paris"))

	cluster.Create(namedCache("web"))

	spans := awaitSpans(t, exporter, "the member reads", func(spans tracetest.SpanStubs) bool {
		return hasSpanWith("get ConfigMap", "member", "eu-1")(spans) && hasSpanWith("list ConfigMap", "member", "us-1")(spans)
	})
	root := firstSpan(t, spans, "reconcile Cache")
	get, _ := spanWith(spans, "get ConfigMap", "member", "eu-1")
	list, _ := spanWith(spans, "list ConfigMap", "member", "us-1")
	if get.Parent.SpanID() != root.SpanContext.SpanID() || list.Parent.SpanID() != root.SpanContext.SpanID() {
		t.Fatalf("tree:\n%s", renderTree(spans, root, cluster.Namespace()))
	}
}

func TestTheFinalizerPatchesAreSpansNamedAddAndRemove(t *testing.T) {
	option, exporter := tracerOption(t)
	finalize := func(*operator.Request, *fixture.Cache) *operator.Result { return operator.Release() }
	cluster := operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(fixture.Reconcile).Owns[appsv1.StatefulSet]().Finalize(finalize)
		},
	}, option)
	cluster.Create(cache(1))
	awaitSpans(t, exporter, "the finalizer add", hasSpanWith("finalizer Cache", "action", "add"))

	cluster.Delete[fixture.Cache]("sessions")

	spans := awaitSpans(t, exporter, "the finalizer remove", hasSpanWith("finalizer Cache", "action", "remove"))
	remove, _ := spanWith(spans, "finalizer Cache", "action", "remove")
	for _, want := range []string{"kind=Cache", "name=sessions", "action=remove"} {
		if !strings.Contains(describe(remove, cluster.Namespace()), want) {
			t.Fatalf("%s misses %s", describe(remove, ""), want)
		}
	}
	if remove.Parent.IsValid() == false {
		t.Fatal("the finalizer span has no parent")
	}
}
