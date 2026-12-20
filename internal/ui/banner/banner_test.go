package banner

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/capstan-operator/capstan/internal/terminal"
	"github.com/creack/pty"
)

func TestTheEaseOutReachesThreeSecondsOnTheLastFrameAndSlowsDown(t *testing.T) {
	if got := Due(0, 87); got != 0 {
		t.Errorf("first frame due %v, want immediately", got)
	}
	if got := Due(87, 87); got != 3*time.Second {
		t.Errorf("last frame due %v, want 3s", got)
	}
	if got := Due(3, 4); got != 1500*time.Millisecond {
		t.Errorf("frame 3 of 4 due %v, want 1.5s", got)
	}
	previous := time.Duration(0)
	for frame := 1; frame <= 87; frame++ {
		gap := Due(frame, 87) - Due(frame-1, 87)
		if frame > 1 && gap <= previous {
			t.Fatalf("frame %d waits %v after %v: the playback must slow down", frame, gap, previous)
		}
		previous = gap
	}
}

func TestTheLargestDrawingThatFitsTheWidthAndLeavesEightRowsIsChosen(t *testing.T) {
	drawings := []Drawing{{Rows: 10, Cols: 40}, {Rows: 14, Cols: 56}, {Rows: 30, Cols: 120}}
	tests := []struct {
		name       string
		cols, rows int
		want       int
		fits       bool
	}{
		{"wide and tall takes the largest", 200, 60, 120, true},
		{"width counts the three columns of the rail", 122, 60, 56, true},
		{"width exactly fits with the rail", 123, 60, 120, true},
		{"height must leave eight rows below", 200, 37, 56, true},
		{"height that leaves exactly eight rows fits", 200, 38, 120, true},
		{"a standard 80x24 terminal gets the 56 column drawing", 80, 24, 56, true},
		{"too narrow draws nothing", 42, 60, 0, false},
		{"too short draws nothing", 200, 17, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, fits := Choose(drawings, tt.cols, tt.rows)
			if fits != tt.fits || got.Cols != tt.want {
				t.Fatalf("Choose(%dx%d) = %d columns, fits %v; want %d, %v", tt.cols, tt.rows, got.Cols, fits, tt.want, tt.fits)
			}
		})
	}
}

