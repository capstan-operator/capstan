package operator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/streaming/pkg/httpstream"

	"github.com/capstan-operator/capstan/internal/otel"
	"github.com/capstan-operator/capstan/internal/scope"
)

// Executor runs a command in a container of a pod and returns what it wrote to stdout.
type Executor interface {
	Exec(ctx context.Context, namespace, pod, container string, command []string) (string, error)
}

// WithExec returns ctx whose application runs every Request.Exec through e instead of the cluster.
func WithExec(ctx context.Context, e Executor) context.Context {
	ctx = NewContext(ctx)
	scope.Get[*application](ctx, "operator.WithExec").setExec(e)

	return ctx
}

// Exec runs the command in the container of a pod of the subject's namespace and returns its stdout.
// The controller must declare it with Execs.
func (r *Request) Exec(pod, container string, command ...string) (string, error) {
	switch {
	case r.execDenied:
		return "", errors.New("Exec needs Execs() on the controller")
	case r.subject.GetNamespace() == "":
		return "", errors.New("Exec needs a namespaced subject")
	case len(command) == 0:
		return "", errors.New("Exec needs a command")
	}
	app, ok := scope.Find[*application](r.ctx)
	if !ok {
		return "", errors.New("Exec needs an application in the context")
	}
	executor := app.executor()
	if executor == nil {
		return "", errors.New("Exec has no cluster connection, run the request in a cluster or fake it with WithExec")
	}

	ctx, end := otel.Start(r.ctx, "exec", attribute.String("namespace", r.subject.GetNamespace()), attribute.String("pod", pod), attribute.String("container", container))
	out, err := executor.Exec(ctx, r.subject.GetNamespace(), pod, container, command)
	redactedEnd(r.ctx, end)(err)

	return out, err
}

type podExecutor struct {
	config *rest.Config
	core   rest.Interface
}

// NewPodExecutor returns an Executor that runs commands in pods through the API server of cfg.
func NewPodExecutor(cfg *rest.Config) (Executor, error) {
	clientset, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("exec client: %w", err)
	}

	return &podExecutor{config: cfg, core: clientset.CoreV1().RESTClient()}, nil
}

func (e *podExecutor) Exec(ctx context.Context, namespace, pod, container string, command []string) (string, error) {
	req := e.core.Post().Resource("pods").Namespace(namespace).Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: container,
			Command:   command,
			Stdout:    true,
			Stderr:    true,
		}, scheme.ParameterCodec)

	spdy, err := remotecommand.NewSPDYExecutor(e.config, "POST", req.URL())
	if err != nil {
		return "", err
	}
	sockets, err := remotecommand.NewWebSocketExecutor(e.config, "GET", req.URL().String())
	if err != nil {
		return "", err
	}
	executor, err := remotecommand.NewFallbackExecutor(sockets, spdy, func(err error) bool { return httpstream.IsUpgradeFailure(err) || httpstream.IsHTTPSProxyError(err) })
	if err != nil {
		return "", err
	}

	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultExecTimeout)
		defer cancel()
	}
	stdout, stderr := &cappedBuffer{limit: execOutputLimit}, &cappedBuffer{limit: execOutputLimit}
	if err := executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: stdout, Stderr: stderr}); err != nil {
		return stdout.String(), fmt.Errorf("exec %s in %s/%s: %w: %s", commandName(command), namespace, pod, err, strings.TrimSpace(stderr.String()))
	}

	return stdout.String(), nil
}

const (
	execOutputLimit    = 1 << 20
	defaultExecTimeout = 5 * time.Minute
)

type cappedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(len(p), room)])
	}

	return len(p), nil
}

func commandName(command []string) string {
	if len(command) == 0 {
		return "(empty command)"
	}

	return command[0]
}
