package operator

import (
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestRunPortFlagsOverrideOnlyWhatIsGiven(t *testing.T) {
	ctx, err := runContext(t.Context(), []string{"--metrics-port=9000", "--health-port", "0"})
	if err != nil {
		t.Fatal(err)
	}

	got := servedPorts(ctx)

	if want := (ports{metrics: 9000, health: 0, webhook: 9443, debug: 8082}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestRunWithoutPortFlagsKeepsTheDefaults(t *testing.T) {
	ctx, err := runContext(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	if got := servedPorts(ctx); got != defaultPorts() {
		t.Fatalf("got %+v", got)
	}
}

func TestRunPortFlagsRejectANegativeOrTooLargePort(t *testing.T) {
	for _, arg := range []string{"--metrics-port=-1", "--webhook-port=70000", "--health-port=abc"} {
		if _, err := runContext(t.Context(), []string{arg}); err == nil {
			t.Fatalf("%s accepted", arg)
		}
	}
}

func TestPortZeroTurnsTheServersOff(t *testing.T) {
	ctx := withPorts(t.Context(), ports{})

	m := managerOptions(ctx, Options{Name: "caches"})

	if m.Metrics.BindAddress != "0" || servedPorts(ctx).health != 0 {
		t.Fatalf("metrics=%q health=%d", m.Metrics.BindAddress, servedPorts(ctx).health)
	}
	if _, serving := listenerFrom(ctx); serving {
		t.Fatal("webhook server still on")
	}
}

func TestGivenPortsReachTheManagerAndTheWebhookListener(t *testing.T) {
	ctx := withPorts(t.Context(), ports{metrics: 9100, health: 9101, webhook: 9102})

	m := managerOptions(ctx, Options{Name: "caches"})
	l, serving := listenerFrom(ctx)

	if m.Metrics.BindAddress != ":9100" || servedPorts(ctx).health != 9101 || !serving || l.Port != 9102 {
		t.Fatalf("metrics=%q health=%d listener=%+v", m.Metrics.BindAddress, servedPorts(ctx).health, l)
	}
}

func TestAPortInUseShowsTheCommandAsTypedAndTheSameCommandWithAFreePort(t *testing.T) {
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	port := l.Addr().(*net.TCPAddr).Port

	typed := []string{"run", "--local", "--health-port=" + strconv.Itoa(port)}
	defer func(old func() []string) { commandLine = old }(commandLine)
	commandLine = func() []string { return typed }

	err = checkPorts(ports{health: port}, false)

	lines := strings.Split(renderedText(err), "\n")
	wantHead := []string{
		"error: port " + strconv.Itoa(port) + " is in use",
		"  --> capstan run --local --health-port=" + strconv.Itoa(port),
		"   |",
		"   = note: another program listens on port " + strconv.Itoa(port) + ", so --health-port cannot use it",
	}
	if len(lines) != 6 || !slices.Equal(lines[:4], wantHead) {
		t.Fatalf("got:\n%s", strings.Join(lines, "\n"))
	}
	if !strings.HasPrefix(lines[4], "   = help: run the same command with a free port: capstan run --local --health-port=") || strings.Contains(lines[4], "--health-port="+strconv.Itoa(port)) {
		t.Fatalf("help = %q", lines[4])
	}
}

func TestAnOffPortIsNotChecked(t *testing.T) {
	if err := checkPorts(ports{}, true); err != nil {
		t.Fatal(err)
	}
}

func TestLocalRunWithOneRunPortFlagKeepsTheDefaultsOfTheOthers(t *testing.T) {
	ctx, err := runContext(t.Context(), []string{"--local", "--health-port=18081"})
	if err != nil {
		t.Fatal(err)
	}

	got := servedPorts(ctx)

	if want := (ports{metrics: 8080, health: 18081, webhook: 9443, debug: 8082}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestLocalRunWithoutPortFlagsServesNoPort(t *testing.T) {
	ctx, err := runContext(t.Context(), []string{"--local"})
	if err != nil {
		t.Fatal(err)
	}

	if got := servedPorts(ctx); got != (ports{}) {
		t.Fatalf("got %+v", got)
	}
}

func TestLocalRunWithACertDirAndAPortFlagServesTheWebhookOnItsDefaultPort(t *testing.T) {
	ctx, err := runContext(t.Context(), []string{"--local", "--webhook-cert-dir=certs", "--metrics-port=0"})
	if err != nil {
		t.Fatal(err)
	}

	l, serving := listenerFrom(ctx)

	if !serving || l.Port != 9443 || l.CertDir != "certs" {
		t.Fatalf("listener=%+v serving=%v", l, serving)
	}
}

func TestRunAcceptsAPortFlagWithAnEqualsSignAndWithASpace(t *testing.T) {
	for _, args := range [][]string{{"--debug-port=9000"}, {"--debug-port", "9000"}} {
		ctx, err := runContext(t.Context(), args)

		if err != nil || servedPorts(ctx).debug != 9000 {
			t.Errorf("%v: debug=%d err=%v", args, servedPorts(ctx).debug, err)
		}
	}
}
