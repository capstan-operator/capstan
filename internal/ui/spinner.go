package ui

import (
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
)

var spinnerFrames = []string{"⠂", "⠒", "⠐", "⠰", "⠠", "⠤", "⠄", "⠆"}

const frameDelay = 80 * time.Millisecond

type spinner struct {
	r     *Rail
	label string
	stop  chan struct{}
	done  chan struct{}
}

func (r *Rail) startSpinner(label string) *spinner {
	s := &spinner{r: r, label: label, stop: make(chan struct{}), done: make(chan struct{})}
	r.mu.Lock()
	_, _ = io.WriteString(r.w, r.begin()+"\x1b[?25l")
	r.draw(0, label)
	r.mu.Unlock()
	go s.run()

	return s
}

func (r *Rail) draw(frame int, label string) {
	_, _ = io.WriteString(r.w, "\r\x1b[K"+Accent.Paint(spinnerFrames[frame%len(spinnerFrames)], r.colors)+"  "+label)
}

func (s *spinner) run() {
	defer close(s.done)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	ticker := time.NewTicker(frameDelay)
	defer ticker.Stop()
	for frame := 1; ; frame++ {
		select {
		case <-s.stop:
			return
		case <-signals:
			s.r.mu.Lock()
			_, _ = io.WriteString(s.r.w, "\x1b[?25h\n")
			s.r.mu.Unlock()
			os.Exit(130)
		case <-ticker.C:
			s.r.mu.Lock()
			s.r.draw(frame, s.label)
			s.r.mu.Unlock()
		}
	}
}

func (s *spinner) finish(line string) {
	close(s.stop)
	<-s.done
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	_, _ = io.WriteString(s.r.w, "\r\x1b[K"+line+"\n\x1b[?25h")
}
