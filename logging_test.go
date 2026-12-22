package operator

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/trace"
	corev1 "k8s.io/api/core/v1"
)

func logged(t *testing.T, level slog.Level, run func(logger *slog.Logger)) string {
	t.Helper()
	var buf bytes.Buffer
	run(newLogger(&buf, level))

	return buf.String()
}

func sessionsConfigMap() *corev1.ConfigMap {
	return &corev1.ConfigMap{Name: "sessions", Namespace: "cache"}
}

func TestALineLoggedWithTheRequestCarriesTheKindTheNamespaceAndTheName(t *testing.T) {
	r := NewRequest(sessionsConfigMap())

	out := logged(t, slog.LevelInfo, func(l *slog.Logger) { l.InfoContext(r, "synced", "keys", 3) })

	for _, want := range []string{"kind=ConfigMap", "namespace=cache", "name=sessions", "keys=3", "msg=synced"} {
		if !strings.Contains(out, want) {
			t.Fatalf("%q is missing from %q", want, out)
		}
	}
}

func TestALineLoggedWithoutARequestGetsNoSubjectFields(t *testing.T) {
	out := logged(t, slog.LevelInfo, func(l *slog.Logger) { l.InfoContext(t.Context(), "starting") })

	if strings.Contains(out, "kind=") || strings.Contains(out, "name=") {
		t.Fatalf("out = %q", out)
	}
}

func TestALineCarriesTheTraceIDWhenTheContextHasASpan(t *testing.T) {
	traceID, _ := trace.TraceIDFromHex("0102030405060708090a0b0c0d0e0f10")
	spanID, _ := trace.SpanIDFromHex("0102030405060708")
	ctx := trace.ContextWithSpanContext(t.Context(), trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID}))
	r := NewRequestWithContext(ctx, sessionsConfigMap())

	out := logged(t, slog.LevelInfo, func(l *slog.Logger) { l.InfoContext(r, "synced") })

	if !strings.Contains(out, "trace_id=0102030405060708090a0b0c0d0e0f10") {
		t.Fatalf("out = %q", out)
	}
}

func TestTheLevelDecidesWhichLinesAreWritten(t *testing.T) {
	r := NewRequest(sessionsConfigMap())

	info := logged(t, slog.LevelInfo, func(l *slog.Logger) { l.DebugContext(r, "detail") })
	debug := logged(t, slog.LevelDebug, func(l *slog.Logger) { l.DebugContext(r, "detail") })

	if info != "" || !strings.Contains(debug, "detail") {
		t.Fatalf("info = %q, debug = %q", info, debug)
	}
}

func TestLogLinesOfARunHideTheSecretValuesItRead(t *testing.T) {
	secret := &corev1.Secret{Name: "creds", Namespace: "cache", Data: map[string][]byte{"token": []byte("s3cret-token")}}
	r := NewRequest(sessionsConfigMap()).Reading(secret)
	if _, err := r.Get[corev1.Secret]("creds"); err != nil {
		t.Fatal(err)
	}
	Redact(r, "extra-value")

	out := logged(t, slog.LevelInfo, func(l *slog.Logger) {
		l.InfoContext(r, "login with s3cret-token", "token", "s3cret-token", "other", "extra-value", "err", errors.New("rejected s3cret-token"), slog.Group("g", "inner", "s3cret-token"))
	})

	if strings.Contains(out, "s3cret-token") || strings.Contains(out, "extra-value") || strings.Count(out, "[redacted]") < 5 {
		t.Fatalf("out = %q", out)
	}
}

func TestAShortValueIsNotRedactedInTheLogs(t *testing.T) {
	secret := &corev1.Secret{Name: "creds", Namespace: "cache", Data: map[string][]byte{"pin": []byte("123")}}
	r := NewRequest(sessionsConfigMap()).Reading(secret)
	if _, err := r.Get[corev1.Secret]("creds"); err != nil {
		t.Fatal(err)
	}

	out := logged(t, slog.LevelInfo, func(l *slog.Logger) { l.InfoContext(r, "pin 123") })

	if !strings.Contains(out, "pin 123") {
		t.Fatalf("out = %q", out)
	}
}

func TestTheLinesOfAnotherRunKeepTheirValues(t *testing.T) {
	first := NewRequest(sessionsConfigMap())
	Redact(first, "only-in-first")
	second := NewRequest(sessionsConfigMap())

	out := logged(t, slog.LevelInfo, func(l *slog.Logger) { l.InfoContext(second, "only-in-first") })

	if !strings.Contains(out, "only-in-first") {
		t.Fatalf("out = %q", out)
	}
}

