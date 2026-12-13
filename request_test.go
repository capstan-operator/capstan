package operator

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type conditionCarrier interface{ Condition() metav1.Condition }

func secretIn(namespace, name string) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}}
}

func TestRequireReturnsAnErrorThatWritesKindMissingWhenTheObjectIsAbsent(t *testing.T) {
	r := NewRequest(sessions()).Reading()

	got, err := r.Require[corev1.Secret]("creds")

	var carrier conditionCarrier
	if got != nil || !errors.As(err, &carrier) {
		t.Fatalf("got = %v, err = %v", got, err)
	}
	if c := carrier.Condition(); c.Reason != "SecretMissing" || c.Status != metav1.ConditionFalse || c.Message != "Secret creds does not exist" {
		t.Fatalf("condition = %+v", c)
	}
}

func TestRequireReturnsTheObjectWhenItExists(t *testing.T) {
	creds := secretIn("cache", "creds")
	r := NewRequest(sessions()).Reading(creds)

	got, err := r.Require[corev1.Secret]("creds")

	if err != nil || got != creds {
		t.Fatalf("got = %v, err = %v", got, err)
	}
}

func TestGetReturnsNilWhenTheObjectIsAbsent(t *testing.T) {
	r := NewRequest(sessions()).Reading(secretIn("cache", "other"))

	got, err := r.Get[corev1.Secret]("creds")

	if got != nil || err != nil {
		t.Fatalf("got = %v, err = %v", got, err)
	}
}

func TestExistsTellsWhetherTheObjectIsThere(t *testing.T) {
	r := NewRequest(sessions()).Reading(secretIn("cache", "creds"))

	if !r.Exists[corev1.Secret]("creds") || r.Exists[corev1.Secret]("other") {
		t.Fatal("Exists does not follow the objects of the request")
	}
}

func TestExistsRemembersAFailedReadForTheReconcile(t *testing.T) {
	r := NewRequest(sessions())
	r.get = func(context.Context, client.Object, string, string) (client.Object, error) {
		return nil, errors.New("cache down")
	}

	exists := r.Exists[corev1.Secret]("creds")

	if exists || r.err == nil {
		t.Fatalf("exists = %v, err = %v", exists, r.err)
	}
}

func TestInReadsFromAnotherNamespace(t *testing.T) {
	r := NewRequest(sessions()).Reading(secretIn("vault", "creds"))

	here, _ := r.Get[corev1.Secret]("creds")
	there, err := r.Get[corev1.Secret]("creds", In("vault"))

	if here != nil || err != nil || there == nil {
		t.Fatalf("here = %v, there = %v, err = %v", here, there, err)
	}
}

func TestInAppliesToList(t *testing.T) {
	r := NewRequest(sessions()).Reading(secretIn("vault", "a"), secretIn("cache", "b"))

	got, err := r.List[corev1.Secret](nil, In("vault"))

	if err != nil || len(got) != 1 || got[0].Name != "a" {
		t.Fatalf("got = %v, err = %v", got, err)
	}
}

type observed struct {
	Resource
	Status struct{ Status }
}

func (o *observed) DeepCopyObject() runtime.Object { return Copy(o) }

func TestHasSpecChangedComparesTheGenerationWithTheObservedOne(t *testing.T) {
	subject := &observed{}
	subject.Generation = 3
	subject.Status.ObservedGeneration = 2
	r := NewRequest(subject)

	if !r.HasSpecChanged() {
		t.Fatal("generation 3 against observed 2 is a change")
	}
	subject.Status.ObservedGeneration = 3
	if r.HasSpecChanged() {
		t.Fatal("generation 3 against observed 3 is not a change")
	}
}

func TestIsReadyFollowsTheReadyConditionAsStored(t *testing.T) {
	subject := &observed{}
	r := NewRequest(subject)
	if r.IsReady() {
		t.Fatal("no condition is not ready")
	}

	for status, want := range map[metav1.ConditionStatus]bool{
		metav1.ConditionTrue:    true,
		metav1.ConditionFalse:   false,
		metav1.ConditionUnknown: false,
	} {
		subject.Status.Conditions = []metav1.Condition{{Type: "Ready", Status: status}}
		if got := r.IsReady(); got != want {
			t.Errorf("Ready=%s: IsReady() = %v, want %v", status, got, want)
		}
	}
}
