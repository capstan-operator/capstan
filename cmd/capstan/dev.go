package main

import (
	"bufio"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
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

	"golang.org/x/term"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/capstan-operator/capstan/internal/diag"
)

const (
	airPackage = "github.com/air-verse/air@v1.67.5"
	devUsage   = "capstan dev [--kubeconfig=<file>] [--context=<name>] [--yes] [--metrics-port=8080] [--health-port=0] [--webhook-port=9443] [--debug-port=<free port>]"
)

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

func parseDevFlags(args []string) (devOptions, error) {
	opts := devOptions{metricsPort: 8080, healthPort: 0, webhookPort: 9443}
	fs := flag.NewFlagSet("dev", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.IntVar(&opts.metricsPort, "metrics-port", opts.metricsPort, "")
	fs.IntVar(&opts.healthPort, "health-port", opts.healthPort, "")
	fs.IntVar(&opts.webhookPort, "webhook-port", opts.webhookPort, "")
	fs.IntVar(&opts.debugPort, "debug-port", opts.debugPort, "")
	fs.StringVar(&opts.kubeconfig, "kubeconfig", "", "")
	fs.StringVar(&opts.context, "context", "", "")
	fs.BoolVar(&opts.yes, "yes", false, "")
	if err := fs.Parse(args); err != nil {
		return opts, diag.Usage(err.Error(), devUsage)
	}
	fs.Visit(func(f *flag.Flag) { opts.debugGiven = opts.debugGiven || f.Name == "debug-port" })
	if fs.NArg() > 0 {
		return opts, diag.Usage(fmt.Sprintf("unexpected argument %q", fs.Arg(0)), devUsage)
	}
	for name, port := range map[string]int{"metrics-port": opts.metricsPort, "health-port": opts.healthPort, "webhook-port": opts.webhookPort, "debug-port": opts.debugPort} {
		if port < 0 || port > 65535 {
			return opts, diag.Usage(fmt.Sprintf("--%s %d is not a port", name, port), devUsage)
		}
	}

	return opts, nil
}

func dev(args []string) int {
	opts, err := parseDevFlags(args)
	if err != nil {
		fail(err)
		return 2
	}
	if err := runDev(opts); err != nil {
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
	home, _ := os.UserHomeDir()
	target, err := resolveCluster(opts.kubeconfig, opts.context, os.Getenv("KUBECONFIG"), home)
	if err != nil {
		return err
	}
	fmt.Printf("cluster: %s (%s)\n", target.context, target.server)
	if err := confirmCluster(target, opts.yes, os.Stdin, os.Stdout, isTerminal(os.Stdin)); err != nil {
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
	defer os.Remove(debugFile)
	binary := filepath.Join(root, "bin", "app")
	if err := goBuild(root, binary); err != nil {
		return errors.New("build failed")
	}
	env := append(os.Environ(), "KUBECONFIG="+kubeconfig)
	if opts.webhookPort > 0 {
		if err := setUpWebhooks(&opts, target, binary, root); err != nil {
			return err
		}
	}
	if opts.webhookURL != "" {
		defer execIn(root, env, binary, "install", "--remove-webhooks")
	}
	if _, err := os.Stat(filepath.Join(root, ".air.toml")); err != nil {
		return errors.New("no .air.toml in the project root")
	}
	if !inWorkspace(root) {
		env = append(env, "GOWORK=off")
	}

	return runAir(root, env, airArgs(opts))
}

func setUpWebhooks(opts *devOptions, target cluster, binary, root string) error {
	has, err := hasWebhooks(runIn(root), binary)
	if err != nil || !has {
		return err
	}
	node, ok := kindNodeOf(target.context)
	if !ok {
		fmt.Printf("webhooks: off, %s is not a kind cluster\n", target.context)
		return nil
	}
	host, err := detectWebhookHost(runIn(root), node, opts.webhookPort)
	if err != nil {
		return err
	}
	opts.webhookURL = webhookURL(host, opts.webhookPort)
	opts.webhookDir = filepath.Join("bin", "dev", "webhooks")
	fmt.Printf("webhooks: %s (reached from %s)\n", opts.webhookURL, node)

	return nil
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		return 0, fmt.Errorf("no free port for the explain server: %w", err)
	}
	defer l.Close()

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
	raw, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules(kubeconfig, env, home), overrides).RawConfig()
	if err != nil {
		return cluster{}, diag.NoCluster(fmt.Errorf("cannot read the kubeconfig: %w", err), true)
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
		return fmt.Errorf("refusing to apply CRDs to %s (%s) without a terminal to ask: pass --yes", c.context, c.server)
	}
	fmt.Fprintf(out, "Apply CRDs to %s (%s)? [y/N] ", c.context, c.server)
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
			syscall.Kill(-cmd.Process.Pid, sig.(syscall.Signal))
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
