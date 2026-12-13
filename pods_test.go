package operator

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func podIn(namespace, name string, lbls map[string]string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Labels: lbls}}
}

func podNames(pods []corev1.Pod) string {
	names := make([]string, len(pods))
	for i, p := range pods {
		names[i] = p.Name
	}

	return strings.Join(names, ",")
}

func requestWithPods(pods ...*corev1.Pod) *Request {
	subject := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "web"}}
	objs := make([]client.Object, len(pods))
	for i, p := range pods {
		objs[i] = p
	}

	return NewRequest(subject).Reading(objs...)
}

func TestPodsOfEveryWorkloadKindFollowTheSelectorOfTheWorkload(t *testing.T) {
	selector := &metav1.LabelSelector{MatchLabels: map[string]string{"app": "web"}}
	workloads := map[string]client.Object{
		"Deployment":  &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "web"}, Spec: appsv1.DeploymentSpec{Selector: selector}},
		"StatefulSet": &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "web"}, Spec: appsv1.StatefulSetSpec{Selector: selector}},
		"DaemonSet":   &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "web"}, Spec: appsv1.DaemonSetSpec{Selector: selector}},
		"ReplicaSet":  &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "web"}, Spec: appsv1.ReplicaSetSpec{Selector: selector}},
		"Job":         &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "web"}, Spec: batchv1.JobSpec{Selector: selector}},
	}
	for kind, workload := range workloads {
		t.Run(kind, func(t *testing.T) {
			selected := podIn("caches", "web-1", map[string]string{"app": "web"})
			other := podIn("caches", "api-1", map[string]string{"app": "api"})
			r := requestWithPods(selected, other)

			got, err := r.PodsOf(workload)

			if err != nil || podNames(got) != "web-1" {
				t.Fatalf("pods = %q, err = %v", podNames(got), err)
			}
		})
	}
}

func TestPodsOfAWorkloadWithMatchExpressionsKeepsOnlyThePodsThatSatisfyThemAll(t *testing.T) {
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "web"},
		Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{
			MatchLabels: map[string]string{"app": "web"},
			MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: "tier", Operator: metav1.LabelSelectorOpIn, Values: []string{"a", "b"}},
				{Key: "canary", Operator: metav1.LabelSelectorOpDoesNotExist},
			},
		}},
	}
	r := requestWithPods(
		podIn("caches", "web-b", map[string]string{"app": "web", "tier": "b"}),
		podIn("caches", "web-a", map[string]string{"app": "web", "tier": "a"}),
		podIn("caches", "web-c", map[string]string{"app": "web", "tier": "c"}),
		podIn("caches", "web-canary", map[string]string{"app": "web", "tier": "a", "canary": "yes"}),
		podIn("caches", "api-a", map[string]string{"app": "api", "tier": "a"}),
	)

	got, err := r.PodsOf(deployment)

	if err != nil || podNames(got) != "web-a,web-b" {
		t.Fatalf("pods = %q, err = %v", podNames(got), err)
	}
}

func TestPodsOfAKindItDoesNotKnowIsAnErrorThatNamesTheKind(t *testing.T) {
	_, err := requestWithPods().PodsOf(&corev1.ConfigMap{})

	if err == nil || !strings.Contains(err.Error(), "*v1.ConfigMap") {
		t.Fatalf("err = %v", err)
	}
}

func TestPodsOfAWorkloadWithoutASelectorIsAnError(t *testing.T) {
	_, err := requestWithPods().PodsOf(&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "web"}})

	if err == nil || !strings.Contains(err.Error(), "no selector") {
		t.Fatalf("err = %v", err)
	}
}

func TestPodsOfAWorkloadWithAnInvalidExpressionIsAnError(t *testing.T) {
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "web"},
		Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{
			MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "tier", Operator: "Nope"}},
		}},
	}

	_, err := requestWithPods().PodsOf(deployment)

	if err == nil {
		t.Fatal("err = nil")
	}
}

func TestPodsOfReadsThePodsOfTheNamespaceOfTheWorkload(t *testing.T) {
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "billing", Name: "web"},
		Spec:       appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "web"}}},
	}
	r := requestWithPods(
		podIn("caches", "web-caches", map[string]string{"app": "web"}),
		podIn("billing", "web-billing", map[string]string{"app": "web"}),
	)

	got, err := r.PodsOf(deployment)

	if err != nil || podNames(got) != "web-billing" {
		t.Fatalf("pods = %q, err = %v", podNames(got), err)
	}
}

func TestPodsOfANilWorkloadIsAnErrorAndNotAPanic(t *testing.T) {
	var missing *appsv1.Deployment

	_, err := requestWithPods().PodsOf(missing)

	if err == nil || !strings.Contains(err.Error(), "nil") {
		t.Fatalf("err = %v", err)
	}
}

func TestOwnedInAMemberOfARequestBuiltByHandReadsWhatReadingInGave(t *testing.T) {
	r := NewRequest(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "web"}}).
		ReadingIn("eu-1", &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "web"}})

	got, err := r.Member("eu-1").Owned[appsv1.Deployment]()
	none, noneErr := r.Member("eu-1").Owned[appsv1.StatefulSet]()

	if err != nil || got == nil || got.Name != "web" {
		t.Fatalf("got = %v, err = %v", got, err)
	}
	if noneErr != nil || none != nil {
		t.Fatalf("none = %v, err = %v", none, noneErr)
	}
}

func TestOwnedInAMemberWithoutAClusterFailsAndNamesTheMember(t *testing.T) {
	r := NewRequest(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "web"}})

	_, err := r.Member("eu-1").Owned[appsv1.Deployment]()

	if err == nil || !strings.HasPrefix(err.Error(), "member eu-1: ") {
		t.Fatalf("err = %v", err)
	}
}
