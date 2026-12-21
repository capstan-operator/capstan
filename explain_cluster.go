package operator

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"
	"k8s.io/streaming/pkg/httpstream"

	"github.com/capstan-operator/capstan/internal/diag"
)

type clusterTarget struct {
	namespace string
	lease     string
	app       string
	pod       string
	debugPort int
}

type clusterSource struct {
	target  clusterTarget
	cfg     *rest.Config
	kube    kubernetes.Interface
	forward func(ctx context.Context, pod string) (*forwardedPort, error)

	current *forwardedPort
	pod     string
	client  *explainClient
}

type forwardedPort struct {
	port int
	stop func()
}

func openClusterSource(ctx context.Context, cfg *rest.Config, target clusterTarget) (*clusterSource, error) {
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	s := &clusterSource{target: target, cfg: cfg, kube: kube}
	s.forward = s.portForward
	pod, err := leaderPod(ctx, kube, target)
	if err != nil {
		return nil, err
	}
	if err := s.connect(ctx, pod); err != nil {
		return nil, err
	}

	return s, nil
}

func (s *clusterSource) connect(ctx context.Context, pod string) error {
	s.Close()
	fwd, err := s.forward(ctx, pod)
	if err != nil {
		return &diag.Diagnostic{
			Message: fmt.Sprintf("cannot reach pod %s/%s", s.target.namespace, pod),
			Cause:   err,
			Helps:   []string{"check that the pod runs with `kubectl get pod -n " + s.target.namespace + " " + pod + "`", "or pass --pod to ask another pod"},
		}
	}
	s.current, s.pod = fwd, pod
	s.client = newExplainClient("http://127.0.0.1:" + strconv.Itoa(fwd.port))

	return nil
}

func (s *clusterSource) Describe() string {
	return fmt.Sprintf("pod %s/%s of the cluster, through a port forward", s.target.namespace, s.pod)
}

func (s *clusterSource) Close() {
	if s.current != nil {
		s.current.stop()
		s.current = nil
	}
}

func (s *clusterSource) Subjects(ctx context.Context, kind explainKind) (SubjectList, error) {
	var list SubjectList
	err := s.follow(ctx, func() error {
		var err error
		list, err = s.client.subjects(ctx, kind)

		return err
	})

	return list, err
}

func (s *clusterSource) Explain(ctx context.Context, kind explainKind, namespace, name string) (Explanation, error) {
	var found Explanation
	err := s.follow(ctx, func() error {
		var err error
		found, err = s.client.explain(ctx, kind, namespace, name)

		return err
	})

	return found, err
}

func (s *clusterSource) follow(ctx context.Context, call func() error) error {
	err := call()
	notLeader, ok := errors.AsType[*notLeaderError](err)
	if !ok || notLeader.leader == "" || notLeader.leader == s.pod {
		return err
	}
	if err := s.connect(ctx, notLeader.leader); err != nil {
		return err
	}

	return call()
}

func (s *clusterSource) portForward(ctx context.Context, pod string) (*forwardedPort, error) {
	reqURL := s.kube.CoreV1().RESTClient().Post().Resource("pods").Namespace(s.target.namespace).Name(pod).SubResource("portforward").URL()
	transport, upgrader, err := spdy.RoundTripperFor(s.cfg)
	if err != nil {
		return nil, err
	}
	spdyDialer := spdy.NewDialer(upgrader, &http.Client{Transport: transport}, http.MethodPost, reqURL)
	tunnel, err := portforward.NewSPDYOverWebsocketDialer(reqURL, s.cfg)
	if err != nil {
		return nil, err
	}
	dialer := portforward.NewFallbackDialer(tunnel, spdyDialer, func(err error) bool {
		return httpstream.IsUpgradeFailure(err) || httpstream.IsHTTPSProxyError(err)
	})
	stop, ready := make(chan struct{}), make(chan struct{})
	forwarder, err := portforward.New(dialer, []string{"0:" + strconv.Itoa(s.target.debugPort)}, stop, ready, io.Discard, io.Discard)
	if err != nil {
		return nil, err
	}
	failed := make(chan error, 1)
	go func() { failed <- forwarder.ForwardPorts() }()
	select {
	case <-ready:
	case err := <-failed:
		return nil, err
	case <-ctx.Done():
		close(stop)

		return nil, ctx.Err()
	}
	opened, err := forwarder.GetPorts()
	if err != nil {
		close(stop)

		return nil, fmt.Errorf("the port forward opened no port: %w", err)
	}
	if len(opened) == 0 {
		close(stop)

		return nil, errors.New("the port forward opened no port: <nil>")
	}

	return &forwardedPort{port: int(opened[0].Local), stop: func() { close(stop) }}, nil
}

func leaderPod(ctx context.Context, kube kubernetes.Interface, target clusterTarget) (string, error) {
	if target.pod != "" {
		return target.pod, nil
	}
	lease, err := kube.CoordinationV1().Leases(target.namespace).Get(ctx, target.lease, metav1.GetOptions{})
	switch {
	case err == nil && lease.Spec.HolderIdentity != nil && podOfHolder(*lease.Spec.HolderIdentity) != "":
		return podOfHolder(*lease.Spec.HolderIdentity), nil
	case err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err):
		return "", &diag.Diagnostic{
			Message: fmt.Sprintf("cannot read the leader lease %s/%s", target.namespace, target.lease),
			Cause:   err,
			Helps:   []string{"pass --pod with the name of the operator pod to skip the lease", "or pass --operator-namespace if the operator runs in another namespace"},
		}
	}
	pods, err := kube.CoreV1().Pods(target.namespace).List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/name=" + target.app})
	if err != nil {
		return "", &diag.Diagnostic{
			Message: fmt.Sprintf("cannot list the pods of %s in %s", target.app, target.namespace),
			Cause:   err,
			Helps:   []string{"pass --pod with the name of the operator pod", "or pass --operator-namespace if the operator runs in another namespace"},
		}
	}

	return choosePod(pods.Items, target)
}

func choosePod(pods []corev1.Pod, target clusterTarget) (string, error) {
	ready := slices.DeleteFunc(slices.Clone(pods), func(p corev1.Pod) bool { return !podReady(p) })
	if len(ready) == 0 {
		return "", &diag.Diagnostic{
			Message: fmt.Sprintf("no ready pod labeled app.kubernetes.io/name=%s in %s, and no leader lease %s", target.app, target.namespace, target.lease),
			Helps:   []string{"pass --pod with the name of the operator pod", "or pass --operator-namespace if the operator runs in another namespace"},
		}
	}
	slices.SortFunc(ready, func(a, b corev1.Pod) int { return strings.Compare(a.Name, b.Name) })

	return ready[0].Name, nil
}

func podReady(p corev1.Pod) bool {
	if p.Status.Phase != corev1.PodRunning || p.DeletionTimestamp != nil {
		return false
	}
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}

	return false
}
