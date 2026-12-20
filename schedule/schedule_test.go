package schedule_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/capstan-operator/capstan/schedule"
)

func utc(year int, month time.Month, day, hour, minute int) time.Time {
	return time.Date(year, month, day, hour, minute, 0, 0, time.UTC)
}

func noop(context.Context) error { return nil }

func TestCronParsingAndMatching(t *testing.T) {
	tests := map[string]struct {
		expr    string
		match   []time.Time
		noMatch []time.Time
	}{
		"step hour range and weekday names": {
			expr: "*/5 8-17 * * MON-FRI",
			match: []time.Time{
				utc(2026, time.January, 5, 8, 0),
				utc(2026, time.January, 7, 12, 35),
				utc(2026, time.January, 9, 17, 55),
			},
			noMatch: []time.Time{
				utc(2026, time.January, 5, 8, 3),
				utc(2026, time.January, 5, 7, 55),
				utc(2026, time.January, 5, 18, 0),
				utc(2026, time.January, 10, 10, 0),
				utc(2026, time.January, 11, 10, 0),
			},
		},
		"case insensitive month and day names": {
			expr: "15 9 1 jan,jul *",
			match: []time.Time{
				utc(2026, time.January, 1, 9, 15),
				utc(2026, time.July, 1, 9, 15),
			},
			noMatch: []time.Time{
				utc(2026, time.February, 1, 9, 15),
				utc(2026, time.January, 2, 9, 15),
			},
		},
		"range with step and start slash step": {
			expr: "5/15 10-14/2 * * 1-5/2",
			match: []time.Time{
				utc(2026, time.January, 5, 10, 5),
				utc(2026, time.January, 7, 12, 20),
				utc(2026, time.January, 9, 14, 50),
			},
			noMatch: []time.Time{
				utc(2026, time.January, 6, 10, 5),
				utc(2026, time.January, 5, 11, 5),
				utc(2026, time.January, 5, 10, 0),
				utc(2026, time.January, 5, 10, 15),
			},
		},
		"sunday as 7 and 5-7 range": {
			expr: "0 12 * * 5-7",
			match: []time.Time{
				utc(2026, time.January, 9, 12, 0),
				utc(2026, time.January, 10, 12, 0),
				utc(2026, time.January, 11, 12, 0),
			},
			noMatch: []time.Time{
				utc(2026, time.January, 8, 12, 0),
				utc(2026, time.January, 12, 12, 0),
			},
		},
		"sunday as explicit 7": {
			expr: "0 0 * * 7",
			match: []time.Time{
				utc(2026, time.January, 11, 0, 0),
			},
			noMatch: []time.Time{
				utc(2026, time.January, 10, 0, 0),
				utc(2026, time.January, 12, 0, 0),
			},
		},
		"dom and dow both restricted match either": {
			expr: "0 0 15 * MON",
			match: []time.Time{
				utc(2026, time.January, 15, 0, 0),
				utc(2026, time.January, 5, 0, 0),
			},
			noMatch: []time.Time{
				utc(2026, time.January, 6, 0, 0),
			},
		},
		"aliases": {
			expr: "@monthly",
			match: []time.Time{
				utc(2026, time.March, 1, 0, 0),
			},
			noMatch: []time.Time{
				utc(2026, time.March, 2, 0, 0),
				utc(2026, time.March, 1, 1, 0),
			},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			s := schedule.New()
			s.Call("job", noop).Cron(tc.expr)
			if err := s.Check(); err != nil {
				t.Fatalf("Check(%q) unexpected error: %v", tc.expr, err)
			}
			for _, at := range tc.match {
				ran, err := s.RunDue(t.Context(), at)
				if err != nil || ran != 1 {
					t.Errorf("RunDue(%s) for %q = (%d, %v), want (1, nil)", at.Format(time.RFC3339), tc.expr, ran, err)
				}
			}
			for _, at := range tc.noMatch {
				ran, err := s.RunDue(t.Context(), at)
				if err != nil || ran != 0 {
					t.Errorf("RunDue(%s) for %q = (%d, %v), want (0, nil)", at.Format(time.RFC3339), tc.expr, ran, err)
				}
			}
		})
	}
}

