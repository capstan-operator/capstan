package main

import (
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/capstan-operator/capstan/internal/diag"
)

type fakeDocker struct {
	reachable map[string]bool
	gateways  string
	calls     []string
}

func (f *fakeDocker) run(name string, args ...string) (string, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	switch {
	case slices.Contains(args, "exec"):
		host := args[len(args)-2]
		if f.reachable[host] {
			return "", nil
		}

		return "", errors.New("exit status 1")
	case slices.Contains(args, "network"):
		return f.gateways, nil
	}

	return "", errors.New("unexpected " + name)
}

func TestTheKindNodeIsTheControlPlaneOfTheContextCluster(t *testing.T) {
	node, ok := kindNodeOf("kind-orders")
	if !ok || node != "orders-control-plane" {
		t.Fatalf("node=%q ok=%v", node, ok)
	}
	for _, context := range []string{"work", "kind-", "orbstack"} {
		if _, ok := kindNodeOf(context); ok {
			t.Errorf("%q taken for a kind cluster", context)
		}
	}
}

func TestTheDockerDesktopNameIsPreferredWhenTheNodeReachesIt(t *testing.T) {
	docker := &fakeDocker{reachable: map[string]bool{"host.docker.internal": true, "172.18.0.1": true}, gateways: "172.18.0.1 "}

	host, err := webhookHost(docker.run, "orders-control-plane", 9443)

	if err != nil || host != "host.docker.internal" {
		t.Fatalf("host=%q err=%v", host, err)
	}
	if len(docker.calls) != 1 {
		t.Errorf("calls = %v", docker.calls)
	}
}

func TestTheGatewayOfTheKindNetworkIsUsedWhenTheDockerDesktopNameFails(t *testing.T) {
	docker := &fakeDocker{reachable: map[string]bool{"172.18.0.1": true}, gateways: "fc00:f853::1 172.18.0.1 "}

	host, err := webhookHost(docker.run, "orders-control-plane", 9443)

	if err != nil || host != "172.18.0.1" {
		t.Fatalf("host=%q err=%v", host, err)
	}
}

func TestTheNodeIsAskedToReachTheHostAndPortFromInsideTheContainer(t *testing.T) {
	docker := &fakeDocker{reachable: map[string]bool{"host.docker.internal": true}}

	nodeReaches(docker.run, "orders-control-plane", "host.docker.internal", 9443)

	want := "docker exec orders-control-plane timeout 3 bash -c exec 3<>/dev/tcp/$0/$1 host.docker.internal 9443"
	if len(docker.calls) != 1 || docker.calls[0] != want {
		t.Fatalf("calls = %q, want %q", docker.calls, want)
	}
}

func TestWhenNothingIsReachableTheErrorNamesTheNodePortAndEveryNameTried(t *testing.T) {
	docker := &fakeDocker{gateways: "172.18.0.1 "}

	_, err := webhookHost(docker.run, "orders-control-plane", 9443)

	for _, want := range []string{"orders-control-plane", "9443", "host.docker.internal", "172.18.0.1"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
	matchSnapshot(t, renderedText(err))
}

func TestANetworkWithoutAnIPv4GatewayIsReported(t *testing.T) {
	docker := &fakeDocker{gateways: "fc00:f853::1 "}

	if _, err := kindGateway(docker.run); err == nil {
		t.Fatal("no error")
	}
}

func TestAWebhookURLBracketsAnIPv6Host(t *testing.T) {
	if got := webhookURL("fc00::1", 9443); got != "https://[fc00::1]:9443" {
		t.Errorf("url = %q", got)
	}
	if got := webhookURL("host.docker.internal", 9443); got != "https://host.docker.internal:9443" {
		t.Errorf("url = %q", got)
	}
}

func TestAirInstallsAndRunsWithTheWebhookURLAndCertificateFolder(t *testing.T) {
	opts := devOptions{metricsPort: 8080, webhookPort: 9443, webhookURL: "https://host.docker.internal:9443", webhookDir: "bin/dev/webhooks"}

	args := airArgs(opts)

	i := slices.Index(args, "--build.args_bin")
	if !strings.HasSuffix(args[i+1], ",--webhook-cert-dir=bin/dev/webhooks") {
		t.Errorf("run args = %q", args[i+1])
	}
	j := slices.Index(args, "--build.cmd")
	want := "&& bin/air/operator install --webhook-url=https://host.docker.internal:9443 --webhook-cert-dir=bin/dev/webhooks"
	if !strings.HasSuffix(args[j+1], want) {
		t.Errorf("build cmd = %q", args[j+1])
	}
}

func TestTheOperatorAnswersWhetherItHasWebhooksOnItsLastLine(t *testing.T) {
	for out, want := range map[string]bool{"true": true, "log line\nfalse": false, "noise\ntrue": true} {
		run := func(string, ...string) (string, error) { return out, nil }

		got, err := hasWebhooks(run, "bin/app")

		if err != nil || got != want {
			t.Errorf("%q: got=%v err=%v", out, got, err)
		}
	}
}

func TestDetectionListensOnTheWebhookPortWhileTheNodeIsAsked(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	port := listener.Addr().(*net.TCPAddr).Port
	run := func(_ string, _ ...string) (string, error) {
		conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			return "", err
		}

		return "", conn.Close()
	}

	host, err := detectWebhookHostOn(listener, run, "orders-control-plane", port)

	if err != nil || host != "host.docker.internal" {
		t.Fatalf("host=%q err=%v", host, err)
	}
}

func TestAWebhookPortThatIsInUseIsRefusedNamingTheFlag(t *testing.T) {
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()

	_, err = detectWebhookHost((&fakeDocker{}).run, "orders-control-plane", l.Addr().(*net.TCPAddr).Port)

	var out strings.Builder
	diag.Render(&out, err, false)
	if got := out.String(); !strings.HasPrefix(got, "error: port "+strconv.Itoa(l.Addr().(*net.TCPAddr).Port)+" is in use\n") || !strings.Contains(got, "= help: run the same command with a free port: capstan ") || !strings.Contains(got, "--webhook-port=") {
		t.Fatalf("got:\n%s", got)
	}
}
