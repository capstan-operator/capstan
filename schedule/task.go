package schedule

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/capstan-operator/capstan/internal/otel"
)

// TaskInfo identifies a registered scheduled task and its cron expression.
type TaskInfo struct {
	Name       string
	Expression string
}

// Result reports the outcome of one task invocation.
type Result struct {
	Task     TaskInfo
	Err      error
	Duration time.Duration
}

// Succeeded reports whether the task finished without an error.
func (r Result) Succeeded() bool { return r.Err == nil }

// Listed describes a scheduled task with its next scheduled UTC execution time.
type Listed struct {
	TaskInfo
	Next               time.Time
	WithoutOverlapping bool
}

type timeWindow struct {
	start  int
	end    int
	invert bool
}

func (w timeWindow) matches(minuteOfDay int) bool {
	var inside bool
	if w.start <= w.end {
		inside = minuteOfDay >= w.start && minuteOfDay <= w.end
	} else {
		inside = minuteOfDay >= w.start || minuteOfDay <= w.end
	}
	if w.invert {
		return !inside
	}

	return inside
}

// Task configures the schedule, filters, and lifecycle hooks for one scheduled callback.
type Task struct {
	name               string
	fn                 func(context.Context) error
	expression         string
	windows            []timeWindow
	when               []func(context.Context) (bool, error)
	skip               []func(context.Context) (bool, error)
	before             []func(context.Context) error
	after              []func(context.Context, Result) error
	onSuccess          []func(context.Context, Result) error
	onFailure          []func(context.Context, Result) error
	withoutOverlapping bool
	running            atomic.Bool
	errs               []error
}

// Between restricts the task to run only between start and end UTC times in HH:MM format.
func (t *Task) Between(start, end string) *Task {
	return t.addWindow(start, end, false)
}

// UnlessBetween skips the task between start and end UTC times in HH:MM format.
func (t *Task) UnlessBetween(start, end string) *Task {
	return t.addWindow(start, end, true)
}

func (t *Task) addWindow(start, end string, invert bool) *Task {
	sh, sm, err := parseTimeOfDay(start)
	if err != nil {
		t.errs = append(t.errs, fmt.Errorf("window start: %w", err))

		return t
	}
	eh, em, err := parseTimeOfDay(end)
	if err != nil {
		t.errs = append(t.errs, fmt.Errorf("window end: %w", err))

		return t
	}
	t.windows = append(t.windows, timeWindow{
		start:  sh*60 + sm,
		end:    eh*60 + em,
		invert: invert,
	})

	return t
}

// When runs the task only if fn returns true.
func (t *Task) When(fn func(context.Context) (bool, error)) *Task {
	if fn == nil {
		t.errs = append(t.errs, errors.New("when predicate must not be nil"))

		return t
	}
	t.when = append(t.when, fn)

	return t
}

// Skip skips the task if fn returns true.
func (t *Task) Skip(fn func(context.Context) (bool, error)) *Task {
	if fn == nil {
		t.errs = append(t.errs, errors.New("skip predicate must not be nil"))

		return t
	}
	t.skip = append(t.skip, fn)

	return t
}

// WithoutOverlapping prevents concurrent runs of the same task.
func (t *Task) WithoutOverlapping() *Task {
	t.withoutOverlapping = true

	return t
}

// Before registers a hook that runs before the task callback.
func (t *Task) Before(fn func(context.Context) error) *Task {
	if fn == nil {
		t.errs = append(t.errs, errors.New("before hook must not be nil"))

		return t
	}
	t.before = append(t.before, fn)

	return t
}

// After registers a hook that runs after every task execution.
func (t *Task) After(fn func(context.Context, Result) error) *Task {
	if fn == nil {
		t.errs = append(t.errs, errors.New("after hook must not be nil"))

		return t
	}
	t.after = append(t.after, fn)

	return t
}

// OnSuccess registers a hook that runs after a successful task execution.
func (t *Task) OnSuccess(fn func(context.Context, Result) error) *Task {
	if fn == nil {
		t.errs = append(t.errs, errors.New("onSuccess hook must not be nil"))

		return t
	}
	t.onSuccess = append(t.onSuccess, fn)

	return t
}

// OnFailure registers a hook that runs after a failed task execution.
func (t *Task) OnFailure(fn func(context.Context, Result) error) *Task {
	if fn == nil {
		t.errs = append(t.errs, errors.New("onFailure hook must not be nil"))

		return t
	}
	t.onFailure = append(t.onFailure, fn)

	return t
}

func (t *Task) info() TaskInfo {
	return TaskInfo{Name: t.name, Expression: t.expression}
}

func (t *Task) matchesWindows(at time.Time) bool {
	u := at.UTC()

	return t.matchesMinute(u.Hour()*60 + u.Minute())
}

func (t *Task) matchesMinute(minuteOfDay int) bool {
	for _, w := range t.windows {
		if !w.matches(minuteOfDay) {
			return false
		}
	}

	return true
}

