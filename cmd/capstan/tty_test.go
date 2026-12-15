package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/gkampitakis/go-snaps/snaps"
)

type ttyAnswer struct {
	after string
	keys  string
}

type ttyRun struct {
	cols    uint16
	env     []string
	answers []ttyAnswer
}

var (
	ttyTimes   = regexp.MustCompile(`\d+(\.\d+)?(ms|s|m\d+s)\b`)
	ttyVersion = regexp.MustCompile(`(?m)^(v\S+|dev)$`)
)

func ttyEnv(extra ...string) []string {
	env := []string{"TERM=xterm-256color", "GOWORK=off", skipUpdateCheckEnv + "=1"}
	for _, name := range []string{"PATH", "HOME", "TMPDIR", "GOPATH", "GOCACHE", "GOMODCACHE", "GOFLAGS", "GOPROXY", "XDG_CACHE_HOME"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}

	return append(env, extra...)
}

type screen struct {
	rows     [][]rune
	row, col int
}

func (s *screen) put(r rune) {
	for len(s.rows) <= s.row {
		s.rows = append(s.rows, nil)
	}
	for len(s.rows[s.row]) <= s.col {
		s.rows[s.row] = append(s.rows[s.row], ' ')
	}
	s.rows[s.row][s.col] = r
	s.col++
}

func (s *screen) erase(mode int, line bool) {
	for len(s.rows) <= s.row {
		s.rows = append(s.rows, nil)
	}
	switch {
	case line && mode == 0 && s.col < len(s.rows[s.row]):
		s.rows[s.row] = s.rows[s.row][:s.col]
	case line && mode != 0:
		s.rows[s.row] = nil
	case !line && mode == 0:
		s.erase(0, true)
		s.rows = s.rows[:s.row+1]
	case !line:
		s.rows = s.rows[:0]
		s.row, s.col = 0, 0
	}
}

func (s *screen) csi(params string, final rune) {
	n := 1
	if v, err := strconv.Atoi(params); err == nil {
		n = v
	}
	mode, _ := strconv.Atoi(params)
	switch final {
	case 'A':
		s.row = max(0, s.row-n)
	case 'B':
		s.row += n
	case 'C':
		s.col += n
	case 'D':
		s.col = max(0, s.col-n)
	case 'G':
		s.col = max(0, n-1)
	case 'K':
		s.erase(mode, true)
	case 'J':
		s.erase(mode, false)
	}
}

func (s *screen) escape(in []rune, i int) int {
	if i+1 >= len(in) {
		return i
	}
	j := i + 2
	switch in[i+1] {
	case '[':
		for j < len(in) && (in[j] < 0x40 || in[j] > 0x7e) {
			j++
		}
		if j < len(in) {
			s.csi(string(in[i+2:j]), in[j])
		}
	case ']':
		for j < len(in) && in[j] != 0x07 && in[j] != 0x1b {
			j++
		}
		if j < len(in) && in[j] == 0x1b {
			j++
		}
	default:
		return i + 1
	}

	return j
}

func finalScreen(raw string) string {
	var s screen
	in := []rune(raw)
	for i := 0; i < len(in); i++ {
		switch r := in[i]; {
		case r == '\r':
			s.col = 0
		case r == '\n':
			s.row++
		case r == 0x1b:
			i = s.escape(in, i)
		case r >= ' ':
			s.put(r)
		}
	}
	lines := make([]string, len(s.rows))
	for i, row := range s.rows {
		lines[i] = strings.TrimRight(string(row), " ")
	}

	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}

type capture struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.buf.Write(p)
}

func (c *capture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.buf.String()
}

func runInTerminal(t *testing.T, dir string, run ttyRun, args ...string) string {
	screen, _ := runInTerminalRaw(t, dir, run, args...)

	return screen
}

