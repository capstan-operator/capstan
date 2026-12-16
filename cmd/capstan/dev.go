package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/term"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/internal/ui"
)

const airPackage = "github.com/air-verse/air@v1.67.5"

const devDebugFile = "health"

type devOptions struct {
	metricsPort int
	healthPort  int
	debugPort   int
	debugGiven  bool
	webhookPort int
	kubeconfig  string
	context     string
	yes         bool
	webhookURL  string
	webhookDir  string
}

func newDevCommand(opts *devOptions, run func()) *cobra.Command {
	*opts = devOptions{metricsPort: 8080, healthPort: 0, webhookPort: 9443}
	cmd := &cobra.Command{
		Use:   "dev",
		Short: "Run the operator against a cluster",
		Long: `Run the operator against a cluster from your kubeconfig, and rebuild it when you save a Go file.
Apply the CRDs to the cluster first. On a cluster that is not local, ask before, unless --yes is given.`,
		Example: `  capstan dev
  KUBECONFIG=bin/kubeconfig capstan dev
  capstan dev --context=kind-hello --webhook-port=0`,
		Args: func(cmd *cobra.Command, args []string) error {
			return usageExit(checkDevArguments(opts, cmd, args))
		},
		Run: func(*cobra.Command, []string) { run() },
	}
	cmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return usageExit(diag.Usage(err.Error(), usageOf(cmd)))
	})
	fs := cmd.Flags()
	fs.IntVar(&opts.metricsPort, "metrics-port", opts.metricsPort, "port of the metrics server, 0 turns it off")
	fs.IntVar(&opts.healthPort, "health-port", opts.healthPort, "port of the health probes, 0 turns them off")
	fs.IntVar(&opts.webhookPort, "webhook-port", opts.webhookPort, "port of the webhook server, 0 turns it off")
	fs.IntVar(&opts.debugPort, "debug-port", opts.debugPort, "port of the explain endpoints, defaults to a free port")
	fs.StringVar(&opts.kubeconfig, "kubeconfig", "", "kubeconfig file to read the cluster from")
	fs.StringVar(&opts.context, "context", "", "context of the kubeconfig")
	fs.BoolVar(&opts.yes, "yes", false, "apply the CRDs to a cluster that is not local without asking")

	return cmd
}

func usageExit(err error) error {
	if err == nil {
		return nil
	}

	return &exitStatus{code: 2, err: err}
}

func checkDevArguments(opts *devOptions, cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return diag.Usage(fmt.Sprintf("unexpected argument %q", args[0]), usageOf(cmd))
	}
	opts.debugGiven = cmd.Flags().Changed("debug-port")
	for _, p := range []struct {
		name string
		port int
	}{{"metrics-port", opts.metricsPort}, {"health-port", opts.healthPort}, {"webhook-port", opts.webhookPort}, {"debug-port", opts.debugPort}} {
		if p.port < 0 || p.port > 65535 {
			return diag.Usage(fmt.Sprintf("--%s %d is not a port", p.name, p.port), usageOf(cmd))
		}
	}

	return nil
}

func parseDevFlags(args []string) (devOptions, error) {
	var opts devOptions
	err := execute(newDevCommand(&opts, func() {}), args)

	return opts, err
}

func runDevCommand(opts devOptions) int {
	rail := ui.StartRail(stdio())
	defer rail.Close()
	if err := runDev(opts); err != nil {
		rail.Close()
		fail(err)
		return 1
	}

	return 0
}

func runDev(opts devOptions) error {
	root, err := findRoot()
	if err != nil {
		return err
	}
	if err := checkDevPorts(opts, os.Args[1:]); err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	target, err := resolveCluster(opts.kubeconfig, opts.context, os.Getenv("KUBECONFIG"), home)
	if err != nil {
		return err
	}
	ui.Infof(stdio(), "cluster: %s (%s)", target.context, target.server)
	if err := confirmTarget(target, opts.yes); err != nil {
		return err
	}
	kubeconfig := filepath.Join(root, "bin", "dev", "kubeconfig")
	if err := target.write(kubeconfig); err != nil {
		return err
	}
	if !opts.debugGiven {
		if opts.debugPort, err = freePort(); err != nil {
			return err
		}
	}
	debugFile := filepath.Join(root, "bin", "dev", devDebugFile)
	if err := recordDebugPort(debugFile, opts.debugPort); err != nil {
		return err
	}
	defer func() { _ = os.Remove(debugFile) }()
	binary := filepath.Join(root, "bin", "app")
	if err := ui.Step(stdio(), "Building", func() error { return goBuild(root, binary) }); err != nil {
		return &diag.Diagnostic{
			Message: "build failed",
			Helps:   []string{"fix the compile errors above and run `capstan dev` again"},
		}
	}
	env := append(os.Environ(), "KUBECONFIG="+kubeconfig)
	if opts.webhookPort > 0 {
		if err := setUpWebhooks(&opts, target, binary, root); err != nil {
			return err
		}
	}
	if opts.webhookURL != "" {
		defer func() { _ = execIn(root, env, binary, "install", "--remove-webhooks") }()
	}
	if _, err := os.Stat(filepath.Join(root, ".air.toml")); err != nil {
		return &diag.Diagnostic{
			Message: "no .air.toml in the project root",
			Notes:   []string{"capstan dev rebuilds the operator with air, which reads .air.toml"},
			Helps:   []string{"copy .air.toml from a new project made with `capstan new <name>`"},
		}
	}
	if !inWorkspace(root) {
		env = append(env, "GOWORK=off")
	}

	ui.Current().Close()

	return runAir(root, env, airArgs(opts))
}

