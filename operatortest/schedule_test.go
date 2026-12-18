package operatortest_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gkampitakis/go-snaps/snaps"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/date"
	"github.com/capstan-operator/capstan/httpclient"
	"github.com/capstan-operator/capstan/httpclienttest"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
	"github.com/capstan-operator/capstan/schedule"
)

type billingConfig struct {
	Endpoint string
	Cron     string
}

func TestScheduleListWithoutSchedulePrintsInfoMessage(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{Resources: fixture.Resources, Name: "caches"})

	out := cluster.Operator().Command("schedule:list").AssertSuccess()

	if out.Stdout != "" || !strings.Contains(out.Stderr, "no scheduled tasks registered") {
		t.Fatalf("stdout=%q stderr=%q", out.Stdout, out.Stderr)
	}
}

func TestScheduleListPrintsTasksCronAndNextRunUsingTestClockAndConfig(t *testing.T) {
	opts := operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Services: operator.BuildServices(func(*operator.Env, *operator.App) billingConfig {
			return billingConfig{
				Endpoint: "https://billing.example.test/usage",
				Cron:     "*/5 * * * *",
			}
		}),
		Schedule: func(ctx context.Context, s *schedule.Schedule) {
			cfg := operator.ServicesOf[*billingConfig](ctx)
			s.Call("usage-scan", func(context.Context) error { return nil }).
				Cron(cfg.Cron).
				WithoutOverlapping()
			s.Call("nightly-cleanup", func(context.Context) error { return nil }).
				DailyAt("02:30")
		},
	}

	cluster := operatortest.New(t, opts).
		TravelTo(time.Date(2026, time.December, 10, 14, 12, 30, 0, time.UTC))

	out := cluster.Operator().Command("schedule:list").
		AssertSuccess().
		AssertRow("usage-scan", "*/5 * * * *").
		AssertRow("nightly-cleanup", "30 2 * * *")

	snaps.MatchSnapshot(t, out.Stdout)
	if !strings.Contains(out.Stdout, "2026-12-10T14:15:00Z") {
		t.Fatalf("missing next run for usage-scan in stdout:\n%s", out.Stdout)
	}
	if !strings.Contains(out.Stdout, "2026-12-11T02:30:00Z") {
		t.Fatalf("missing next run for nightly-cleanup in stdout:\n%s", out.Stdout)
	}
}

func TestScheduleListSaysYesUnderWithoutOverlapForATaskThatSkipsOverlappingRuns(t *testing.T) {
	opts := operator.Options{Resources: fixture.Resources, Schedule: func(_ context.Context, s *schedule.Schedule) {
		s.Call("guarded", func(context.Context) error { return nil }).Hourly().WithoutOverlapping()
		s.Call("free", func(context.Context) error { return nil }).Hourly()
	}}

	out := operatortest.New(t, opts).Operator().Command("schedule:list").AssertSuccess().Stdout

	overlap := map[string]string{}
	for line := range strings.SplitSeq(out, "\n") {
		if cells := strings.Fields(strings.NewReplacer("│", " ", "|", " ").Replace(line)); len(cells) > 1 {
			overlap[cells[0]] = cells[len(cells)-1]
		}
	}
	if !strings.Contains(out, "Without overlap") || overlap["guarded"] != "yes" || overlap["free"] != "no" {
		t.Fatalf("schedule:list:\n%s", out)
	}
}

func TestInvalidScheduleFailsScheduleListAndServe(t *testing.T) {
	opts := operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Schedule: func(_ context.Context, s *schedule.Schedule) {
			s.Call("broken", func(context.Context) error { return nil }).Cron("not-a-cron")
		},
	}
	cluster := operatortest.New(t, opts)

	out := cluster.Operator().Command("schedule:list")
	if out.Code == 0 || !strings.Contains(out.Stderr, "broken") {
		t.Fatalf("schedule:list code=%d stderr=%q", out.Code, out.Stderr)
	}

	envCluster := operatortest.New(t, operator.Options{Resources: fixture.Resources, Name: "env"})
	err := operator.Serve(operator.Local(t.Context()), opts, envCluster.RESTConfig())
	if err == nil || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("Serve() err = %v, want error naming broken", err)
	}
}

