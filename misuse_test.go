package operator

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestNotReadyWithANilErrorStillReportsNotReadyWithAnEmptyMessage(t *testing.T) {
	result := NotReady("Broken", nil)

	got := result.Readiness()
	if got.Status != metav1.ConditionFalse || got.Reason != "Broken" || got.Message != "" {
		t.Fatalf("readiness = %+v, want NotReady Broken with no message", got)
	}
}

func TestNotReadyWithANilErrorRecordsAMisuse(t *testing.T) {
	want := `NotReady("Broken", nil) has no error or format: pass the error or a format string`

	if got := NotReady("Broken", nil).Misuse(); got != want {
		t.Fatalf("Misuse() = %q, want %q", got, want)
	}
}

func TestTheWarningOfAMisuseIsLoggedOnceWithItsControllerEvenWhenItHappensTwice(t *testing.T) {
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	r := &reconciler{gvk: schema.GroupVersionKind{Kind: "Cache"}}
	result := NotReady("Broken", nil)

	r.reportMisuse(context.Background(), result)
	r.reportMisuse(context.Background(), result)

	out := buf.String()
	if strings.Count(out, "level=WARN") != 1 || !strings.Contains(out, "controller=Cache") || !strings.Contains(out, "has no error") {
		t.Fatalf("log = %q, want one warning with controller=Cache", out)
	}
}

func TestAResultKeepsEveryMisuseNotOnlyTheLast(t *testing.T) {
	result := (&Result{}).NotReady("Broken", nil).Ready("Fine", "ok")

	got := result.Misuse()

	if !strings.Contains(got, "NotReady(\"Broken\", nil)") || !strings.Contains(got, "Ready(\"Fine\") after NotReady") {
		t.Fatalf("Misuse() = %q, want both misuses", got)
	}
}

func TestEachDistinctMisuseOfAControllerIsLoggedOnce(t *testing.T) {
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	r := &reconciler{gvk: schema.GroupVersionKind{Kind: "Cache"}}
	first := (&Result{}).NotReady("Broken", nil)
	second := (&Result{}).NotReady("Other", nil)

	r.reportMisuse(t.Context(), first)
	r.reportMisuse(t.Context(), first)
	r.reportMisuse(t.Context(), second)

	if got := strings.Count(out.String(), "has no error"); got != 2 {
		t.Fatalf("logged %d misuses, want 2: %s", got, out.String())
	}
}
