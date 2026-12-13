package kube_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan/kube"
)

func pod(containers ...string) *corev1.Pod {
	p := &corev1.Pod{}
	for _, name := range containers {
		p.Spec.Containers = append(p.Spec.Containers, corev1.Container{Name: name})
	}

	return p
}

func TestContainerReturnsThePodsOwnContainerSoAChangeSticks(t *testing.T) {
	p := pod("app", "proxy")

	kube.Container(p, "proxy").Image = "proxy:2"

	if p.Spec.Containers[1].Image != "proxy:2" || !kube.HasContainer(p, "proxy") {
		t.Fatalf("containers = %+v", p.Spec.Containers)
	}
}

func TestContainerIsNilWhenThePodHasNoSuchContainer(t *testing.T) {
	p := pod("app")

	if kube.Container(p, "proxy") != nil || kube.HasContainer(p, "proxy") {
		t.Fatal("found a container that is not there")
	}
}

func TestALabelOrAnnotationWithAnEmptyValueStillCounts(t *testing.T) {
	p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": ""}, Annotations: map[string]string{"acme.io/paused": ""}}}

	if !kube.HasLabel(p, "app") || !kube.HasAnnotation(p, "acme.io/paused") {
		t.Fatal("an empty value hides the key")
	}
	if kube.HasLabel(p, "other") || kube.HasAnnotation(p, "acme.io/other") {
		t.Fatal("found a key that is not there")
	}
}

func TestAnObjectIsDeletingOnceItHasADeletionTimestamp(t *testing.T) {
	now := metav1.Now()

	if kube.IsDeleting(&corev1.Pod{}) || !kube.IsDeleting(&corev1.Pod{ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: &now}}) {
		t.Fatal("IsDeleting does not follow the deletion timestamp")
	}
}

func TestAPodIsReadyOnlyWhenItsReadyConditionIsTrue(t *testing.T) {
	ready := func(status corev1.ConditionStatus) *corev1.Pod {
		return &corev1.Pod{Status: corev1.PodStatus{Conditions: []corev1.PodCondition{
			{Type: corev1.PodScheduled, Status: corev1.ConditionTrue},
			{Type: corev1.PodReady, Status: status},
		}}}
	}

	if !kube.PodReady(ready(corev1.ConditionTrue)) || kube.PodReady(ready(corev1.ConditionFalse)) || kube.PodReady(&corev1.Pod{}) {
		t.Fatal("PodReady does not follow the Ready condition")
	}
}

func TestSetEnvAddsAVariableAndReplacesOneOfTheSameNameEvenFromASource(t *testing.T) {
	c := &corev1.Container{Env: []corev1.EnvVar{{Name: "LOG_LEVEL", ValueFrom: &corev1.EnvVarSource{}}}}

	kube.SetEnv(c, "LOG_LEVEL", "debug")
	kube.SetEnv(c, "MODE", "fast")

	if len(c.Env) != 2 || c.Env[0].ValueFrom != nil || kube.Env(c, "LOG_LEVEL") != "debug" || kube.Env(c, "MODE") != "fast" {
		t.Fatalf("env = %+v", c.Env)
	}
	if kube.Env(c, "MISSING") != "" {
		t.Fatal("Env invents a value")
	}
}