func (t *Task) hasWindowOverlap(expr cronExpr) bool {
	for hour := range 24 {
		if !hasBit(expr.hours, hour) {
			continue
		}
		for minute := range 60 {
			if !hasBit(expr.minutes, minute) {
				continue
			}
			if t.matchesMinute(hour*60 + minute) {
				return true
			}
		}
	}

	return false
}

func (t *Task) nextRun(expr cronExpr, after time.Time) (time.Time, bool) {
	if len(t.windows) == 0 {
		return expr.next(after)
	}
	if !t.hasWindowOverlap(expr) {
		return time.Time{}, false
	}

	limit := after.UTC().Truncate(time.Minute).Add(time.Minute).AddDate(5, 0, 0)
	cursor := after
	for {
		candidate, ok := expr.next(cursor)
		if !ok || candidate.After(limit) {
			return time.Time{}, false
		}
		if t.matchesWindows(candidate) {
			return candidate, true
		}
		cursor = candidate
	}
}

type taskOutcome struct {
	ran bool
	err error
}

func (t *Task) run(ctx context.Context) (outcome taskOutcome) {
	if t.withoutOverlapping {
		if !t.running.CompareAndSwap(false, true) {
			return taskOutcome{}
		}
		defer t.running.Store(false)
	}

	end := func(error) {}
	defer func() {
		if r := recover(); r != nil {
			outcome.err = errors.Join(outcome.err, fmt.Errorf("task %q panicked: %v", t.name, r))
		}
		end(outcome.err)
	}()

	if proceed, err := t.admits(ctx); !proceed {
		return taskOutcome{err: err}
	}
	ctx, end = otel.Start(ctx, "schedule "+t.name, attribute.String("task", t.name))
	for _, hook := range t.before {
		if err := hook(ctx); err != nil {
			return taskOutcome{err: fmt.Errorf("task %q before: %w", t.name, err)}
		}
	}

	start := time.Now()
	taskErr := callSafely(ctx, t.name, t.fn)
	res := Result{
		Task:     t.info(),
		Err:      taskErr,
		Duration: time.Since(start),
	}

	var errs []error
	if taskErr != nil {
		errs = append(errs, fmt.Errorf("task %q: %w", t.name, taskErr))
	}
	errs = append(errs, t.runHooks(ctx, res)...)

	return taskOutcome{ran: true, err: errors.Join(errs...)}
}

func (t *Task) admits(ctx context.Context) (bool, error) {
	for _, pred := range t.when {
		ok, err := pred(ctx)
		if err != nil {
			return false, fmt.Errorf("task %q when: %w", t.name, err)
		}
		if !ok {
			return false, nil
		}
	}
	for _, pred := range t.skip {
		shouldSkip, err := pred(ctx)
		if err != nil {
			return false, fmt.Errorf("task %q skip: %w", t.name, err)
		}
		if shouldSkip {
			return false, nil
		}
	}

	return true, nil
}

func (t *Task) runHooks(ctx context.Context, res Result) []error {
	var errs []error
	outcomeHooks, outcomeName := t.onFailure, "onFailure"
	if res.Succeeded() {
		outcomeHooks, outcomeName = t.onSuccess, "onSuccess"
	}
	for _, hook := range outcomeHooks {
		if err := callHookSafely(ctx, t.name, outcomeName, hook, res); err != nil {
			errs = append(errs, err)
		}
	}
	for _, hook := range t.after {
		if err := callHookSafely(ctx, t.name, "after", hook, res); err != nil {
			errs = append(errs, err)
		}
	}

	return errs
}

func callSafely(ctx context.Context, name string, fn func(context.Context) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic in task %q: %v", name, r)
		}
	}()

	return fn(ctx)
}

func callHookSafely(
	ctx context.Context,
	name string,
	hookName string,
	fn func(context.Context, Result) error,
	res Result,
) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("task %q %s panicked: %v", name, hookName, r)
		}
	}()
	if hookErr := fn(ctx, res); hookErr != nil {
		return fmt.Errorf("task %q %s: %w", name, hookName, hookErr)
	}

	return nil
}

func parseTimeOfDay(raw string) (int, int, error) {
	hourStr, minStr, ok := strings.Cut(raw, ":")
	if !ok || strings.Contains(minStr, ":") {
		return 0, 0, fmt.Errorf("invalid time %q, want HH:MM", raw)
	}
	if len(hourStr) < 1 || len(hourStr) > 2 || len(minStr) != 2 {
		return 0, 0, fmt.Errorf("invalid time %q, want HH:MM", raw)
	}
	hour, okH := parseDigits(hourStr)
	minute, okM := parseDigits(minStr)
	if !okH || !okM || hour > 23 || minute > 59 {
		return 0, 0, fmt.Errorf("invalid time %q, want HH:MM in 00:00..23:59", raw)
	}

	return hour, minute, nil
}