func TestScheduledTaskReadsClientConfigClockAndHTTPFromClusterContext(t *testing.T) {
	var seenCount int
	var seenEndpoint string
	var seenNow time.Time

	scan := func(ctx context.Context) error {
		cfg := operator.ServicesOf[*billingConfig](ctx)
		if cfg == nil {
			t.Fatal("ServicesOf returned nil")
		}
		seenEndpoint = cfg.Endpoint
		seenNow = date.Now(ctx).UTC()

		c := operator.ClientFrom(ctx)
		if c == nil {
			t.Fatal("ClientFrom returned nil")
		}
		var list operator.List[fixture.Cache]
		if err := c.List(ctx, &list); err != nil {
			return err
		}
		seenCount = len(list.Items)

		res, err := httpclient.JSON(map[string]int{"caches": seenCount}).Post(ctx, cfg.Endpoint)
		if err != nil {
			return err
		}
		if res.Status != 200 {
			t.Fatalf("status = %d, want 200", res.Status)
		}

		return nil
	}

	opts := operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Services: operator.BuildServices(func(*operator.Env, *operator.App) billingConfig {
			return billingConfig{
				Endpoint: "https://billing.example.test/usage",
				Cron:     "*/5 * * * *",
			}
		}),
		Schedule: func(_ context.Context, s *schedule.Schedule) {
			s.Call("usage-scan", scan).EveryFiveMinutes()
		},
	}

	frozen := time.Date(2026, time.December, 10, 14, 15, 0, 0, time.UTC)
	cluster := operatortest.New(t, opts).TravelTo(frozen)
	api := httpclienttest.New(cluster.Operator()).
		PreventStrayRequests().
		Respond("billing.example.test/usage", httpclienttest.Text("ok"))

	if operator.ClientFrom(cluster.Operator().Context()) != nil {
		t.Fatal("httpclienttest.New(cluster.Operator()) booted the cluster early")
	}

	cluster.Create(cache(2))

	if err := scan(cluster.Operator().Context()); err != nil {
		t.Fatalf("scan() failed: %v", err)
	}
	if seenCount != 1 {
		t.Fatalf("seenCount = %d, want 1", seenCount)
	}
	if seenEndpoint != "https://billing.example.test/usage" {
		t.Fatalf("seenEndpoint = %q", seenEndpoint)
	}
	if !seenNow.Equal(frozen) {
		t.Fatalf("seenNow = %s, want %s", seenNow, frozen)
	}
	api.AssertSentCount(1)
}

func TestClusterClientBootsAndExposesClientAndConfig(t *testing.T) {
	opts := operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Services: operator.BuildServices(func(*operator.Env, *operator.App) billingConfig {
			return billingConfig{Endpoint: "https://api.example.test"}
		}),
	}
	cluster := operatortest.New(t, opts)

	direct := cluster.Client()
	if direct == nil {
		t.Fatal("cluster.Client() = nil")
	}
	if operator.ClientFrom(cluster.Operator().Context()) == nil {
		t.Fatal("ClientFrom(cluster.Operator().Context()) = nil after Client()")
	}
	cfg := operator.ServicesOf[*billingConfig](cluster.Operator().Context())
	if cfg == nil || cfg.Endpoint != "https://api.example.test" {
		t.Fatalf("ServicesOf = %+v", cfg)
	}

	overrideCtx := operator.WithClient(cluster.Operator().Context(), direct)
	if got := operator.ClientFrom(overrideCtx); got != client.Client(direct) {
		t.Fatalf("WithClient override did not take precedence")
	}
}
