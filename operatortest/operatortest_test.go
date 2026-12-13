package operatortest_test

import (
	"errors"
	"testing"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/httpclient"
	"github.com/capstan-operator/capstan/httpclienttest"
	"github.com/capstan-operator/capstan/operatortest"
)

type recorder struct {
	testing.TB
	failures []string
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.failures = append(r.failures, format)
}

func TestAssertRowPassesOnAPresentRow(t *testing.T) {
	r := &recorder{TB: t}
	cluster := operatortest.New(r, operator.Options{Name: "sessions", Group: "cache.example.com"})

	cluster.Operator().Command("about").AssertSuccess().AssertRow("Name", "sessions").AssertRow("Group", "cache.example.com")

	if len(r.failures) != 0 {
		t.Fatalf("unexpected failures: %v", r.failures)
	}
}

func TestAssertRowFailsOnAMissingRow(t *testing.T) {
	r := &recorder{TB: t}
	cluster := operatortest.New(r, operator.Options{Name: "sessions"})

	cluster.Operator().Command("about").AssertRow("Name", "billing")

	if len(r.failures) != 1 {
		t.Fatalf("expected one failure, got %v", r.failures)
	}
}

func TestAssertSuccessFailsOnANonZeroExit(t *testing.T) {
	r := &recorder{TB: t}
	cluster := operatortest.New(r, operator.Options{})

	cluster.Operator().Command("nope").AssertSuccess()

	if len(r.failures) != 1 {
		t.Fatalf("expected one failure, got %v", r.failures)
	}
}

func TestEnvIsVisibleToTheServicesConstructor(t *testing.T) {
	opts := operator.Options{Services: operator.BuildServices(func(env *operator.Env, _ *operator.App) registry {
		return registry{Host: env.String("ADDR", "unset")}
	})}
	cluster := operatortest.New(t, opts, operatortest.Env(map[string]string{"ADDR": ":1"}))

	if got := operator.ServicesOf[*registry](cluster.Operator().Context()).Host; got != ":1" {
		t.Fatalf("Host = %q", got)
	}
}

func TestHTTPAnswersFromTheStubsAndRefusesEverythingElse(t *testing.T) {
	client, fake := operatortest.HTTP(t)
	fake.Respond("example.com/ranges", httpclienttest.Text("1.2.3.0/24"))

	res, err := client.Get(t.Context(), "https://example.com/ranges")
	if err != nil || res.Text() != "1.2.3.0/24" {
		t.Fatalf("stubbed: %v %v", res, err)
	}
	if _, err := client.Get(t.Context(), "https://example.org/other"); !errors.Is(err, httpclient.ErrNotFaked) {
		t.Fatalf("stray request: err = %v, want ErrNotFaked", err)
	}
	fake.AssertSentCount(1)
}
