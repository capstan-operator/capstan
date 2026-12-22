package schedule

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/capstan-operator/capstan/internal/scope"
)

func TestAMinuteFiresOnceEvenWhenTheClockStepsBack(t *testing.T) {
	var gate minuteGate
	base := time.Date(2026, 1, 5, 8, 1, 0, 0, time.UTC)

	if !gate.admit(base) {
		t.Fatal("the first minute did not fire")
	}
	if gate.admit(base.Add(-30*time.Second)) || gate.admit(base) {
		t.Fatal("a minute fired twice after the clock stepped back")
	}
	if !gate.admit(base.Add(time.Minute)) {
		t.Fatal("the next minute did not fire")
	}
}

func TestACanceledErrorIsLoggedWhileTheRunnerIsStillRunning(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	err := errors.Join(errors.New("smtp down"), context.Canceled)

	if stoppedByCancel(t.Context(), err) {
		t.Fatal("an error joined with context.Canceled was dropped while the runner was running")
	}
	if !stoppedByCancel(canceled, context.Canceled) {
		t.Fatal("a cancel during shutdown was logged as a failure")
	}
}

type frozenApp struct{ clock scope.Clock }

func (a *frozenApp) Clock() *scope.Clock { return &a.clock }

func TestTheWaitForTheNextMinuteNeverFallsBelowItsFloor(t *testing.T) {
	justBefore := time.Date(2026, 1, 5, 8, 1, 59, int(999*time.Millisecond), time.UTC)

	if got := waitUntilNextMinute(justBefore); got < minimumWait {
		t.Fatalf("wait = %v, want at least %v", got, minimumWait)
	}
	if got := waitUntilNextMinute(justBefore.Add(-30 * time.Second)); got != 30*time.Second+time.Millisecond {
		t.Fatalf("wait = %v", got)
	}
}

func TestAMinuteThatAlreadyStartedDoesNotRunWhenTheRunnerStarts(t *testing.T) {
	app := &frozenApp{}
	app.clock.StopAt(time.Date(2026, 1, 5, 8, 1, 59, int(999*time.Millisecond), time.UTC))
	var runs atomic.Int32
	s := New()
	s.Call("tick", func(context.Context) error { runs.Add(1); return nil }).EveryMinute()
	ctx, cancel := context.WithCancel(scope.With(t.Context(), app))
	done := make(chan error, 1)
	go func() { done <- s.Runnable(ctx).Start(ctx) }()

	time.Sleep(3 * minimumWait)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if got := runs.Load(); got != 0 {
		t.Fatalf("runs = %d, want 0 for a minute that started before the runner", got)
	}
}
