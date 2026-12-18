package operator

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestBootNamesAControllerKindThatIsNotInResources(t *testing.T) {
	opts := lanternOptions()
	opts.Resources = nil

	_, err := Boot(t.Context(), opts)

	want := "Lantern is not in Options.Resources: add operator.KindOf(operator.GroupVersion, &operator.Lantern{}) to Resources in bootstrap"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v", err)
	}
}

func TestBootNamesAWebhookKindThatIsNotInResources(t *testing.T) {
	opts := lanternWebhookOptions()
	opts.Resources = nil

	_, err := Boot(t.Context(), opts)

	if err == nil || !strings.Contains(err.Error(), "Lantern is not in Options.Resources") {
		t.Fatalf("err = %v", err)
	}
}

func TestBootAcceptsKindsThatAreInResources(t *testing.T) {
	if _, err := Boot(t.Context(), lanternOptions()); err != nil {
		t.Fatal(err)
	}
}

func TestResourcesRefuseAResourceWhoseDeepCopyObjectDoesNotUseCopy(t *testing.T) {
	_, err := newKindSet([]Kind{KindOf(schema.GroupVersion{Group: "stray.example.com", Version: "v1"}, &strayKind{})}, nil)

	if err == nil || !strings.Contains(err.Error(), "strayKind has no list type") {
		t.Fatalf("err = %v", err)
	}
}

type strayKind struct{ Resource }

func (s *strayKind) DeepCopyObject() runtime.Object { c := *s; return &c }
