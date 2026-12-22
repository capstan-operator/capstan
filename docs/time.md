# Time

- [Introduction](#introduction)
- [Reading the clock](#reading-the-clock)
- [Measuring how long an object has waited](#measuring-how-long-an-object-has-waited)
- [Describing time to people](#describing-time-to-people)
- [Comparing times and dates](#comparing-times-and-dates)
- [Available helpers](#available-helpers)
- [Testing with time](#testing-with-time)
    - [Freezing the clock in a reconcile test](#freezing-the-clock-in-a-reconcile-test)
    - [Moving the clock in a cluster test](#moving-the-clock-in-a-cluster-test)

<a name="introduction"></a>
## Introduction

A reconcile that calls `time.Now()` cannot be tested without waiting. A Sandbox that expires after two hours needs a test that takes two hours, or a test that cannot check it at all.

The `date` package holds the clock of the operator. `date.Now(ctx)` returns the time of that clock. In production it is `time.Now`. In a test, you move it with one call. The package also has helpers that compare times, write them for people and hold a calendar date.

```go
// controllers/sandbox/reconcile.go
package sandbox

import (
	"time"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/date"

	"sandbox-operator/api/v1"
)

func Reconcile(r *operator.Request, box *v1.Sandbox) *operator.Result {
	ttl, err := time.ParseDuration(box.Spec.TTL)
	if err != nil {
		return operator.NotReady("InvalidTTL", err)
	}
	expires := box.CreationTimestamp.Add(ttl)

	if date.IsPast(r, expires) {
		return operator.Apply(deployment(box, 0)).
			NotReady("Expired", "expired %s, scaled to zero", date.ForHumans(r, expires))
	}

	result := operator.Apply(deployment(box, 1)).RequeueAfter(expires.Sub(date.Now(r)))
	if waited := r.ReadyDuration("Progressing"); waited > 10*time.Minute {
		result.NotReady("Progressing", "still starting after %s", date.DurationForHumans(waited))
	}

	return result
}
```

The reconcile runs the Sandbox until its TTL ends. It scales the Deployment to zero after that. It also changes the message of `Ready` once the start takes more than ten minutes.

<a name="reading-the-clock"></a>
## Reading the clock

`date.Now(ctx)` takes any context that carries your application. A request is a context, so `date.Now(r)` works in a reconcile and in a webhook. A command and a scheduled task receive a context too:

```go
// commands/schedule.go
now := date.Now(ctx).UTC()
```

`date.Now` panics when the context carries no application, such as `context.Background()`. It tells you which function it was called from.

Use `time.Now()` to measure how long a piece of code runs, because that needs the real clock. Use `date.Now` for each time that decides what the operator does.

<a name="measuring-how-long-an-object-has-waited"></a>
## Measuring how long an object has waited

`r.ReadyDuration(reason)` returns how long the `Ready` condition has been false, counted from its `lastTransitionTime`, when its current reason is `reason`. A change of reason while `Ready` stays false does not restart the count. It returns zero when `Ready` is true, or false for another reason. It reads the clock of the application, so a test can move it. The example in the introduction uses it.

`r.Condition(type)` returns a whole condition. Its `LastTransitionTime` says when the status last changed.

<a name="describing-time-to-people"></a>
## Describing time to people

A condition message or an event is read by a person. "Still starting after 4 minutes" says more than a timestamp:

```go
// controllers/sandbox/reconcile.go
date.DurationForHumans(15 * time.Minute)
date.ForHumans(r, box.CreationTimestamp.Time)
```

`DurationForHumans` writes a length of time, such as `15 minutes`. It uses the largest whole unit. `ForHumans` writes a time relative to the clock, such as `3 days ago` or `in 2 hours`. `CompactForHumans` writes `3d ago`.

<a name="comparing-times-and-dates"></a>
## Comparing times and dates

The functions that compare a time with now take the context, so they follow the clock. `date.IsPast(r, t)` is true when `t` is before the time of the clock of the operator. The `IsWeekend`, `IsBetween` and `StartOfDay` functions take only times.

A calendar date has its own type, `date.Date`. It holds a year, a month and a day, without a time of day. `date.Today(r)` returns today in the location of the clock. `date.TodayIn(r, loc)` returns today in another location. Near midnight, the day differs between two locations, so name the location when it matters to a user.

<a name="available-helpers"></a>
## Available helpers

| Function | Returns |
|---|---|
| `date.Now(ctx)` | The time of the application clock |
| `date.Today(ctx)`, `date.TodayIn(ctx, loc)` | The calendar date of now |
| `date.ForHumans(ctx, t)`, `date.CompactForHumans(ctx, t)` | A time relative to now, such as `3 days ago` |
| `date.DurationForHumans(d)` | A length of time, such as `15 minutes` |
| `date.IsPast(ctx, t)`, `date.IsFuture(ctx, t)` | Whether `t` is before or after now |
| `date.IsToday(ctx, t)`, `date.IsTomorrow(ctx, t)`, `date.IsYesterday(ctx, t)` | Whether `t` falls on that day |
| `date.IsWeekend(t)`, `date.IsWeekday(t)` | The day of the week of `t` |
| `date.IsBetween(t, start, end)` | Whether `t` lies between two times |
| `date.StartOfDay(t)`, `date.EndOfDay(t)`, `date.StartOfWeek(t)` | The first or last instant of a period |
| `date.FirstOfMonth(t)`, `date.LastOfMonth(t)` | The first or last day of the month |
| `date.AddMonths(t, n)`, `date.AddYears(t, n)` | A time moved by months or years, kept inside the month |
| `date.DiffInDays(a, b)`, `date.DiffInMonths(a, b)` | The whole days or months between two times |

<a name="testing-with-time"></a>
## Testing with time

The clock of a test belongs to that test. Moving it does not change any other test.

<a name="freezing-the-clock-in-a-reconcile-test"></a>
### Freezing the clock in a reconcile test

Pass `operatortest.WithNow` to `operatortest.Reconcile`. The test sets the creation time and the condition that the reconcile reads, and the clock stops at the time you give:

```go
// controllers/sandbox/reconcile_test.go
func TestASandboxThatTakesTooLongToStartSaysHowLong(t *testing.T) {
	now := time.Date(2026, time.December, 10, 12, 0, 0, 0, time.UTC)
	box := factory.Sandbox(func(s *v1.Sandbox) { s.CreationTimestamp = metav1.NewTime(now.Add(-time.Hour)) })
	meta.SetStatusCondition(&box.Status.Conditions, metav1.Condition{
		Type:               "Ready",
		Status:             metav1.ConditionFalse,
		Reason:             "Progressing",
		LastTransitionTime: metav1.NewTime(now.Add(-15 * time.Minute)),
	})

	outcome := reconcile(t, box, operatortest.WithNow(now))

	if got := outcome.Result.Readiness().Message; got != "still starting after 15 minutes" {
		t.Errorf("Readiness().Message = %q, want %q", got, "still starting after 15 minutes")
	}
}
```

<a name="moving-the-clock-in-a-cluster-test"></a>
### Moving the clock in a cluster test

`cluster.FreezeTime()` stops the clock of the running operator at the current time and returns that time. `cluster.Travel(d)` moves the stopped clock forward by `d`, and stops it first when it runs. Each `Travel` queues a reconcile of every subject of every controller, so the test needs no other change to wake the operator:

```go
// tests/feature/sandbox_test.go
func TestASandboxScalesToZeroOnceItsTTLHasPassed(t *testing.T) {
	cluster := tests.New(t)
	cluster.FreezeTime()
	cluster.Create(factory.Sandbox())
	cluster.AssertNotReady[v1.Sandbox]("preview-42", "Progressing")

	cluster.Travel(3 * time.Hour)

	cluster.AssertNotReady[v1.Sandbox]("preview-42", "Expired")
	cluster.AssertThat[appsv1.Deployment]("preview-42", "no replicas", func(d *appsv1.Deployment) bool {
		return *d.Spec.Replicas == 0
	})
}
```

`cluster.FreezeTime()` returns the time too, for a test that needs it, such as `at := cluster.FreezeTime()`. `cluster.TravelTo(at)` stops the clock at a given time instead of moving it by a duration, and queues the same reconciles. `cluster.TravelTo(time.Date(2026, time.December, 10, 14, 12, 0, 0, time.UTC))` is the form to use for a test that depends on the date.

> [!NOTE]
> A moved clock stops. It does not tick until the test ends. Only the clock of the operator moves. The timestamps that the API server writes, such as `creationTimestamp`, and the timers of controller-runtime, such as the delay of `RequeueAfter`, stay on real time. `FreezeTime` does not queue a reconcile, because the clock shows the same moment.