func confirmTarget(target cluster, yes bool) error {
	rail := ui.Current()
	if rail == nil || yes || target.isLocal() {
		return confirmCluster(target, yes, os.Stdin, os.Stdout, isTerminal(os.Stdin))
	}
	ok, err := rail.Confirm(context.Background(), fmt.Sprintf("Apply CRDs to %s (%s)?", target.context, target.server), false)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("cancelled")
	}

	return nil
}

type devPort struct {
	flag string
	port int
}

func checkDevPorts(opts devOptions, args []string) error {
	wanted := []devPort{{"metrics-port", opts.metricsPort}, {"health-port", opts.healthPort}, {"webhook-port", opts.webhookPort}}
	if opts.debugGiven {
		wanted = append(wanted, devPort{"debug-port", opts.debugPort})
	}
	for _, w := range wanted {
		if w.port <= 0 {
			continue
		}
		l, err := net.Listen("tcp", ":"+strconv.Itoa(w.port))
		if err != nil {
			return diag.PortInUse(args, w.port, w.flag)
		}
		_ = l.Close()
	}

	return nil
}

func setUpWebhooks(opts *devOptions, target cluster, binary, root string) error {
	has, err := hasWebhooks(runIn(root), binary)
	if err != nil || !has {
		return err
	}
	node, ok := kindNodeOf(target.context)
	if !ok {
		ui.Infof(stdio(), "webhooks: off, %s is not a kind cluster", target.context)
		return nil
	}
	host, err := detectWebhookHost(runIn(root), node, opts.webhookPort)
	if err != nil {
		return err
	}
	opts.webhookURL = webhookURL(host, opts.webhookPort)
	opts.webhookDir = filepath.Join("bin", "dev", "webhooks")
	ui.Infof(stdio(), "webhooks: %s (reached from %s)", opts.webhookURL, node)

	return nil
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		return 0, fmt.Errorf("no free port for the explain server: %w", err)
	}
	defer func() { _ = l.Close() }()

	return l.Addr().(*net.TCPAddr).Port, nil
}

func recordDebugPort(path string, port int) error {
	if port == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}

		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	return os.WriteFile(path, []byte(strconv.Itoa(port)+"\n"), 0o644)
}

type cluster struct {
	context string
	server  string
	config  clientcmdapi.Config
}

func loadingRules(kubeconfig, env, home string) *clientcmd.ClientConfigLoadingRules {
	if kubeconfig != "" {
		return &clientcmd.ClientConfigLoadingRules{ExplicitPath: kubeconfig}
	}
	if env != "" {
		return &clientcmd.ClientConfigLoadingRules{Precedence: filepath.SplitList(env)}
	}

	return &clientcmd.ClientConfigLoadingRules{Precedence: []string{filepath.Join(home, ".kube", "config")}}
}