func TestCronAliasesExpandCorrectly(t *testing.T) {
	base := utc(2026, time.January, 1, 0, 0)
	tests := []struct {
		alias string
		want  time.Time
	}{
		{"@hourly", utc(2026, time.January, 1, 1, 0)},
		{"@daily", utc(2026, time.January, 2, 0, 0)},
		{"@weekly", utc(2026, time.January, 4, 0, 0)},
		{"@monthly", utc(2026, time.February, 1, 0, 0)},
		{"@yearly", utc(2027, time.January, 1, 0, 0)},
	}

	for _, tc := range tests {
		s := schedule.New()
		s.Call("job", noop).Cron(tc.alias)
		listed, err := s.List(base)
		if err != nil {
			t.Fatalf("List(%s) failed: %v", tc.alias, err)
		}
		if !listed[0].Next.Equal(tc.want) {
			t.Errorf("%s next = %s, want %s", tc.alias, listed[0].Next, tc.want)
		}
	}
}

func TestCronInvalidExpressionsFailCheck(t *testing.T) {
	invalid := []string{
		"",
		"   ",
		"* * * *",
		"* * * * * *",
		"@unknown",
		"60 * * * *",
		"* 24 * * *",
		"* * 0 * *",
		"* * 32 * *",
		"* * * 0 *",
		"* * * 13 *",
		"* * * * 8",
		"*/0 * * * *",
		"*/-2 * * * *",
		"*/abc * * * *",
		"10-5 * * * *",
		"1-2-3 * * * *",
		"1,,2 * * * *",
		",1 * * * *",
		"1, * * * *",
		"*/2/3 * * * *",
		"MON * * * *",
		"* * * NOPE *",
		"-1 * * * *",
		"+1 * * * *",
	}

	for _, expr := range invalid {
		s := schedule.New()
		s.Call("bad", noop).Cron(expr)
		if err := s.Check(); err == nil {
			t.Errorf("Check(%q) = nil, want error", expr)
		}
	}
}

func TestListNextCalculationsAndEdgeCases(t *testing.T) {
	s := schedule.New()
	s.Call("every-five", noop).EveryFiveMinutes().WithoutOverlapping()
	s.Call("leap-day", noop).Cron("0 0 29 2 *")
	s.Call("impossible", noop).Cron("0 0 31 2 *")
	s.Call("windowed", noop).EveryFiveMinutes().Between("08:00", "17:00")
	s.Call("never-window", noop).Cron("0 20 * * *").Between("08:00", "17:00")

	paris := time.FixedZone("CET", 3600)
	now := time.Date(2026, time.January, 1, 20, 2, 45, 0, paris)

	listed, err := s.List(now)
	if err != nil {
		t.Fatalf("List() failed: %v", err)
	}
	if len(listed) != 5 {
		t.Fatalf("len(listed) = %d, want 5", len(listed))
	}

	if listed[0].Name != "every-five" || !listed[0].WithoutOverlapping {
		t.Fatalf("listed[0] = %+v", listed[0])
	}
	if !listed[0].Next.Equal(utc(2026, time.January, 1, 19, 5)) {
		t.Errorf("every-five next = %s, want 2026-01-01T19:05:00Z", listed[0].Next)
	}
	if !listed[1].Next.Equal(utc(2028, time.February, 29, 0, 0)) {
		t.Errorf("leap-day next = %s, want 2028-02-29T00:00:00Z", listed[1].Next)
	}
	if !listed[2].Next.IsZero() {
		t.Errorf("impossible next = %s, want zero time", listed[2].Next)
	}
	if !listed[3].Next.Equal(utc(2026, time.January, 2, 8, 0)) {
		t.Errorf("windowed next = %s, want 2026-01-02T08:00:00Z", listed[3].Next)
	}
	if !listed[4].Next.IsZero() {
		t.Errorf("never-window next = %s, want zero time", listed[4].Next)
	}
}

