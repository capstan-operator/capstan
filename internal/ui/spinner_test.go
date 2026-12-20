package ui

import (
	"bytes"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

func TestAnInterruptedSpinnerShowsTheCursorAgainAndRaisesTheSignalInsteadOfExiting(t *testing.T) {
	raised := make(chan syscall.Signal, 1)
	previous := raise
	raise = func(sig syscall.Signal) { raised <- sig }
	t.Cleanup(func() { raise = previous })
	out := &lockedBuffer{}
	s := NewRail(out, 80).startSpinner("Building")

	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	select {
	case sig := <-raised:
		if sig != syscall.SIGTERM {
			t.Errorf("raised %v, want SIGTERM", sig)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("signal was not raised again")
	}
	<-s.done
	if !strings.HasSuffix(out.String(), "\x1b[?25h\n") {
		t.Errorf("cursor not restored: %q", out.String())
	}
}