func resolveCluster(kubeconfig, context, env, home string) (cluster, error) {
	overrides := &clientcmd.ConfigOverrides{CurrentContext: context}
	rules := loadingRules(kubeconfig, env, home)
	raw, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, overrides).RawConfig()
	if errors.Is(err, fs.ErrNotExist) {
		return cluster{}, diag.NoKubeconfig(err, true)
	}
	if err != nil {
		return cluster{}, diag.NoCluster(fmt.Errorf("cannot read the kubeconfig: %w", err), true)
	}
	if kubeconfig == "" && !slices.ContainsFunc(rules.GetLoadingPrecedence(), fileExists) {
		return cluster{}, diag.NoKubeconfig(nil, true)
	}
	if context != "" {
		raw.CurrentContext = context
	}
	if raw.CurrentContext == "" {
		return cluster{}, diag.NoCluster(errors.New("the kubeconfig has no current context"), true)
	}
	entry, ok := raw.Contexts[raw.CurrentContext]
	if !ok {
		return cluster{}, diag.NoCluster(fmt.Errorf("context %q is not in the kubeconfig", raw.CurrentContext), true)
	}
	named, ok := raw.Clusters[entry.Cluster]
	if !ok || named.Server == "" {
		return cluster{}, diag.NoCluster(fmt.Errorf("context %q has no cluster server", raw.CurrentContext), true)
	}
	if err := clientcmdapi.MinifyConfig(&raw); err != nil {
		return cluster{}, err
	}
	if err := clientcmdapi.FlattenConfig(&raw); err != nil {
		return cluster{}, fmt.Errorf("cannot read the credentials of context %q: %w", raw.CurrentContext, err)
	}

	return cluster{context: raw.CurrentContext, server: named.Server, config: raw}, nil
}

func (c cluster) write(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	return clientcmd.WriteToFile(c.config, path)
}

func (c cluster) isLocal() bool {
	u, err := url.Parse(c.server)
	if err != nil {
		return false
	}
	host := u.Hostname()

	return slices.Contains([]string{"localhost", "127.0.0.1", "::1", "host.docker.internal"}, host) || strings.HasSuffix(host, ".orb.local")
}

func confirmCluster(c cluster, yes bool, in io.Reader, out io.Writer, tty bool) error {
	if yes || c.isLocal() {
		return nil
	}
	if !tty {
		return &diag.Diagnostic{
			Message: fmt.Sprintf("refusing to apply CRDs to %s (%s) without a terminal to ask", c.context, c.server),
			Notes:   []string{"the cluster is not local, so capstan dev asks before it changes it"},
			Helps:   []string{"pass --yes to apply the CRDs without asking", "or run capstan dev in a terminal to answer the question"},
		}
	}
	_, _ = fmt.Fprintf(out, "Apply CRDs to %s (%s)? [y/N] ", c.context, c.server)
	answer, _ := bufio.NewReader(in).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		return errors.New("cancelled")
	}

	return nil
}

func isTerminal(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}

func airArgs(opts devOptions) []string {
	run := []string{
		"run",
		"--local",
		"--metrics-port=" + strconv.Itoa(opts.metricsPort),
		"--health-port=" + strconv.Itoa(opts.healthPort),
		"--webhook-port=" + strconv.Itoa(opts.webhookPort),
		"--debug-port=" + strconv.Itoa(opts.debugPort),
	}

	install := strings.Join(append([]string{"bin/air/operator", "install"}, opts.webhookArgs()...), " ")
	if opts.webhookURL != "" {
		run = append(run, "--webhook-cert-dir="+opts.webhookDir)
	}

	return []string{
		"run", airPackage,
		"--build.cmd", "go build -o bin/air/operator . && " + install,
		"--build.args_bin", strings.Join(run, ","),
		"--misc.startup_banner", "",
	}
}

func execIn(dir string, env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr

	return cmd.Run()
}

func runAir(root string, env []string, args []string) error {
	cmd := exec.Command("go", args...)
	cmd.Dir, cmd.Env = root, env
	quiet := &airShutdownFilter{out: os.Stderr}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, quiet
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	stopped := false
	for {
		select {
		case sig := <-signals:
			stopped = true
			quiet.hideShutdown()
			_ = syscall.Kill(-cmd.Process.Pid, sig.(syscall.Signal))
		case err := <-done:
			if stopped {
				return nil
			}
			return err
		}
	}
}

var airShutdownLine = regexp.MustCompile(`^(?:\x1b\[[0-9;]*m|\[[0-9:]+\]|\s)*(?:cleaning\.\.\.|deleting \S+|see you again~)(?:\x1b\[[0-9;]*m)*\s*$`)

type airShutdownFilter struct {
	out    io.Writer
	mu     sync.Mutex
	hiding bool
	line   []byte
}

func (f *airShutdownFilter) hideShutdown() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hiding = true
}

func (f *airShutdownFilter) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.hiding {
		return f.out.Write(p)
	}
	f.line = append(f.line, p...)
	for {
		i := bytes.IndexByte(f.line, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := f.line[:i+1]
		if !airShutdownLine.Match(line[:i]) {
			if _, err := f.out.Write(line); err != nil {
				return 0, err
			}
		}
		f.line = f.line[i+1:]
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}