func TestFluentFrequencyBuilders(t *testing.T) {
	tests := []struct {
		name  string
		build func(*schedule.Task) *schedule.Task
		want  string
	}{
		{"default", func(task *schedule.Task) *schedule.Task { return task }, "* * * * *"},
		{"every minute", (*schedule.Task).EveryMinute, "* * * * *"},
		{"every two minutes", (*schedule.Task).EveryTwoMinutes, "*/2 * * * *"},
		{"every five minutes", (*schedule.Task).EveryFiveMinutes, "*/5 * * * *"},
		{"every ten minutes", (*schedule.Task).EveryTenMinutes, "*/10 * * * *"},
		{"every fifteen minutes", (*schedule.Task).EveryFifteenMinutes, "*/15 * * * *"},
		{"every thirty minutes", (*schedule.Task).EveryThirtyMinutes, "*/30 * * * *"},
		{"hourly", (*schedule.Task).Hourly, "0 * * * *"},
		{"hourly at", func(task *schedule.Task) *schedule.Task { return task.HourlyAt(17) }, "17 * * * *"},
		{"every two hours", (*schedule.Task).EveryTwoHours, "0 */2 * * *"},
		{"every three hours", (*schedule.Task).EveryThreeHours, "0 */3 * * *"},
		{"every four hours", (*schedule.Task).EveryFourHours, "0 */4 * * *"},
		{"every six hours", (*schedule.Task).EverySixHours, "0 */6 * * *"},
		{"daily", (*schedule.Task).Daily, "0 0 * * *"},
		{"daily at", func(task *schedule.Task) *schedule.Task { return task.DailyAt("13:05") }, "5 13 * * *"},
		{"twice daily", func(task *schedule.Task) *schedule.Task { return task.TwiceDaily(1, 13) }, "0 1,13 * * *"},
		{"weekly", (*schedule.Task).Weekly, "0 0 * * 0"},
		{
			"weekly on",
			func(task *schedule.Task) *schedule.Task { return task.WeeklyOn(time.Wednesday, "14:30") },
			"30 14 * * 3",
		},
		{"monthly", (*schedule.Task).Monthly, "0 0 1 * *"},
		{
			"monthly on",
			func(task *schedule.Task) *schedule.Task { return task.MonthlyOn(15, "02:45") },
			"45 2 15 * *",
		},
		{
			"weekdays at",
			func(task *schedule.Task) *schedule.Task { return task.Weekdays().At("09:00") },
			"0 9 * * 1-5",
		},
		{
			"daily at weekdays",
			func(task *schedule.Task) *schedule.Task { return task.DailyAt("09:00").Weekdays() },
			"0 9 * * 1-5",
		},
		{"weekends", (*schedule.Task).Weekends, "* * * * 0,6"},
		{"mondays", (*schedule.Task).Mondays, "* * * * 1"},
		{"tuesdays", (*schedule.Task).Tuesdays, "* * * * 2"},
		{"wednesdays", (*schedule.Task).Wednesdays, "* * * * 3"},
		{"thursdays", (*schedule.Task).Thursdays, "* * * * 4"},
		{"fridays", (*schedule.Task).Fridays, "* * * * 5"},
		{"saturdays", (*schedule.Task).Saturdays, "* * * * 6"},
		{"sundays", (*schedule.Task).Sundays, "* * * * 0"},
		{
			"days",
			func(task *schedule.Task) *schedule.Task { return task.Days(time.Monday, time.Thursday).At("18:15") },
			"15 18 * * 1,4",
		},
	}

	s := schedule.New()
	for _, tc := range tests {
		tc.build(s.Call(tc.name, noop))
	}
	if err := s.Check(); err != nil {
		t.Fatalf("Check() failed: %v", err)
	}

	tasks := s.Tasks()
	if len(tasks) != len(tests) {
		t.Fatalf("len(Tasks()) = %d, want %d", len(tasks), len(tests))
	}
	for i, tc := range tests {
		if tasks[i].Expression != tc.want {
			t.Errorf("%s: expression = %q, want %q", tc.name, tasks[i].Expression, tc.want)
		}
	}
}

