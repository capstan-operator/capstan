package operator

import (
	"cmp"
	"errors"
	"fmt"
	"reflect"
	"slices"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// PodsOf returns the pods that the selector of a Deployment, StatefulSet, DaemonSet, ReplicaSet or Job selects, in the namespace of the workload.
// Pod must be declared on the controller with Reads or Watches. Any other kind, and a workload with no selector, is an error.
func (r *Request) PodsOf(workload client.Object) ([]corev1.Pod, error) {
	pods, err := podsOf(workload, func(selector map[string]string, namespace string) ([]*corev1.Pod, error) {
		return r.List[corev1.Pod](selector, In(namespace))
	})
	r.trace.pods(workload, len(pods), err)

	return pods, err
}

// PodsOf is Request.PodsOf in the member.
// Pod must be declared on the controller with ReadsInMembers or WatchesInMembers.
func (m *MemberReader) PodsOf(workload client.Object) ([]corev1.Pod, error) {
	pods, err := podsOf(workload, func(selector map[string]string, namespace string) ([]*corev1.Pod, error) {
		return m.List[corev1.Pod](selector, In(namespace))
	})
	m.sub.trace.pods(workload, len(pods), err)

	return pods, err
}

func podsOf(workload client.Object, list func(selector map[string]string, namespace string) ([]*corev1.Pod, error)) ([]corev1.Pod, error) {
	selector, err := workloadSelector(workload)
	if err != nil {
		return nil, err
	}
	candidates, err := list(selector.MatchLabels, workload.GetNamespace())
	if err != nil {
		return nil, err
	}
	match, err := metav1.LabelSelectorAsSelector(selector)
	if err != nil {
		return nil, fmt.Errorf("PodsOf %s: %w", workload.GetName(), err)
	}
	var pods []corev1.Pod
	for _, pod := range candidates {
		if match.Matches(labels.Set(pod.Labels)) {
			pods = append(pods, *pod)
		}
	}
	slices.SortFunc(pods, func(a, b corev1.Pod) int { return cmp.Compare(a.Name, b.Name) })

	return pods, nil
}

func workloadSelector(workload client.Object) (*metav1.LabelSelector, error) {
	if workload == nil || reflect.ValueOf(workload).IsNil() {
		return nil, errors.New("PodsOf needs a workload, got nil")
	}
	var selector *metav1.LabelSelector
	switch w := workload.(type) {
	case *appsv1.Deployment:
		selector = w.Spec.Selector
	case *appsv1.StatefulSet:
		selector = w.Spec.Selector
	case *appsv1.DaemonSet:
		selector = w.Spec.Selector
	case *appsv1.ReplicaSet:
		selector = w.Spec.Selector
	case *batchv1.Job:
		selector = w.Spec.Selector
	default:
		return nil, fmt.Errorf("PodsOf does not know the pods of %T, give it a Deployment, StatefulSet, DaemonSet, ReplicaSet or Job", workload)
	}
	if selector == nil {
		return nil, fmt.Errorf("PodsOf %T %s: the workload has no selector", workload, workload.GetName())
	}

	return selector, nil
}
