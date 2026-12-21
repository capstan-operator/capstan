package operatortest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/capstan-operator/capstan"
)

type execAnswer struct{ namespace, pod, command, output string }

type logAnswer struct{ namespace, pod, output string }

type kubelet struct {
	mu    sync.Mutex
	execs []execAnswer
	logs  []logAnswer
}

func newKubelet(execs []execAnswer, logs []logAnswer) *kubelet {
	return &kubelet{execs: slices.Clone(execs), logs: slices.Clone(logs)}
}

func (k *kubelet) answerExec(a execAnswer) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.execs = append(k.execs, a)
}

func (k *kubelet) answerLogs(a logAnswer) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.logs = append(k.logs, a)
}

func (k *kubelet) Exec(_ context.Context, namespace, name, container string, command []string) (string, error) {
	line := strings.Join(command, " ")
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, a := range slices.Backward(k.execs) {
		if matches(a.namespace, namespace) && (a.pod == "" || a.pod == name) && (line == a.command || strings.HasPrefix(line, a.command+" ")) {
			return a.output, nil
		}
	}

	return "", fmt.Errorf("no fake for %q in %s/%s container %s", line, namespace, name, container)
}

func (k *kubelet) Logs(_ context.Context, namespace, pod string, opts operator.LogOptions) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, a := range slices.Backward(k.logs) {
		if matches(a.namespace, namespace) && a.pod == pod {
			return a.output, nil
		}
	}

	return "", fmt.Errorf("no fake logs for pod %s/%s container %q", namespace, pod, opts.Container)
}

func matches(want, got string) bool { return want == "" || want == got }

// WithExec makes Request.Exec answer output to a command line that is, or starts with, command.
func WithExec(command, output string) SharedOption {
	return sharedOption(func(_ testing.TB, s *settings) {
		s.execs = append(s.execs, execAnswer{command: command, output: output})
	})
}

// WithLogs makes Request.Logs answer output for the pod with that name.
func WithLogs(pod, output string) SharedOption {
	return sharedOption(func(_ testing.TB, s *settings) {
		s.logAnswers = append(s.logAnswers, logAnswer{pod: pod, output: output})
	})
}

// WithMemberLogs makes Request.Member(member).Logs answer output for the pod with that name.
func WithMemberLogs(member, pod, output string) SharedOption {
	return sharedOption(func(_ testing.TB, s *settings) {
		if s.memberLogAnswer == nil {
			s.memberLogAnswer = map[string][]logAnswer{}
		}
		s.memberLogAnswer[member] = append(s.memberLogAnswer[member], logAnswer{pod: pod, output: output})
	})
}

// Pod returns the pod with that name in the test namespace, for the kubelet fakes.
func (c *Cluster) Pod(name string) *Pod { return &Pod{cluster: c, kubelet: c.pods, name: name} }

// Pod is a pod in the test namespace whose logs and exec answers the test fakes.
type Pod struct {
	cluster *Cluster
	kubelet *kubelet
	name    string
}

// MemberPod is a pod of a member cluster whose logs the test fakes.
type MemberPod struct {
	member *Member
	name   string
}

// Pod returns the pod with that name in the test namespace of the member, for the kubelet fakes.
func (m *Member) Pod(name string) *MemberPod { return &MemberPod{member: m, name: name} }

// Logs makes Request.Member(name).Logs in the reconciles answer output for this pod.
// A pod with no answer fails with an error that names it.
func (p *MemberPod) Logs(output string) {
	p.member.t.Helper()
	p.member.cluster.memberPods[p.member.name].answerLogs(logAnswer{namespace: p.member.namespace, pod: p.name, output: output})
}

// Logs makes Request.Logs answer output for this pod.
// A pod with no answer fails with an error that names it.
func (p *Pod) Logs(output string) {
	p.cluster.t.Helper()
	p.kubelet.answerLogs(logAnswer{namespace: p.cluster.Namespace(), pod: p.name, output: output})
}

// Answers makes Request.Exec in this pod answer output to a command line that is, or starts with, command.
// A command with no answer fails with an error that names it.
func (p *Pod) Answers(command, output string) {
	p.cluster.t.Helper()
	p.kubelet.answerExec(execAnswer{namespace: p.cluster.Namespace(), pod: p.name, command: command, output: output})
}
