package tbtest

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

type T struct {
	testing.TB

	mu       sync.Mutex
	errors   []string
	msg      string
	failed   bool
	cleanups []func()
}

func New(tb testing.TB) *T {
	t := &T{TB: tb}
	tb.Cleanup(t.Finish)

	return t
}

func (t *T) Helper() {}

func (t *T) Cleanup(f func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cleanups = append(t.cleanups, f)
}

func (t *T) Errorf(format string, args ...any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.failed = true
	t.errors = append(t.errors, strings.TrimSpace(fmt.Sprintf(format, args...)))
}

func (t *T) Fatalf(format string, args ...any) {
	t.mu.Lock()
	t.failed = true
	t.msg = strings.TrimSpace(fmt.Sprintf(format, args...))
	t.mu.Unlock()
	panic(t)
}

func (t *T) Run(fn func()) {
	defer func() {
		if r := recover(); r != t {
			panic(r)
		}
	}()
	fn()
}

func (t *T) Finish() {
	t.mu.Lock()
	cleanups := t.cleanups
	t.cleanups = nil
	t.mu.Unlock()
	for _, f := range slices.Backward(cleanups) {
		f()
	}
}

func (t *T) Failed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.failed
}

func (t *T) Message() string {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.msg
}

func (t *T) Errors() []string {
	t.mu.Lock()
	defer t.mu.Unlock()

	return slices.Clone(t.errors)
}
