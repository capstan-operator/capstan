package banner

import (
	"context"
	_ "embed"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/capstan-operator/capstan/internal/terminal"
	"golang.org/x/term"
)

const (
	Duration  = 3 * time.Second
	railWidth = 3
	roomBelow = 8
	slice     = 40 * time.Millisecond
)

//go:generate go run ../../tools/bannergen -shader $CAPSTAN_HERO_SHADER -work $TMPDIR/capstan-banner -out data.bin

//go:embed data.bin
var data []byte

type keys interface {
	pressed(wait time.Duration) bool
	cursorRow() (int, bool)
	close()
}

func Due(frame, last int) time.Duration {
	progress := float64(frame) / float64(last)

	return time.Duration(float64(Duration) * (1 - math.Sqrt(1-progress)))
}

func Disabled(getenv func(string) string) bool {
	return getenv("CI") != "" || getenv("TERM") == "dumb" || getenv("NO_COLOR") != "" || getenv("CAPSTAN_NO_BANNER") != ""
}

func Choose(drawings []Drawing, cols, rows int) (Drawing, bool) {
	var best Drawing
	found := false
	for _, d := range drawings {
		if d.Cols+railWidth > cols || d.Rows+roomBelow > rows {
			continue
		}
		if !found || d.Cols > best.Cols {
			best, found = d, true
		}
	}

	return best, found
}

func Play(ctx context.Context, out io.Writer, version string) bool {
	return play(ctx, out, version, rand.IntN)
}

func play(ctx context.Context, out io.Writer, version string, pick func(int) int) bool {
	if Disabled(os.Getenv) {
		return false
	}
	if out == terminal.Stderr {
		out = os.Stderr
	}
	file, ok := out.(*os.File)
	if !ok || !term.IsTerminal(int(file.Fd())) {
		return false
	}
	cols, rows, err := term.GetSize(int(file.Fd()))
	if err != nil {
		return false
	}
	drawings, err := Decode(data)
	if err != nil {
		return false
	}
	d, ok := Choose(drawings, cols, rows)
	if !ok {
		return false
	}

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(signals)
	p := &player{
		out:       out,
		drawing:   d,
		version:   version,
		tagline:   Taglines[pick(len(Taglines))],
		keys:      watchKeys(),
		now:       time.Now,
		signals:   signals,
		interrupt: func(sig os.Signal) { signal.Stop(signals); raise(sig) },
	}
	p.run(ctx)

	return true
}

type player struct {
	out       io.Writer
	drawing   Drawing
	version   string
	tagline   []string
	top       int
	keys      keys
	now       func() time.Time
	signals   <-chan os.Signal
	interrupt func(os.Signal)
}

func (p *player) run(ctx context.Context) {
	if caught := p.play(ctx); caught != nil {
		p.interrupt(caught)
	}
}

func (p *player) play(ctx context.Context) os.Signal {
	defer func() {
		p.keys.close()
		p.write("\x1b[?25h")
	}()
	last := len(p.drawing.Frames) - 1
	p.write("\x1b[?25l" + p.firstFrame())
	if row, ok := p.keys.cursorRow(); ok && row > p.drawing.Rows {
		p.top = row - p.drawing.Rows
	}
	start := p.now()
	var caught os.Signal
	for shown := 0; shown < last && caught == nil; {
		next := shown + 1
		skip, sig := p.waitUntil(ctx, start.Add(Due(next, last)))
		caught = sig
		if caught != nil {
			break
		}
		if skip {
			next = last
		}
		p.write(p.frame(next))
		shown = next
	}

	return caught
}

func (p *player) waitUntil(ctx context.Context, at time.Time) (bool, os.Signal) {
	for {
		select {
		case sig := <-p.signals:
			return false, sig
		case <-ctx.Done():
			return true, nil
		default:
		}
		remaining := at.Sub(p.now())
		if remaining <= 0 {
			return false, nil
		}
		if p.keys.pressed(min(remaining, slice)) {
			return true, nil
		}
	}
}

func (p *player) write(text string) {
	_, _ = io.WriteString(p.out, text)
}

func raise(sig os.Signal) {
	if process, err := os.FindProcess(os.Getpid()); err == nil {
		_ = process.Signal(sig)
	}
}
