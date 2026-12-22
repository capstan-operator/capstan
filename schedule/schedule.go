package schedule

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/manager"

	"github.com/capstan-operator/capstan/internal/scope"
)

// Schedule holds named recurring tasks evaluated on UTC cron expressions.
type Schedule struct {
	mu    sync.RWMutex
	tasks []*Task
}

// New returns an empty Schedule.
func New() *Schedule { return &Schedule{} }

// Call registers a named task with the default expression "* * * * *" and returns it for fluent configuration.
func (s *Schedule) Call(name string, fn func(context.Context) error) *Task {
	t := &Task{
		name:       name,
		fn:         fn,
		expression: "* * * * *",
	}
	s.mu.Lock()
	s.tasks = append(s.tasks, t)
	s.mu.Unlock()

	return t
}

// Check validates every registered task name, callback, cron expression, and time window.
func (s *Schedule) Check() error {
	s.mu.RLock()
	tasks := slices.Clone(s.tasks)
	s.mu.RUnlock()

	seen := make(map[string]struct{}, len(tasks))
	var errs []error
	for i, t := range tasks {
		label := t.name
		if strings.TrimSpace(label) == "" {
			errs = append(errs, fmt.Errorf("task #%d: name must not be empty", i+1))
			label = fmt.Sprintf("#%d", i+1)
		} else if _, dup := seen[t.name]; dup {
			errs = append(errs, fmt.Errorf("duplicate task name %q", t.name))
		} else {
			seen[t.name] = struct{}{}
		}
		if t.fn == nil {
			errs = append(errs, fmt.Errorf("task %q: callback must not be nil", label))
		}
		for _, err := range t.errs {
			errs = append(errs, fmt.Errorf("task %q: %w", label, err))
		}
		if _, err := parseCron(t.expression); err != nil {
			errs = append(errs, fmt.Errorf("task %q: %w", label, err))
		}
	}

	return errors.Join(errs...)
}

// Tasks returns the name and cron expression of every registered task in registration order.
func (s *Schedule) Tasks() []TaskInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]TaskInfo, len(s.tasks))
	for i, t := range s.tasks {
		out[i] = t.info()
	}

	return out
}

// List validates the schedule and returns each task with its next UTC run time after now.
func (s *Schedule) List(now time.Time) ([]Listed, error) {
	if err := s.Check(); err != nil {
		return nil, err
	}

	s.mu.RLock()
	tasks := slices.Clone(s.tasks)
	s.mu.RUnlock()

	nowUTC := now.UTC()
	out := make([]Listed, len(tasks))
	for i, t := range tasks {
		expr, err := parseCron(t.expression)
		if err != nil {
			return nil, fmt.Errorf("task %q: %w", t.name, err)
		}
		nextRun, _ := t.nextRun(expr, nowUTC)
		out[i] = Listed{
			TaskInfo:           t.info(),
			Next:               nextRun,
			WithoutOverlapping: t.withoutOverlapping,
		}
	}

	return out, nil
}

// RunDue runs all tasks due at now (in UTC) concurrently and returns how many executed and any joined errors.
func (s *Schedule) RunDue(ctx context.Context, now time.Time) (int, error) {
	if err := s.Check(); err != nil {
		return 0, err
	}

	s.mu.RLock()
	tasks := slices.Clone(s.tasks)
	s.mu.RUnlock()

	nowUTC := now.UTC()
	var due []*Task
	for _, t := range tasks {
		expr, err := parseCron(t.expression)
		if err != nil {
			return 0, fmt.Errorf("task %q: %w", t.name, err)
		}
		if expr.matches(nowUTC) && t.matchesWindows(nowUTC) {
			due = append(due, t)
		}
	}
	if len(due) == 0 {
		return 0, nil
	}

	outcomes := make([]taskOutcome, len(due))
	var wg sync.WaitGroup
	for i, task := range due {
		wg.Add(1)
		go func(idx int, t *Task) {
			defer wg.Done()
			outcomes[idx] = t.run(ctx)
		}(i, task)
	}
	wg.Wait()

	var (
		ran  int
		errs []error
	)
	for _, o := range outcomes {
		if o.ran {
			ran++
		}
		if o.err != nil {
			errs = append(errs, o.err)
		}
	}

	return ran, errors.Join(errs...)
}

var (
	_ manager.Runnable               = (*Runner)(nil)
	_ manager.LeaderElectionRunnable = (*Runner)(nil)
)

// Runner executes due tasks of a Schedule on each UTC minute boundary under controller-runtime.
type Runner struct {
	schedule *Schedule
	baseCtx  context.Context
}

// Runnable returns a leader-elected controller-runtime runnable that runs due tasks at each UTC minute boundary.
func (s *Schedule) Runnable(baseCtx context.Context) *Runner {
	return &Runner{schedule: s, baseCtx: baseCtx}
}

// NeedLeaderElection reports that scheduled tasks run only on the elected leader replica.
func (*Runner) NeedLeaderElection() bool { return true }

// Start runs due tasks at each UTC minute boundary until ctx is canceled.
func (r *Runner) Start(ctx context.Context) error {
	if err := r.schedule.Check(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}

	var wg sync.WaitGroup
	defer wg.Wait()

	runCtx := ctx
	if r.baseCtx != nil {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithCancel(context.WithoutCancel(r.baseCtx))
		defer cancel()
		stop := context.AfterFunc(ctx, cancel)
		defer stop()
	}

	logger := scope.Logger(runCtx)
	gate := minuteGate{last: scope.Now(runCtx).UTC().Truncate(time.Minute)}

	for {
		timer := time.NewTimer(waitUntilNextMinute(scope.Now(runCtx).UTC()))

		select {
		case <-ctx.Done():
			timer.Stop()

			return nil
		case <-timer.C:
		}

		tick := scope.Now(runCtx).UTC()
		if !gate.admit(tick) {
			continue
		}
		wg.Go(func() {
			if _, err := r.schedule.RunDue(runCtx, tick); err != nil && !stoppedByCancel(runCtx, err) {
				logger.ErrorContext(runCtx, "scheduled tasks failed", "err", err)
			}
		})
	}
}

const minimumWait = 100 * time.Millisecond

func waitUntilNextMinute(now time.Time) time.Duration {
	return max(now.Truncate(time.Minute).Add(time.Minute).Sub(now), minimumWait)
}

type minuteGate struct{ last time.Time }

func (g *minuteGate) admit(tick time.Time) bool {
	minute := tick.Truncate(time.Minute)
	if !minute.After(g.last) {
		return false
	}
	g.last = minute

	return true
}

func stoppedByCancel(ctx context.Context, err error) bool {
	return ctx.Err() != nil && errors.Is(err, context.Canceled)
}
