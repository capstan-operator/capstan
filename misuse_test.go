package operator

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestNotReadyWithANilErrorStillReportsNotReadyWithAnEmptyMessage(t *testing.T) {
	result := NotReady("Broken", nil)

	got := result.Readiness()
	if got.Ready || got.Reason != "Broken" || got.Message != "" {
		t.Fatalf("readiness = %+v, want NotReady Broken with no message", got)
	}
}

func TestNotReadyWithANilErrorRecordsAMisuse(t *testing.T) {
	want := `NotReady("Broken", nil) has no error: pass the error, or use NotReadyf`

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