func assertRunsAt(t *testing.T, s *schedule.Schedule, want int, times ...time.Time) {
	t.Helper()
	for _, at := range times {
		if ran, err := s.RunDue(t.Context(), at); err != nil || ran != want {
			t.Errorf("RunDue(%s) = (%d, %v), want (%d, nil)", at, ran, err, want)
		}
	}
}

func TestBetweenAndUnlessBetweenIncludingWrapAround(t *testing.T) {
	t.Run("normal window", func(t *testing.T) {
		s := schedule.New()
		s.Call("work", noop).EveryMinute().Between("08:00", "17:00")

		assertRunsAt(t, s, 1,
			utc(2026, time.January, 5, 8, 0),
			utc(2026, time.January, 5, 12, 30),
			utc(2026, time.January, 5, 17, 0),
		)
		assertRunsAt(t, s, 0,
			utc(2026, time.January, 5, 7, 59),
			utc(2026, time.January, 5, 17, 1),
		)
	})

	t.Run("wrap-around between", func(t *testing.T) {
		s := schedule.New()
		s.Call("night", noop).EveryMinute().Between("22:00", "06:00")

		assertRunsAt(t, s, 1,
			utc(2026, time.January, 5, 22, 0),
			utc(2026, time.January, 5, 23, 59),
			utc(2026, time.January, 6, 0, 0),
			utc(2026, time.January, 6, 6, 0),
		)
		assertRunsAt(t, s, 0,
			utc(2026, time.January, 5, 21, 59),
			utc(2026, time.January, 6, 6, 1),
		)
	})

	t.Run("wrap-around unless between", func(t *testing.T) {
		s := schedule.New()
		s.Call("day", noop).EveryMinute().UnlessBetween("22:00", "06:00")

		if ran, err := s.RunDue(t.Context(), utc(2026, time.January, 5, 23, 0)); err != nil || ran != 0 {
			t.Errorf("expected skip during maintenance window, got (%d, %v)", ran, err)
		}
		if ran, err := s.RunDue(t.Context(), utc(2026, time.January, 6, 12, 0)); err != nil || ran != 1 {
			t.Errorf("expected run outside maintenance window, got (%d, %v)", ran, err)
		}
	})
}

func TestWhenAndSkipPredicates(t *testing.T) {
	predErr := errors.New("predicate failed")
	s := schedule.New()
	var ranNames sync.Map

	record := func(name string) func(context.Context) error {
		return func(context.Context) error {
			ranNames.Store(name, true)

			return nil
		}
	}

	s.Call("when-true", record("when-true")).When(func(context.Context) (bool, error) { return true, nil })
	s.Call("when-false", record("when-false")).When(func(context.Context) (bool, error) { return false, nil })
	s.Call("skip-true", record("skip-true")).Skip(func(context.Context) (bool, error) { return true, nil })
	s.Call("skip-false", record("skip-false")).Skip(func(context.Context) (bool, error) { return false, nil })
	s.Call("when-err", record("when-err")).When(func(context.Context) (bool, error) { return false, predErr })

	ran, err := s.RunDue(t.Context(), utc(2026, time.January, 5, 10, 0))
	if ran != 2 {
		t.Fatalf("ran = %d, want 2", ran)
	}
	if !errors.Is(err, predErr) {
		t.Fatalf("err = %v, want %v", err, predErr)
	}
	for _, want := range []string{"when-true", "skip-false"} {
		if _, ok := ranNames.Load(want); !ok {
			t.Errorf("expected task %q to run", want)
		}
	}
	for _, skipped := range []string{"when-false", "skip-true", "when-err"} {
		if _, ok := ranNames.Load(skipped); ok {
			t.Errorf("expected task %q not to run", skipped)
		}
	}
}

