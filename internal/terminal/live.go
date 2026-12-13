package terminal

import (
	"io"
	"os"
	"sync/atomic"
)

// live is the display that redraws in place on standard error, such as a
// command's progress bars: a function that runs write with the display
// cleared first and redrawn after.
var live atomic.Pointer[func(write func())]

// Show makes above the display on standard error, so that what Stderr
// writes appears above it. hide removes it again, unless another display
// has replaced it.
func Show(above func(write func())) (hide func()) {
	p := &above
	live.Store(p)

	return func() { live.CompareAndSwap(p, nil) }
}

// Stderr is standard error for output that doesn't go through a console,
// such as the log: each write appears above the display on standard error,
// rather than through it.
var Stderr io.Writer = stderr{}

type stderr struct{}

func (stderr) Write(p []byte) (n int, err error) {
	above := live.Load()
	if above == nil {
		return os.Stderr.Write(p)
	}
	(*above)(func() { n, err = os.Stderr.Write(p) })

	return n, err
}
