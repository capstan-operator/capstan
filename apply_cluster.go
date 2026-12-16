package operator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan/internal/diag"
)

const applyFieldManager = "capstan"

type applyCluster struct{ client.Client }

func newApplyCluster(cfg *rest.Config) (applyCluster, error) {
	unthrottled := rest.CopyConfig(cfg)
	unthrottled.QPS = -1
	cl, err := client.New(unthrottled, client.Options{})
	if err != nil {
		return applyCluster{}, err
	}

	return applyCluster{cl}, nil
}

func (k applyKind) gvk() schema.GroupVersionKind {
	return schema.GroupVersionKind{Group: k.Group, Version: k.Version, Kind: k.Kind}
}

func (a applyCluster) get(ctx context.Context, kind applyKind, namespace, name string) (*unstructured.Unstructured, error) {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(kind.gvk())
	err := a.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}

	return obj, err
}

func (a applyCluster) names(ctx context.Context, kind applyKind, namespace string) ([]string, error) {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(schema.GroupVersionKind{Group: kind.Group, Version: kind.Version, Kind: kind.Kind + "List"})
	var options []client.ListOption
	if kind.Namespaced && namespace != "" {
		options = append(options, client.InNamespace(namespace))
	}
	if err := a.List(ctx, list, options...); err != nil {
		return nil, err
	}
	names := make([]string, len(list.Items))
	for i, item := range list.Items {
		names[i] = item.GetName()
	}
	slices.Sort(names)

	return names, nil
}

func (a applyCluster) namespaces(ctx context.Context) ([]string, error) {
	var list corev1.NamespaceList
	if err := a.List(ctx, &list); err != nil {
		return nil, err
	}
	names := make([]string, len(list.Items))
	for i, item := range list.Items {
		names[i] = item.Name
	}
	slices.Sort(names)

	return names, nil
}

func (a applyCluster) apply(ctx context.Context, obj *unstructured.Unstructured) error {
	return a.Patch(ctx, obj, serverSideApply, client.FieldOwner(applyFieldManager), client.ForceOwnership)
}

type readyState struct {
	ready   bool
	failed  bool
	reason  string
	message string
}

func applyReadyOf(obj *unstructured.Unstructured) (readyState, bool) {
	conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, c := range conditions {
		m, _ := c.(map[string]any)
		if m["type"] != "Ready" {
			continue
		}
		if seen, ok := m["observedGeneration"].(int64); ok && seen < obj.GetGeneration() {
			return readyState{}, false
		}
		reason, _ := m["reason"].(string)
		message, _ := m["message"].(string)

		return readyState{ready: m["status"] == "True", failed: reason == "Failed", reason: reason, message: message}, true
	}

	return readyState{}, false
}

var errNotReady = errors.New("the object is not ready")

func (a applyCluster) waitReady(ctx context.Context, kind applyKind, namespace, name string, timeout time.Duration) (readyState, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var last readyState
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		obj, err := a.get(ctx, kind, namespace, name)
		switch {
		case err != nil && ctx.Err() == nil:
			return last, err
		case obj != nil:
			if state, ok := applyReadyOf(obj); ok {
				last = state
				if state.ready || state.failed {
					return state, nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return last, fmt.Errorf("%w after %s", errNotReady, timeout)
		case <-tick.C:
		}
	}
}

func notReadyDiagnostic(kind applyKind, name string, state readyState, err error) *diag.Diagnostic {
	d := &diag.Diagnostic{Message: fmt.Sprintf("%s %s is not ready", kind.Kind, name), Cause: err}
	if state.reason != "" {
		d.Notes = []string{state.reason + ": " + state.message}
	}
	d.Helps = []string{fmt.Sprintf("run `capstan explain %s/%s` to see why", kind.Kind, name)}

	return d
}
