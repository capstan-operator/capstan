package main

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/capstan-operator/capstan/internal/diag"
)

func fakeProject(t *testing.T, module string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "orders")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	gomod := "module " + module + "\n\ngo 1.27\n\nrequire " + frameworkModule + " v0.0.0\n"
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(gomod), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestDevFlagsDefaultToMetricsOnHealthOffWebhookOnDebugLeftToTheCommand(t *testing.T) {
	opts, err := parseDevFlags(nil)

	if err != nil || opts != (devOptions{metricsPort: 8080, healthPort: 0, webhookPort: 9443}) {
		t.Fatalf("opts=%+v err=%v", opts, err)
	}
}

func TestDevFlagsTakeThePortsTheClusterAndYes(t *testing.T) {
	opts, err := parseDevFlags([]string{"--metrics-port=9000", "--health-port", "9001", "--webhook-port=0", "--kubeconfig=kc", "--context", "work", "--yes"})

	want := devOptions{metricsPort: 9000, healthPort: 9001, webhookPort: 0, kubeconfig: "kc", context: "work", yes: true}
	if err != nil || opts != want {
		t.Fatalf("opts=%+v err=%v", opts, err)
	}
}

func TestDevFlagsRejectABadPortAndAStrayArgument(t *testing.T) {
	for _, args := range [][]string{{"--metrics-port=70000"}, {"--health-port=-1"}, {"--nope"}, {"--delete"}, {"extra"}} {
		if _, err := parseDevFlags(args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestAirGetsThePortFlagsForRunAndReappliesTheCRDsAfterEachBuild(t *testing.T) {
	args := airArgs(devOptions{metricsPort: 9000, healthPort: 0, webhookPort: 0, debugPort: 7000})

	if args[0] != "run" || args[1] != "github.com/air-verse/air@v1.67.5" {
		t.Fatalf("args = %v", args)
	}
	i := slices.Index(args, "--build.args_bin")
	if i < 0 || args[i+1] != "run,--local,--metrics-port=9000,--health-port=0,--webhook-port=0,--debug-port=7000" {
		t.Fatalf("args = %v", args)
	}
	if k := slices.Index(args, "--misc.startup_banner"); k < 0 || args[k+1] != "" {
		t.Fatalf("air prints its banner: %v", args)
	}
	j := slices.Index(args, "--build.cmd")
	if j < 0 || !strings.HasSuffix(args[j+1], "&& bin/air/operator install") {
		t.Fatalf("args = %v", args)
	}
}

func writeKubeconfig(t *testing.T, dir, current string, contexts map[string]string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("apiVersion: v1\nkind: Config\ncurrent-context: " + current + "\nclusters:\n")
	for name, server := range contexts {
		b.WriteString("- name: c-" + name + "\n  cluster:\n    server: " + server + "\n")
	}
	b.WriteString("users:\n- name: u\n  user:\n    token: t\ncontexts:\n")
	for name := range contexts {
		b.WriteString("- name: " + name + "\n  context:\n    cluster: c-" + name + "\n    user: u\n")
	}
	path := filepath.Join(dir, "kc")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTheFlagWinsOverTheEnvironmentWhichWinsOverTheHomeDefault(t *testing.T) {
	home, envDir, flagDir := t.TempDir(), t.TempDir(), t.TempDir()
	_ = os.MkdirAll(filepath.Join(home, ".kube"), 0o755)
	_ = os.Rename(writeKubeconfig(t, home, "home", map[string]string{"home": "https://home:6443"}), filepath.Join(home, ".kube", "config"))
	envFile := writeKubeconfig(t, envDir, "env", map[string]string{"env": "https://env:6443"})
	flagFile := writeKubeconfig(t, flagDir, "flag", map[string]string{"flag": "https://flag:6443"})

	cases := []struct{ name, flag, env, want string }{
		{"flag", flagFile, envFile, "flag"},
		{"env", "", envFile, "env"},
		{"default", "", "", "home"},
	}
	for _, c := range cases {
		got, err := resolveCluster(c.flag, "", c.env, home)
		if err != nil || got.context != c.want {
			t.Errorf("%s: context=%q err=%v", c.name, got.context, err)
		}
	}
}

func TestTheContextFlagPicksAnotherContextAndItsServer(t *testing.T) {
	file := writeKubeconfig(t, t.TempDir(), "a", map[string]string{"a": "https://a:6443", "b": "https://b:6443"})

	got, err := resolveCluster(file, "b", "", "")

	if err != nil || got.context != "b" || got.server != "https://b:6443" {
		t.Fatalf("got %+v err=%v", got, err)
	}
}

func TestAnUnknownContextAndAMissingFileAreErrors(t *testing.T) {
	file := writeKubeconfig(t, t.TempDir(), "a", map[string]string{"a": "https://a:6443"})

	if _, err := resolveCluster(file, "nope", "", ""); err == nil || !strings.Contains(err.Error(), `"nope"`) {
		t.Errorf("unknown context: %v", err)
	}
	if _, err := resolveCluster(filepath.Join(t.TempDir(), "missing"), "", "", ""); err == nil {
		t.Error("missing file accepted")
	}
}

func TestTheWrittenKubeconfigHoldsOnlyTheChosenContext(t *testing.T) {
	file := writeKubeconfig(t, t.TempDir(), "a", map[string]string{"a": "https://a:6443", "b": "https://b:6443"})
	got, _ := resolveCluster(file, "b", "", "")
	out := filepath.Join(t.TempDir(), "bin", "dev", "kubeconfig")

	if err := got.write(out); err != nil {
		t.Fatal(err)
	}

	again, err := resolveCluster(out, "", "", "")
	if err != nil || again.context != "b" || len(again.config.Contexts) != 1 {
		t.Fatalf("got %+v err=%v", again, err)
	}
}

func TestOnlyLocalAddressesAndKindContextsSkipTheQuestion(t *testing.T) {
	cases := []struct {
		context, server string
		local           bool
	}{
		{"x", "https://localhost:6443", true},
		{"x", "https://127.0.0.1:52000", true},
		{"x", "https://[::1]:6443", true},
		{"x", "https://host.docker.internal:6443", true},
		{"x", "https://k8s.orb.local:6443", true},
		{"kind-prod", "https://10.0.0.5:6443", false},
		{"x", "https://203.0.113.9:6443", false},
		{"x", "https://api.example.com", false},
		{"x", "https://localhost.example.com", false},
		{"prod-kind", "https://10.0.0.5:6443", false},
		{"x", "::bad", false},
	}
	for _, c := range cases {
		if got := (cluster{context: c.context, server: c.server}).isLocal(); got != c.local {
			t.Errorf("%s %s: got %v", c.context, c.server, got)
		}
	}
}

func TestARemoteClusterWithoutATerminalAndWithoutYesIsRefusedNamingYes(t *testing.T) {
	remote := cluster{context: "work", server: "https://api.example.com"}

	err := confirmCluster(remote, false, strings.NewReader("y\n"), io.Discard, false)

	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("err = %v", err)
	}
}

func TestYesSkipsTheQuestion(t *testing.T) {
	var out bytes.Buffer

	err := confirmCluster(cluster{context: "work", server: "https://api.example.com"}, true, strings.NewReader(""), &out, false)

	if err != nil || out.Len() != 0 {
		t.Fatalf("err=%v out=%q", err, out.String())
	}
}

func TestALocalClusterIsNeverAsked(t *testing.T) {
	var out bytes.Buffer

	err := confirmCluster(cluster{context: "kind-dev", server: "https://127.0.0.1:1"}, false, strings.NewReader(""), &out, true)

	if err != nil || out.Len() != 0 {
		t.Fatalf("err=%v out=%q", err, out.String())
	}
}

func TestOnATerminalARemoteClusterIsAskedAndOnlyYesGoesOn(t *testing.T) {
	remote := cluster{context: "work", server: "https://api.example.com"}
	for answer, ok := range map[string]bool{"y\n": true, "Y\n": true, "n\n": false, "\n": false, "": false} {
		var out bytes.Buffer

		err := confirmCluster(remote, false, strings.NewReader(answer), &out, true)

		if (err == nil) != ok || !strings.Contains(out.String(), "Apply CRDs to work (https://api.example.com)? [y/N]") {
			t.Errorf("answer %q: err=%v out=%q", answer, err, out.String())
		}
	}
}

func TestDevPrintsTheClusterLineThenRefusesARemoteClusterBeforeBuilding(t *testing.T) {
	root := fakeProject(t, "orders")
	file := writeKubeconfig(t, t.TempDir(), "work", map[string]string{"work": "https://api.example.com"})

	out, code := operatorIn(t, root, []string{"KUBECONFIG=" + file}, "dev", "--metrics-port=0", "--webhook-port=0")

	if code != 1 || !strings.Contains(out, "cluster: work (https://api.example.com)") || !strings.Contains(out, "--yes") {
		t.Fatalf("got %d: %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(root, "bin")); err == nil {
		t.Error("something was built or written before the answer")
	}
}

func TestADebugPortOfZeroIsGivenAndTurnsTheServerOff(t *testing.T) {
	opts, err := parseDevFlags([]string{"--debug-port=0"})

	if err != nil || !opts.debugGiven || opts.debugPort != 0 {
		t.Fatalf("opts=%+v err=%v", opts, err)
	}
}

func TestTheDebugPortOfTheLocalOperatorIsRecordedForExplain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bin", "dev", "health")

	err := recordDebugPort(path, 8123)

	data, _ := os.ReadFile(path)
	if err != nil || string(data) != "8123\n" {
		t.Fatalf("err=%v file=%q", err, data)
	}
}

func TestADebugPortOfZeroRemovesTheStaleRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "health")
	if err := os.WriteFile(path, []byte("8123\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := recordDebugPort(path, 0)

	if _, statErr := os.Stat(path); err != nil || !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("err=%v stat=%v", err, statErr)
	}
	if err := recordDebugPort(path, 0); err != nil {
		t.Fatalf("a missing record is not an error: %v", err)
	}
}

func TestTheFreePortCanBeListenedOn(t *testing.T) {
	port, err := freePort()
	if err != nil || port <= 0 {
		t.Fatalf("port=%d err=%v", port, err)
	}

	l, err := net.Listen("tcp", ":"+strconv.Itoa(port))

	if err != nil {
		t.Fatalf("the port is taken: %v", err)
	}
	_ = l.Close()
}

func TestAirShutdownLinesAreHiddenOnlyAfterShutdownStarts(t *testing.T) {
	var out bytes.Buffer
	filter := &airShutdownFilter{out: &out}
	lines := "deleting a.txt\nsee you again~\nreconciled\n"
	shutdown := "\x1b[33m[12:00:01] cleaning...\x1b[0m\ndeleting /tmp/x/bin/air\nsee you again~\ndeleting the stale pod\nreconciled\n"

	_, _ = filter.Write([]byte(lines))
	filter.hideShutdown()
	_, _ = filter.Write([]byte(shutdown))

	want := lines + "deleting the stale pod\nreconciled\n"
	if out.String() != want {
		t.Errorf("filtered output = %q, want %q", out.String(), want)
	}
}

func TestAKubeconfigWithoutAContextSaysNoClusterIsReachableAndOffersTheFlags(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := resolveCluster(file, "", "", "")

	var out strings.Builder
	diag.Render(&out, err, false)
	matchSnapshot(t, out.String())
}

func TestADevFlagThatDoesNotExistIsAnErrorLineWithTheUsageAsItsHelp(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "dev", "--nope")

	if code != 2 {
		t.Fatalf("code=%d", code)
	}
	matchSnapshot(t, out[strings.Index(out, "error:"):])
}

func TestNewWithoutANameIsAnErrorLineWithTheUsageAsItsHelp(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "new")

	if code != 1 {
		t.Fatalf("code=%d", code)
	}
	matchSnapshot(t, out[strings.Index(out, "error:"):])
}

func TestDevExitsWithThePortInUseDiagnosticBeforeTouchingAnythingWhenAPortIsTaken(t *testing.T) {
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	root := fakeProject(t, "orders")

	out, code := operatorIn(t, root, nil, "dev", "--health-port="+port, "--metrics-port=0", "--webhook-port=0")

	if code != 1 || !strings.Contains(out, "port "+port+" is in use") || !strings.Contains(out, "--health-port") {
		t.Fatalf("got %d: %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(root, "bin")); err == nil {
		t.Error("something was built or written before the port check")
	}
}
