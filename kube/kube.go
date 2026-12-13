// Package kube holds plain functions over the Kubernetes types an operator reads and changes.
package kube

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Container returns the container of the pod with that name, or nil when there is none.
func Container(pod *corev1.Pod, name string) *corev1.Container {
	for i := range pod.Spec.Containers {
		if pod.Spec.Containers[i].Name == name {
			return &pod.Spec.Containers[i]
		}
	}

	return nil
}

// HasContainer tells whether the pod has a container with that name.
func HasContainer(pod *corev1.Pod, name string) bool { return Container(pod, name) != nil }

// HasLabel tells whether the object carries the label, whatever its value.
func HasLabel(obj metav1.Object, key string) bool {
	_, ok := obj.GetLabels()[key]

	return ok
}

// HasAnnotation tells whether the object carries the annotation, whatever its value.
func HasAnnotation(obj metav1.Object, key string) bool {
	_, ok := obj.GetAnnotations()[key]

	return ok
}

// IsDeleting tells whether the object has a deletion timestamp.
func IsDeleting(obj metav1.Object) bool { return obj.GetDeletionTimestamp() != nil }

// PodReady tells whether the Ready condition of the pod is True.
func PodReady(pod *corev1.Pod) bool {
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}

	return false
}

// Env returns the value of the variable, or an empty string when the container sets none or takes it from a source.
func Env(container *corev1.Container, name string) string {
	for _, e := range container.Env {
		if e.Name == name {
			return e.Value
		}
	}

	return ""
}

// SetEnv sets the variable to a plain value. It replaces a variable of that name, wherever its value came from.
func SetEnv(container *corev1.Container, name, value string) {
	for i := range container.Env {
		if container.Env[i].Name == name {
			container.Env[i] = corev1.EnvVar{Name: name, Value: value}

			return
		}
	}
	container.Env = append(container.Env, corev1.EnvVar{Name: name, Value: value})
}
