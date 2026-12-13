package operator

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func statefulSet(replicas, ready int32) *appsv1.StatefulSet {
	sts := &appsv1.StatefulSet{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "StatefulSet"},
		ObjectMeta: metav1.ObjectMeta{Name: "sessions", Generation: 1},
		Spec:       appsv1.StatefulSetSpec{Replicas: ptr.To(replicas)},
		Status:     appsv1.StatefulSetStatus{ObservedGeneration: 1, Replicas: replicas, ReadyReplicas: ready, CurrentReplicas: replicas, UpdatedReplicas: replicas},
	}

	return sts
}

func TestReadyWhenEveryObjectIsCurrent(t *testing.T) {
	got, err := computeReady([]client.Object{statefulSet(2, 2), &corev1.Service{}})

	if err != nil || got.status != metav1.ConditionTrue || got.reason != "Ready" {
		t.Fatalf("verdict = %+v, err = %v", got, err)
	}
}

func TestProgressingCarriesTheKstatusMessageOfTheObjectInProgress(t *testing.T) {
	got, err := computeReady([]client.Object{statefulSet(3, 1)})

	if err != nil || got.status != metav1.ConditionFalse || got.reason != "Progressing" || got.message != "StatefulSet sessions: Ready: 1/3" {
		t.Fatalf("verdict = %+v, err = %v", got, err)
	}
}

func TestFailedOutranksProgressing(t *testing.T) {
	deadline := &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: "web", Generation: 1},
		Spec:       appsv1.DeploymentSpec{Replicas: ptr.To[int32](1)},
		Status: appsv1.DeploymentStatus{ObservedGeneration: 1, Conditions: []appsv1.DeploymentCondition{
			{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse, Reason: "ProgressDeadlineExceeded"},
		}},
	}

	got, err := computeReady([]client.Object{statefulSet(3, 0), deadline})

	if err != nil || got.reason != "Failed" {
		t.Fatalf("verdict = %+v, err = %v", got, err)
	}
}

func TestAnExplicitReadinessReplacesTheComputedVerdict(t *testing.T) {
	computed := verdict{status: metav1.ConditionTrue, reason: "Ready"}

	got := computed.withOverride(&Readiness{Reason: "OnHold", Message: "paused"})

	if got.status != metav1.ConditionFalse || got.reason != "OnHold" || got.message != "paused" {
		t.Fatalf("verdict = %+v", got)
	}
}

func TestAnExplicitUnknownReadinessProducesConditionUnknown(t *testing.T) {
	computed := verdict{status: metav1.ConditionTrue, reason: "Ready"}

	got := computed.withOverride(Apply().Unknown("BackendDown", "timeout after %ds", 5).Readiness())

	if got.status != metav1.ConditionUnknown || got.reason != "BackendDown" || got.message != "timeout after 5s" {
		t.Fatalf("verdict = %+v", got)
	}
}

func TestWithOverrideFallsBackToReadyBoolWhenStatusIsEmpty(t *testing.T) {
	computed := verdict{status: metav1.ConditionFalse, reason: "Progressing"}

	got := computed.withOverride(&Readiness{Ready: true, Reason: "Done", Message: "ok"})

	if got.status != metav1.ConditionTrue || got.reason != "Done" || got.message != "ok" {
		t.Fatalf("verdict = %+v", got)
	}
}

func TestOwnedLeavesOutObjectsAnotherOwnerControls(t *testing.T) {
	subject := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "a", UID: "uid-a"}}
	other := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "b", UID: "uid-b"}}
	mine := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "mine"}}
	theirs := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "theirs"}}
	mine.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(subject, corev1.SchemeGroupVersion.WithKind("ConfigMap"))}
	theirs.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(other, corev1.SchemeGroupVersion.WithKind("ConfigMap"))}

	got := NewRequest(subject, theirs, mine).Owned[appsv1.StatefulSet]()

	if got != mine {
		t.Fatalf("Owned = %v, want the StatefulSet that the subject controls", got)
	}
}