func TestWithoutOverlappingSkipsConcurrentExecution(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var runs atomic.Int32

	s := schedule.New()
	s.Call("slow", func(context.Context) error {
		if runs.Add(1) == 1 {
			close(started)
			<-release
		}

		return nil
	}).WithoutOverlapping()

	at := utc(2026, time.January, 5, 10, 0)
	firstDone := make(chan int, 1)
	go func() {
		ran, _ := s.RunDue(t.Context(), at)
		firstDone <- ran
	}()

	<-started

	ranWhileBusy, err := s.RunDue(t.Context(), at)
	if err != nil || ranWhileBusy != 0 {
		t.Fatalf("overlapping run = (%d, %v), want (0, nil)", ranWhileBusy, err)
	}

	close(release)
	if got := <-firstDone; got != 1 {
		t.Fatalf("first run = %d, want 1", got)
	}

	ranAfter, err := s.RunDue(t.Context(), at)
	if err != nil || ranAfter != 1 {
		t.Fatalf("post-release run = (%d, %v), want (1, nil)", ranAfter, err)
	}
	if runs.Load() != 2 {
		t.Fatalf("total runs = %d, want 2", runs.Load())
	}
}

func TestLifecycleHooksRunInOrderOnSuccess(t *testing.T) {
	var steps []string
	var gotResult schedule.Result
	s := schedule.New()
	s.Call("ok", func(context.Context) error {
		steps = append(steps, "run")

		return nil
	}).
		Before(func(context.Context) error {
			steps = append(steps, "before")

			return nil
		}).
		OnSuccess(func(_ context.Context, r schedule.Result) error {
			steps = append(steps, "success")
			gotResult = r

			return nil
		}).
		OnFailure(func(context.Context, schedule.Result) error {
			steps = append(steps, "failure")

			return nil
		}).
		After(func(_ context.Context, r schedule.Result) error {
			steps = append(steps, "after")
			if !r.Succeeded() {
				t.Errorf("After saw Succeeded()=false")
			}

			return nil
		})

	ran, err := s.RunDue(t.Context(), utc(2026, time.January, 5, 10, 0))
	if err != nil || ran != 1 {
		t.Fatalf("RunDue = (%d, %v), want (1, nil)", ran, err)
	}
	if got := strings.Join(steps, ","); got != "before,run,success,after" {
		t.Fatalf("steps = %q, want before,run,success,after", got)
	}
	if !gotResult.Succeeded() || gotResult.Task.Name != "ok" || gotResult.Task.Expression != "* * * * *" {
		t.Fatalf("result = %+v", gotResult)
	}
}

func TestFailureAndPanicRecoveryInvokeFailureAndAfterHooks(t *testing.T) {
	boom := errors.New("boom")
	hookErr := errors.New("after failed")
	var failedRes, panickedRes schedule.Result
	var afterCount atomic.Int32

	s := schedule.New()
	s.Call("fails", func(context.Context) error { return boom }).
		OnSuccess(func(context.Context, schedule.Result) error {
			t.Error("OnSuccess must not run on error")

			return nil
		}).
		OnFailure(func(_ context.Context, r schedule.Result) error {
			failedRes = r

			return nil
		}).
		After(func(context.Context, schedule.Result) error {
			afterCount.Add(1)

			return hookErr
		})

	s.Call("panics", func(context.Context) error { panic("kaboom") }).
		WithoutOverlapping().
		OnFailure(func(_ context.Context, r schedule.Result) error {
			panickedRes = r

			return nil
		}).
		After(func(context.Context, schedule.Result) error {
			afterCount.Add(1)

			return nil
		})

	ran, err := s.RunDue(t.Context(), utc(2026, time.January, 5, 10, 0))
	if ran != 2 {
		t.Fatalf("ran = %d, want 2", ran)
	}
	if !errors.Is(err, boom) || !errors.Is(err, hookErr) || !strings.Contains(err.Error(), "kaboom") {
		t.Fatalf("joined err = %v", err)
	}
	if failedRes.Succeeded() || !errors.Is(failedRes.Err, boom) {
		t.Fatalf("failedRes = %+v", failedRes)
	}
	if panickedRes.Succeeded() || panickedRes.Err == nil || !strings.Contains(panickedRes.Err.Error(), "kaboom") {
		t.Fatalf("panickedRes = %+v", panickedRes)
	}
	if afterCount.Load() != 2 {
		t.Fatalf("afterCount = %d, want 2", afterCount.Load())
	}
}

