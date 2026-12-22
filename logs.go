package operator

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"go.opentelemetry.io/otel/attribute"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/capstan-operator/capstan/internal/otel"
	"github.com/capstan-operator/capstan/internal/scope"
)

// LogOptions say which logs of a pod Request.Logs reads.
type LogOptions struct {
	Container  string
	TailLines  int64
	Since      time.Duration
	Previous   bool
	LimitBytes int64
}

const defaultLogLimitBytes = 1 << 20

// LogReader reads the logs of a container of a pod.
type LogReader interface {
	Logs(ctx context.Context, namespace, pod string, opts LogOptions) (string, error)
}

// LogOption changes which logs Request.Logs reads. It is a ReadOption, so In works too.
type LogOption = ReadOption

// LogContainer reads the logs of the named container. Without it, the pod must have one container.
func LogContainer(name string) LogOption { return func(o *readOptions) { o.logs.Container = name } }

// LogTail reads only the last n lines.
func LogTail(n int) LogOption { return func(o *readOptions) { o.logs.TailLines = int64(n) } }

// LogSince reads only the lines written during the last d.
func LogSince(d time.Duration) LogOption { return func(o *readOptions) { o.logs.Since = d } }

// LogPrevious reads the logs of the previous run of the container.
func LogPrevious() LogOption {
	return func(o *readOptions) { o.logs.Previous = true }
}

// LogLimitBytes reads at most n bytes. Without it, Logs reads at most 1 MiB.
func LogLimitBytes(n int64) LogOption {
	return func(o *readOptions) { o.logs.LimitBytes = n }
}

// WithLogs returns ctx whose application reads every Request.Logs through l instead of the cluster.
func WithLogs(ctx context.Context, l LogReader) context.Context {
	ctx = NewContext(ctx)
	scope.Get[*application](ctx, "operator.WithLogs").setLogs(l)

	return ctx
}

// WithMemberLogs returns ctx whose application reads every Logs of Request.Member(member) through l instead of the member cluster.
func WithMemberLogs(ctx context.Context, member string, l LogReader) context.Context {
	ctx = NewContext(ctx)
	scope.Get[*application](ctx, "operator.WithMemberLogs").setMemberLogs(member, l)

	return ctx
}

// Logs returns the logs of a pod of the subject's namespace.
// The controller or the webhook must declare it with ReadsLogs. A webhook reads at most 1 MiB.
func (r *Request) Logs(pod string, opts ...LogOption) (string, error) {
	switch {
	case r.logsDenied && r.webhook:
		return "", errors.New("Logs needs ReadsLogs() on the webhook")
	case r.logsDenied:
		return "", errors.New("Logs needs ReadsLogs() on the controller")
	}
	return r.readLogs(pod, opts, func(app *application) (LogReader, error) {
		if reader := app.logReader(); reader != nil {
			return reader, nil
		}

		return nil, errors.New("Logs has no cluster connection, run the request in a cluster or fake it with WithLogs")
	})
}

type logSource func(app *application) (LogReader, error)

func (r *Request) readLogs(pod string, opts []LogOption, source logSource) (string, error) {
	if err := refuseAllNamespaces("Logs", opts); err != nil {
		return "", err
	}
	namespace := r.namespaceOf(opts)
	if namespace == "" {
		return "", errors.New("Logs needs a namespaced subject or operator.In")
	}
	o := applyReadOptions(opts).logs
	if o.TailLines < 0 || o.Since < 0 || o.LimitBytes < 0 {
		return "", errors.New("Logs takes no negative tail, since or limit")
	}
	if o.LimitBytes == 0 {
		o.LimitBytes = defaultLogLimitBytes
	}
	if r.webhook {
		o.LimitBytes = min(o.LimitBytes, defaultLogLimitBytes)
	}
	app, ok := scope.Find[*application](r.ctx)
	if !ok {
		return "", errors.New("Logs needs an application in the context")
	}
	reader, err := source(app)
	if err != nil {
		return "", err
	}

	ctx, end := otel.Start(r.ctx, "logs", attribute.String("namespace", namespace), attribute.String("pod", pod))
	out, err := reader.Logs(ctx, namespace, pod, o)
	redactedEnd(r.ctx, end)(err)

	return out, err
}

type podLogReader struct {
	clientset kubernetes.Interface
}

// NewPodLogReader returns a LogReader that reads pod logs through the API server of cfg.
func NewPodLogReader(cfg *rest.Config) (LogReader, error) {
	clientset, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("logs client: %w", err)
	}

	return &podLogReader{clientset: clientset}, nil
}

func (p *podLogReader) Logs(ctx context.Context, namespace, pod string, opts LogOptions) (string, error) {
	stream, err := p.clientset.CoreV1().Pods(namespace).GetLogs(pod, podLogOptions(opts)).Stream(ctx)
	if err != nil {
		return "", fmt.Errorf("logs of %s/%s: %w", namespace, pod, err)
	}
	defer func() { _ = stream.Close() }()
	data, err := io.ReadAll(stream)
	if err != nil {
		return "", fmt.Errorf("logs of %s/%s: %w", namespace, pod, err)
	}

	return string(data), nil
}

func podLogOptions(o LogOptions) *corev1.PodLogOptions {
	out := &corev1.PodLogOptions{Container: o.Container, Previous: o.Previous}
	if o.LimitBytes > 0 {
		out.LimitBytes = &o.LimitBytes
	}
	if o.TailLines > 0 {
		out.TailLines = &o.TailLines
	}
	if seconds := int64((o.Since + time.Second - 1) / time.Second); seconds > 0 {
		out.SinceSeconds = &seconds
	}

	return out
}
