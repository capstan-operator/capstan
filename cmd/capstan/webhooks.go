package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/capstan-operator/capstan/internal/diag"
)

const (
	dockerDesktopHost = "host.docker.internal"
	kindNetwork       = "kind"
)

type commandRunner func(name string, args ...string) (string, error)

func runIn(dir string) commandRunner {
	return func(name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()

		return strings.TrimSpace(string(out)), err
	}
}

func kindNodeOf(context string) (string, bool) {
	name, ok := strings.CutPrefix(context, "kind-")
	if !ok || name == "" {
		return "", false
	}

	return name + "-control-plane", true
}

func nodeReaches(run commandRunner, node, host string, port int) bool {
	_, err := run("docker", "exec", node, "timeout", "3", "bash", "-c", "exec 3<>/dev/tcp/$0/$1", host, strconv.Itoa(port))

	return err == nil
}

func kindGateway(run commandRunner) (string, error) {
	out, err := run("docker", "network", "inspect", kindNetwork, "--format", "{{range .IPAM.Config}}{{.Gateway}} {{end}}")
	if err != nil {
		return "", fmt.Errorf("docker network inspect %s: %w", kindNetwork, err)
	}
	for gateway := range strings.FieldsSeq(out) {
		if ip := net.ParseIP(gateway); ip != nil && ip.To4() != nil {
			return gateway, nil
		}
	}

	return "", fmt.Errorf("the docker network %s has no IPv4 gateway", kindNetwork)
}

func webhookHost(run commandRunner, node string, port int) (string, error) {
	if nodeReaches(run, node, dockerDesktopHost, port) {
		return dockerDesktopHost, nil
	}
	tried := []string{dockerDesktopHost}
	if gateway, err := kindGateway(run); err == nil {
		if nodeReaches(run, node, gateway, port) {
			return gateway, nil
		}
		tried = append(tried, gateway)
	}

	return "", fmt.Errorf("the kind node %s cannot reach this machine on port %d (tried %s): the webhooks cannot run locally, pass --webhook-port=0 to turn them off", node, port, strings.Join(tried, ", "))
}

func detectWebhookHost(run commandRunner, node string, port int) (string, error) {
	listener, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return "", diag.PortInUse(os.Args[1:], port, "webhook-port")
	}
	defer func() { _ = listener.Close() }()

	return detectWebhookHostOn(listener, run, node, port)
}

func detectWebhookHostOn(listener net.Listener, run commandRunner, node string, port int) (string, error) {
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	return webhookHost(run, node, port)
}

func webhookURL(host string, port int) string {
	return "https://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func (o devOptions) webhookArgs() []string {
	if o.webhookURL == "" {
		return nil
	}

	return []string{"--webhook-url=" + o.webhookURL, "--webhook-cert-dir=" + o.webhookDir}
}

func hasWebhooks(run commandRunner, binary string) (bool, error) {
	out, err := run(binary, "install", "--has-webhooks")
	if err != nil {
		return false, errors.New("cannot ask the operator for its webhooks: " + out)
	}

	lines := strings.Split(out, "\n")

	return strings.TrimSpace(lines[len(lines)-1]) == "true", nil
}