func TestBeforeErrorPreventsExecution(t *testing.T) {
	beforeErr := errors.New("gate closed")
	var ranBody bool
	s := schedule.New()
	s.Call("gated", func(context.Context) error {
		ranBody = true

		return nil
	}).Before(func(context.Context) error { return beforeErr })

	ran, err := s.RunDue(t.Context(), utc(2026, time.January, 5, 10, 0))
	if ran != 0 || ranBody || !errors.Is(err, beforeErr) {
		t.Fatalf("ran=%d ranBody=%v err=%v", ran, ranBody, err)
	}
}

func TestCheckValidatesNamesCallbacksAndBuilderArguments(t *testing.T) {
	tests := map[string]func(*schedule.Schedule){
		"empty name": func(s *schedule.Schedule) {
			s.Call("", noop)
		},
		"whitespace name": func(s *schedule.Schedule) {
			s.Call("   ", noop)
		},
		"duplicate name": func(s *schedule.Schedule) {
			s.Call("dup", noop)
			s.Call("dup", noop)
		},
		"nil callback": func(s *schedule.Schedule) {
			s.Call("nil-fn", nil)
		},
		"invalid hourly minute": func(s *schedule.Schedule) {
			s.Call("bad-hour", noop).HourlyAt(60)
		},
		"invalid twice daily": func(s *schedule.Schedule) {
			s.Call("bad-twice", noop).TwiceDaily(1, 24)
		},
		"invalid monthly day": func(s *schedule.Schedule) {
			s.Call("bad-month", noop).MonthlyOn(0, "10:00")
		},
		"invalid at time": func(s *schedule.Schedule) {
			s.Call("bad-at", noop).At("25:00")
		},
		"invalid between start": func(s *schedule.Schedule) {
			s.Call("bad-start", noop).Between("nope", "17:00")
		},
		"invalid unless between end": func(s *schedule.Schedule) {
			s.Call("bad-end", noop).UnlessBetween("08:00", "12:99")
		},
		"empty days": func(s *schedule.Schedule) {
			s.Call("empty-days", noop).Days()
		},
		"nil hook": func(s *schedule.Schedule) {
			s.Call("nil-hook", noop).After(nil)
		},
	}

	for name, build := range tests {
		t.Run(name, func(t *testing.T) {
			s := schedule.New()
			build(s)
			if err := s.Check(); err == nil {
				t.Fatalf("Check() = nil, want error for %s", name)
			}
		})
	}
}

func TestRunnableNeedsLeaderElectionAndStopsCleanly(t *testing.T) {
	s := schedule.New()
	s.Call("tick", noop).EveryMinute()

	runnable := s.Runnable(t.Context())
	if !runnable.NeedLeaderElection() {
		t.Fatal("NeedLeaderElection() = false, want true")
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- runnable.Start(ctx)
	}()

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Start() returned error on cancel: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Start() did not stop after cancel")
	}
}

func TestAHugeCronStepMatchesOnlyItsStartInsteadOfOverflowing(t *testing.T) {
	s := schedule.New()
	s.Call("huge", noop).Cron("1/9223372036854775807 * * * *")

	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	due, err := s.RunDue(t.Context(), utc(2026, time.January, 5, 8, 1))
	if err != nil || due != 1 {
		t.Fatalf("at minute 1: ran %d, err = %v", due, err)
	}
	if due, err := s.RunDue(t.Context(), utc(2026, time.January, 5, 8, 2)); err != nil || due != 0 {
		t.Fatalf("at minute 2: ran %d, err = %v", due, err)
	}
}