func runInTerminalRaw(t *testing.T, dir string, run ttyRun, args ...string) (screen, raw string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a pseudo-terminal needs a Unix system")
	}
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	cmd.Env = run.env
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 30, Cols: run.cols})
	if err != nil {
		t.Skipf("cannot open a pseudo-terminal: %v", err)
	}
	defer func() { _ = tty.Close() }()

	var out capture
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		_, _ = io.Copy(&out, tty)
	}()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.After(60 * time.Second)
	fail := func(reason string) {
		_ = cmd.Process.Kill()
		t.Fatalf("%s, output so far:\n%s", reason, finalScreen(out.String()))
	}
	waitFor := func(reason string, done func() bool) {
		for !done() {
			select {
			case <-deadline:
				fail(reason)
			case <-time.After(20 * time.Millisecond):
			}
		}
	}

	for _, answer := range run.answers {
		waitFor("prompt "+answer.after+" never appeared", func() bool { return strings.Contains(out.String(), answer.after) })
		time.Sleep(100 * time.Millisecond)
		before := out.String()
		if _, err := tty.WriteString(answer.keys); err != nil {
			t.Fatalf("answer %q: %v", answer.keys, err)
		}
		waitFor("no reaction to answer "+answer.keys, func() bool { return out.String() != before })
	}

	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("capstan failed: %v\n%s", err, finalScreen(out.String()))
		}
	case <-deadline:
		fail("capstan did not exit")
	}
	<-drained

	return finalScreen(out.String()), out.String()
}

func matchScreen(t *testing.T, screen string) {
	t.Helper()
	screen = ttyTimes.ReplaceAllString(screen, "<time>")
	snaps.WithConfig(snaps.Raw(), snaps.Filename("tty_test")).MatchSnapshot(t, ttyVersion.ReplaceAllString(screen, "<version>"))
}

func TestTTYBareCapstanShowsTheBannerThenTheCommands(t *testing.T) {
	screen := runInTerminal(t, t.TempDir(), ttyRun{cols: 100, env: ttyEnv()})

	matchScreen(t, screen)
}

func TestTTYANarrowTerminalHidesTheBanner(t *testing.T) {
	screen := runInTerminal(t, t.TempDir(), ttyRun{cols: 20, env: ttyEnv()}, "list")

	matchScreen(t, screen)
}

func TestTTYListAtFiftyColumnsWrapsTheDescriptionInsideTheTable(t *testing.T) {
	screen := runInTerminal(t, t.TempDir(), ttyRun{cols: 50, env: ttyEnv()}, "list")

	matchScreen(t, screen)
}

func TestTTYListAtThirtyColumnsPrintsPlainLines(t *testing.T) {
	screen := runInTerminal(t, t.TempDir(), ttyRun{cols: 30, env: ttyEnv()}, "list")

	matchScreen(t, screen)
}

func TestTTYNewShowsTheBannerTheTimedStepsAndTheBoxedNextSteps(t *testing.T) {
	t.Parallel()
	run := ttyRun{cols: 80, env: ttyEnv("OPERATOR_CLI_SOURCE=" + fakeSource(t))}

	screen := runInTerminal(t, t.TempDir(), run, "new", "demo",
		"--module=example.com/demo", "--group=demo.acme.io", "--resource=", "--kind=false")

	matchScreen(t, screen)
}

func TestTTYNewAsksEachQuestionAndTakesTheKeystrokes(t *testing.T) {
	t.Parallel()
	run := ttyRun{
		cols: 80,
		env:  ttyEnv("OPERATOR_CLI_SOURCE=" + fakeSource(t)),
		answers: []ttyAnswer{
			{"Go module path", "example.com/demo\r"},
			{"API group", "demo.acme.io\r"},
			{"First resource kind", "\r"},
			{"Create the kind cluster", "n\r"},
		},
	}

	screen := runInTerminal(t, t.TempDir(), run, "new", "demo")

	matchScreen(t, screen)
}

func TestTTYASlowStepShowsASpinnerThenItsFinalLine(t *testing.T) {
	t.Parallel()
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go on the path")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\n[ \"$1\" = mod ] && sleep 1.5\nexec " + realGo + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	env := ttyEnv("OPERATOR_CLI_SOURCE=" + fakeSource(t))
	for i, entry := range env {
		if after, ok0 := strings.CutPrefix(entry, "PATH="); ok0 {
			env[i] = "PATH=" + bin + string(os.PathListSeparator) + after
		}
	}

	screen, raw := runInTerminalRaw(t, t.TempDir(), ttyRun{cols: 80, env: env}, "new", "demo",
		"--module=example.com/demo", "--group=demo.acme.io", "--resource=", "--kind=false")

	if !regexp.MustCompile(`[◒◐◓◑]\x1b\[0m Resolving modules`).MatchString(raw) {
		t.Errorf("the slow step shows no spinner:\n%s", screen)
	}
	if !regexp.MustCompile(`(?m)^◆ Resolving modules  <time>$`).MatchString(ttyTimes.ReplaceAllString(screen, "<time>")) {
		t.Errorf("the slow step has no final line:\n%s", screen)
	}
}
