package schedule

import (
	"context"
	"errors"
	"testing"
	"time"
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
