package operatortest

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/capstan-operator/capstan"
)

type logAnswer struct{ pod, output string }

type logsFake struct {
	mu      sync.Mutex
	answers []logAnswer
}

func (f *logsFake) respond(pod, output string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers = append(f.answers, logAnswer{pod, output})
}

func (f *logsFake) Logs(_ context.Context, namespace, pod string, opts operator.LogOptions) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range slices.Backward(f.answers) {
		if a.pod == pod {
			return a.output, nil
		}
	}

	return "", fmt.Errorf("no fake logs for pod %s/%s container %q", namespace, pod, opts.Container)
}

// WithLogs makes Request.Logs answer output for the pod with that name.
func WithLogs(pod, output string) Option {
	return func(_ testing.TB, s *settings) { s.logAnswers = append(s.logAnswers, logAnswer{pod, output}) }
}

func fakeLogsOf(answers []logAnswer) *logsFake {
	f := &logsFake{}
	for _, a := range answers {
		f.respond(a.pod, a.output)
	}

	return f
}

// WithMemberLogs makes Request.Member(member).Logs answer output for the pod with that name.
func WithMemberLogs(member, pod, output string) Option {
	return func(_ testing.TB, s *settings) {
		if s.memberLogAnswer == nil {
			s.memberLogAnswer = map[string][]logAnswer{}
		}
		s.memberLogAnswer[member] = append(s.memberLogAnswer[member], logAnswer{pod, output})
	}
}

// MemberPod is a pod of a member cluster whose logs the test fakes.
type MemberPod struct {
	member *Member
	name   string
}

// Pod returns the pod with that name in the member, for the kubelet fakes.
func (m *Member) Pod(name string) *MemberPod { return &MemberPod{member: m, name: name} }

// Logs makes Request.Member(name).Logs in the reconciles answer output for this pod.
// A pod with no answer fails with an error that names it.
func (p *MemberPod) Logs(output string) {
	p.member.cluster.t.Helper()
	p.member.cluster.memberLogs[p.member.name].respond(p.name, output)
}