func TestCertRotatorStartupRacesAreLoggedAtInfoAndOtherRotatorErrorsStayErrors(t *testing.T) {
	conflict := errors.New(`Operation cannot be fulfilled on secrets "demo-certs": the object has been modified; please apply your changes to the latest version and try again`)

	out := logged(t, slog.LevelInfo, func(l *slog.Logger) {
		l.Error("could not refresh CA and server certs", "err", conflict)
		l.Error("secret is not well-formed, cannot update webhook configurations", "err", errors.New("missing ca.crt"))
		l.Error("could not refresh CA and server certs", "err", errors.New("secrets is forbidden"))
		l.Error("max retries for checking certs existence", "err", conflict)
	})

	lines := strings.Split(strings.TrimSpace(out), "\n")
	levels := make([]string, len(lines))
	for i, line := range lines {
		levels[i] = strings.Fields(line)[1]
	}
	if want := []string{"level=INFO", "level=INFO", "level=ERROR", "level=ERROR"}; strings.Join(levels, " ") != strings.Join(want, " ") {
		t.Fatalf("levels = %v\n%s", levels, out)
	}
}

func TestTheLeaseThatTheOtherReplicaCreatedFirstIsLoggedAtInfoAndOtherLeaseErrorsStayErrors(t *testing.T) {
	out := logged(t, slog.LevelInfo, func(l *slog.Logger) {
		l.Error("Error initially creating lease lock", "err", errors.New(`leases.coordination.k8s.io "demo" already exists`))
		l.Error("Error initially creating lease lock", "err", errors.New(`leases.coordination.k8s.io is forbidden`))
	})

	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "level=INFO") || !strings.Contains(lines[1], "level=ERROR") {
		t.Fatalf("out = %s", out)
	}
}

func TestTheNotWellFormedSecretStaysAnErrorAfterTheStartupWindow(t *testing.T) {
	var buf bytes.Buffer
	handler := newLogger(&buf, slog.LevelInfo).Handler()
	late := time.Now().Add(certStartupWindow + time.Minute)
	rec := slog.NewRecord(late, slog.LevelError, "secret is not well-formed, cannot update webhook configurations", 0)

	if err := handler.Handle(t.Context(), rec); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(buf.String(), "level=ERROR") {
		t.Fatalf("out = %q", buf.String())
	}
}

func TestADowngradedCertLineIsDroppedWhenTheLevelIsError(t *testing.T) {
	out := logged(t, slog.LevelError, func(l *slog.Logger) {
		l.Error("secret is not well-formed, cannot update webhook configurations", "err", errors.New("missing ca.crt"))
	})

	if out != "" {
		t.Fatalf("out = %q", out)
	}
}

func TestAnAttributeAddedWithWithIsRedactedWhenTheLineIsLoggedWithTheRequest(t *testing.T) {
	r := NewRequest(sessionsConfigMap())
	Redact(r, "s3cret-token")

	out := logged(t, slog.LevelInfo, func(l *slog.Logger) {
		l.With("token", "s3cret-token").WithGroup("vault").With("again", "s3cret-token").InfoContext(r, "synced", "plain", "ok")
	})

	if strings.Contains(out, "s3cret-token") || !strings.Contains(out, "token=[redacted]") || !strings.Contains(out, "vault.again=[redacted]") || !strings.Contains(out, "vault.plain=ok") {
		t.Fatalf("out = %q", out)
	}
}

func TestTheRequestFieldsStayOutsideTheGroupOfWithGroup(t *testing.T) {
	r := NewRequest(sessionsConfigMap())

	out := logged(t, slog.LevelInfo, func(l *slog.Logger) { l.WithGroup("g").InfoContext(r, "synced", "keys", 3) })

	if !strings.Contains(out, " kind=ConfigMap namespace=cache name=sessions") || !strings.Contains(out, "g.keys=3") || strings.Contains(out, "g.kind") {
		t.Fatalf("out = %q", out)
	}
}

func TestSlicesMapsAndStructsInALogLineAreRedacted(t *testing.T) {
	r := NewRequest(sessionsConfigMap())
	Redact(r, "s3cret-token")
	type login struct{ Token string }

	out := logged(t, slog.LevelInfo, func(l *slog.Logger) {
		l.InfoContext(r, "login", "list", []string{"a", "s3cret-token"}, "map", map[string]string{"k": "s3cret-token"}, "struct", login{Token: "s3cret-token"})
	})

	if strings.Contains(out, "s3cret-token") || strings.Count(out, "[redacted]") < 3 {
		t.Fatalf("out = %q", out)
	}
}

func TestAServiceBuiltInBootLogsAtTheConfiguredLevelThroughTheContextHandler(t *testing.T) {
	t.Setenv("LOG_LEVEL", "error")
	var logger *slog.Logger
	opts := lanternOptions()
	opts.Services = func(_ *Env, app *App) any {
		logger = app.Logger()

		return struct{}{}
	}

	if _, err := Boot(t.Context(), opts); err != nil {
		t.Fatal(err)
	}

	if logger.Enabled(t.Context(), slog.LevelInfo) {
		t.Fatal("the service logger still writes info lines under LOG_LEVEL=error")
	}
	if _, ok := logger.Handler().(contextHandler); !ok {
		t.Fatalf("handler = %T, want contextHandler", logger.Handler())
	}
}
