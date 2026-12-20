package operatortest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

type execAnswer struct{ pod, command, output string }

type execFake struct {
	mu      sync.Mutex
	answers []execAnswer
}

func (f *execFake) respond(pod, command, output string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers = append(f.answers, execAnswer{pod, command, output})
}

func (f *execFake) Exec(_ context.Context, namespace, name, container string, command []string) (string, error) {
	line := strings.Join(command, " ")
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range slices.Backward(f.answers) {
		if (a.pod == "" || a.pod == name) && (line == a.command || strings.HasPrefix(line, a.command+" ")) {
			return a.output, nil
		}
	}

	return "", fmt.Errorf("no fake for %q in %s/%s container %s", line, namespace, name, container)
}

// WithExec makes Request.Exec answer output to a command line that is, or starts with, command.
func WithExec(command, output string) Option {
	return func(_ testing.TB, s *settings) {
		s.execs = append(s.execs, execAnswer{command: command, output: output})
	}
}

func fakeExecOf(execs []execAnswer) *execFake {
	f := &execFake{}
	for _, a := range execs {
		f.respond(a.pod, a.command, a.output)
	}

	return f
}

// Pod returns the pod with that name in the test namespace, for the kubelet fakes.
func (c *Cluster) Pod(name string) *Pod { return &Pod{cluster: c, name: name} }

// Pod is a pod whose logs and exec answers the test fakes.
type Pod struct {
	cluster *Cluster
	name    string
}

// Logs makes Request.Logs answer output for this pod.
// A pod with no answer fails with an error that names it.
func (p *Pod) Logs(output string) {
	p.cluster.t.Helper()
	p.cluster.logs.respond(p.name, output)
}

// Answers makes Request.Exec in this pod answer output to a command line that is, or starts with, command.
// A command with no answer fails with an error that names it.
func (p *Pod) Answers(command, output string) {
	p.cluster.t.Helper()
	p.cluster.exec.respond(p.name, command, output)
}
