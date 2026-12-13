package operator

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func logsOf(t *testing.T, fn func()) string {
	t.Helper()
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	defer slog.SetDefault(previous)
	fn()

	return out.String()
}

func TestLocalWithAWebhookRegisteredLogsOneLineAndDoesNotListen(t *testing.T) {
	ctx := withPorts(Local(t.Context()), ports{metrics: 0, health: 0, webhook: 9443})
	need := webhooksNeeded{groups: []*webhookGroup{{}}}

	out := logsOf(t, func() { warnWebhooksOff(ctx, need) })

	if _, serving := listenerFrom(ctx); serving {
		t.Fatal("webhook server is on")
	}
	if strings.Count(out, "webhooks are off with --local: pass --webhook-cert-dir, or use operator dev, to serve them") != 1 || strings.Count(out, "\n") != 1 {
		t.Fatalf("log = %q", out)
	}
}

func TestLocalWithoutWebhooksLogsNothing(t *testing.T) {
	ctx := withPorts(Local(t.Context()), ports{webhook: 9443})

	out := logsOf(t, func() { warnWebhooksOff(ctx, webhooksNeeded{}) })

	if out != "" {
		t.Fatalf("log = %q", out)
	}
}

func TestANonLocalRunWithWebhooksLogsNothing(t *testing.T) {
	ctx := withPorts(t.Context(), ports{webhook: 9443})

	out := logsOf(t, func() { warnWebhooksOff(ctx, webhooksNeeded{groups: []*webhookGroup{{}}}) })

	if out != "" {
		t.Fatalf("log = %q", out)
	}
}