func TestEverySwitchThatTurnsTheBannerOff(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"a plain terminal", map[string]string{"TERM": "xterm-256color"}, false},
		{"CI", map[string]string{"TERM": "xterm", "CI": "true"}, true},
		{"TERM=dumb", map[string]string{"TERM": "dumb"}, true},
		{"NO_COLOR", map[string]string{"TERM": "xterm", "NO_COLOR": "1"}, true},
		{"CAPSTAN_NO_BANNER", map[string]string{"TERM": "xterm", "CAPSTAN_NO_BANNER": "1"}, true},
		{"an empty CI is not set", map[string]string{"TERM": "xterm", "CI": ""}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Disabled(func(key string) string { return tt.env[key] }); got != tt.want {
				t.Fatalf("Disabled = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNothingIsDrawnWhenOutputIsNotATerminal(t *testing.T) {
	var out bytes.Buffer
	if Play(context.Background(), &out, "1.0.0") {
		t.Fatal("Play drew into a buffer")
	}
	if out.Len() != 0 {
		t.Fatalf("wrote %q", out.String())
	}
}

type fakeKeys struct {
	clock  *time.Time
	press  func(wait int) bool
	waits  int
	closed bool
	slept  time.Duration
	row    int
}

func (k *fakeKeys) pressed(wait time.Duration) bool {
	k.waits++
	*k.clock = k.clock.Add(wait)
	k.slept += wait

	return k.press != nil && k.press(k.waits)
}

func (k *fakeKeys) cursorRow() (int, bool) { return k.row, k.row > 0 }

func (k *fakeKeys) close() { k.closed = true }

func fixtureDrawing(frames int) Drawing {
	d := Drawing{Rows: 2, Cols: 40, Tagline: Anchor{Row: 0, Col: 24}, Version: Anchor{Row: 1, Col: 21}}
	for range frames {
		d.Frames = append(d.Frames, Frame{Kinds: make([]byte, 80), Codes: make([]byte, 80)})
	}

	return d
}

func newPlayer(frames int, press func(int) bool) (*player, *bytes.Buffer, *fakeKeys) {
	clock := time.Unix(0, 0)
	out := &bytes.Buffer{}
	keys := &fakeKeys{clock: &clock, press: press}

	return &player{
		out:       out,
		drawing:   fixtureDrawing(frames),
		version:   "1.0.0",
		tagline:   Taglines[1],
		keys:      keys,
		now:       func() time.Time { return clock },
		interrupt: func(os.Signal) {},
	}, out, keys
}

func redraws(out string) int { return strings.Count(out, syncEnd) }

func TestWithoutAKeyEveryFrameIsDrawnAndTheCursorComesBack(t *testing.T) {
	p, out, keys := newPlayer(10, nil)

	p.run(context.Background())

	if got := redraws(out.String()); got != 9 {
		t.Errorf("redrew %d frames, want 9 after the first", got)
	}
	if !strings.HasPrefix(out.String(), "\x1b[?25l") || !strings.HasSuffix(out.String(), "\x1b[?25h") {
		t.Errorf("cursor not hidden then shown: %q ... %q", out.String()[:8], out.String()[out.Len()-8:])
	}
	if !keys.closed {
		t.Error("terminal state not restored")
	}
	if keys.slept < Duration {
		t.Errorf("waited %v, want at least %v", keys.slept, Duration)
	}
}

func TestAKeyPressJumpsToTheLastFrameAndStops(t *testing.T) {
	p, out, keys := newPlayer(10, func(waits int) bool { return waits == 3 })

	p.run(context.Background())

	if got := redraws(out.String()); got != 1 {
		t.Errorf("redrew %d times, want only the jump to the last frame", got)
	}
	if !keys.closed || !strings.HasSuffix(out.String(), "\x1b[?25h") {
		t.Error("terminal state or cursor not restored after the key")
	}
}

func TestACancelledContextJumpsToTheLastFrameAndRestoresTheTerminal(t *testing.T) {
	p, out, keys := newPlayer(10, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	p.run(ctx)

	if got := redraws(out.String()); got != 1 {
		t.Errorf("redrew %d times, want 1", got)
	}
	if !keys.closed {
		t.Error("terminal state not restored")
	}
}

func TestASignalRestoresTheTerminalThenPassesTheSignalOn(t *testing.T) {
	p, out, keys := newPlayer(10, nil)
	signals := make(chan os.Signal, 1)
	signals <- syscall.SIGINT
	p.signals = signals
	var passed os.Signal
	p.interrupt = func(sig os.Signal) {
		if !keys.closed || !strings.HasSuffix(out.String(), "\x1b[?25h") {
			t.Error("signal passed on before the terminal was restored")
		}
		passed = sig
	}

	p.run(context.Background())

	if passed != syscall.SIGINT {
		t.Fatalf("passed on %v, want SIGINT", passed)
	}
	if got := redraws(out.String()); got != 0 {
		t.Errorf("drew %d more frames after the signal", got)
	}
}

type capture struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.data.Write(p)
}

func (c *capture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.data.String()
}

func (c *capture) await(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(c.String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("output never contained %q", want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func openTerminal(t *testing.T, cols, rows uint16) (*os.File, *capture) {
	t.Helper()
	master, slave, err := pty.Open()
	if err != nil {
		t.Skip("no pty:", err)
	}
	t.Cleanup(func() { _ = slave.Close(); _ = master.Close() })
	if err := pty.Setsize(master, &pty.Winsize{Cols: cols, Rows: rows}); err != nil {
		t.Fatal(err)
	}
	got := &capture{}
	go func() { _, _ = io.Copy(got, master) }()

	return slave, got
}

func quietEnv(t *testing.T) {
	t.Helper()
	t.Setenv("CI", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("CAPSTAN_NO_BANNER", "")
	t.Setenv("TERM", "xterm-256color")
}

func TestOnATerminalTheBannerPlaysWithTheNameAndTheVersion(t *testing.T) {
	quietEnv(t)
	slave, got := openTerminal(t, 100, 40)

	if !play(context.Background(), slave, "9.8.7", func(int) int { return 1 }) {
		t.Fatal("Play did not draw on a 100x40 terminal")
	}
	for _, want := range []string{"Capstan", "9.8.7", "RECONCILE", "ANYTHING", "\x1b[?25h"} {
		got.await(t, want)
	}
}

func TestATerminalThatIsTooSmallGetsNothing(t *testing.T) {
	quietEnv(t)
	slave, got := openTerminal(t, 30, 10)

	if Play(context.Background(), slave, "1.0.0") {
		t.Fatal("Play drew on a 30x10 terminal")
	}
	time.Sleep(50 * time.Millisecond)
	if got.String() != "" {
		t.Fatalf("wrote %q", got.String())
	}
}

func TestOnATerminalTheOffSwitchesStopTheBanner(t *testing.T) {
	for _, name := range []string{"CI", "NO_COLOR", "CAPSTAN_NO_BANNER"} {
		t.Run(name, func(t *testing.T) {
			quietEnv(t)
			t.Setenv(name, "1")
			slave, got := openTerminal(t, 100, 40)

			if Play(context.Background(), slave, "1.0.0") {
				t.Fatalf("Play drew with %s set", name)
			}
			time.Sleep(50 * time.Millisecond)
			if got.String() != "" {
				t.Fatalf("wrote %q", got.String())
			}
		})
	}
}

type countingWriter struct{ writes []string }

func (c *countingWriter) Write(p []byte) (int, error) {
	c.writes = append(c.writes, string(p))

	return len(p), nil
}

func TestEachFrameIsOneSynchronizedWriteAtAbsoluteRowsWhenTheCursorRowIsKnown(t *testing.T) {
	p, _, keys := newPlayer(4, nil)
	keys.row = 10
	w := &countingWriter{}
	p.out = w

	p.run(context.Background())

	if len(w.writes) != 1+3+1 {
		t.Fatalf("%d writes, want the first frame, 3 redraws and the cursor show: %q", len(w.writes), w.writes)
	}
	for _, frame := range w.writes[1:4] {
		if !strings.HasPrefix(frame, "\x1b[?2026h\x1b7\x1b[8;1H") || !strings.HasSuffix(frame, "\x1b8\x1b[?2026l") {
			t.Errorf("frame not saved, positioned at row 8 and synchronized: %q", frame)
		}
		if !strings.Contains(frame, "\x1b[9;1H") || strings.Contains(frame, "\x1b[2A") {
			t.Errorf("frame does not use absolute rows: %q", frame)
		}
	}
}

func TestWithoutACursorRowFramesGoBackUpTheRowsInsteadOfPositioning(t *testing.T) {
	p, out, _ := newPlayer(3, nil)

	p.run(context.Background())

	if strings.Contains(out.String(), ";1H") || strings.Count(out.String(), "\x1b[2A") != 2 {
		t.Errorf("want two relative redraws and no absolute rows: %q", out.String())
	}
}

func TestTheFirstFramePrintsLineByLineSoItScrollsAtTheBottomOfTheScreen(t *testing.T) {
	p, _, _ := newPlayer(3, nil)
	w := &countingWriter{}
	p.out = w

	p.run(context.Background())

	if first := w.writes[0]; !strings.HasPrefix(first, "\x1b[?25l") || strings.Count(first, "\n") != 2 || strings.Contains(first, ";1H") {
		t.Errorf("first frame is %q, want hidden cursor and one newline per row", first)
	}
}

func lastFrameText(t *testing.T, d Drawing, version string) string {
	t.Helper()
	rows := Rows(d, len(d.Frames)-1, Taglines[0], version)

	return terminal.StripEscapes(strings.Join(rows, "\n"))
}

func TestAVersionOfTwentyCharactersIsNeverCutAtAnySize(t *testing.T) {
	drawings, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	version := "v1.22.333-rc.4444.55"
	for _, d := range drawings {
		t.Run(fmt.Sprintf("%dx%d", d.Cols, d.Rows), func(t *testing.T) {
			text := lastFrameText(t, d, version)

			if !strings.Contains(text, "Capstan "+version) {
				t.Fatalf("version cut in\n%s", text)
			}
			for row := range strings.SplitSeq(text, "\n") {
				row = strings.TrimPrefix(row, "│  ")
				if i := strings.Index(row, "Capstan"); i >= 0 && (i < 1 || utf8.RuneCountInString(row[:i])+len("Capstan "+version)+1 > d.Cols) {
					t.Fatalf("no air cell around %q in a %d wide drawing", row, d.Cols)
				}
			}
		})
	}
}

func TestAGoPseudoVersionShowsAsItsBaseWithDev(t *testing.T) {
	drawings, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	text := lastFrameText(t, drawings[0], "v0.1.11-0.20261216101112-abcdef123456")

	if !strings.Contains(text, "Capstan v0.1.11-dev") || strings.Contains(text, "2026") {
		t.Fatalf("got\n%s", text)
	}
}

func TestAReleaseVersionIsShownAsItIs(t *testing.T) {
	drawings, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	if text := lastFrameText(t, drawings[0], "v0.1.11"); !strings.Contains(text, "Capstan v0.1.11") || strings.Contains(text, "-dev") {
		t.Fatalf("got\n%s", text)
	}
}

func TestAPanicWhileDrawingStillRestoresTheTerminalAndTheCursor(t *testing.T) {
	p, out, keys := newPlayer(10, func(int) bool { panic("boom") })

	func() {
		defer func() { _ = recover() }()
		p.run(context.Background())
	}()

	if !keys.closed || !strings.HasSuffix(out.String(), "\x1b[?25h") {
		t.Errorf("terminal state or cursor not restored: closed=%v out=%q", keys.closed, out.String())
	}
}
