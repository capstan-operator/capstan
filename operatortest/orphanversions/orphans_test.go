package orphanversions_test

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/crd"
	v2 "github.com/capstan-operator/capstan/operatortest/orphanversions/v2"
)

type Orphan struct{ operator.Resource }

func (o *Orphan) DeepCopyObject() runtime.Object { return operator.Copy(o) }

func init() {
	operator.Register(schema.GroupVersion{Group: "orphan.example.com", Version: "v1"}, &Orphan{})
}

func TestAKindWithTwoVersionsAndNoConversionBetweenThemIsRefused(t *testing.T) {
	if _, err := operator.CustomResourceDefinitions(crd.ConversionService{}); err != nil {
		t.Fatalf("one version: %v", err)
	}
	v2.Register()

	_, err := operator.CustomResourceDefinitions(crd.ConversionService{})

	if err == nil || !strings.Contains(err.Error(), "Orphan v1 has no conversion to v2: call operator.Converts in the init of v1") {
		t.Fatalf("err = %v", err)
	}
}

type loose struct{ operator.Resource }

func (l *loose) DeepCopyObject() runtime.Object { return operator.Copy(l) }

func TestConvertsRefusesAVersionThatWasNotRegisteredFirst(t *testing.T) {
	defer func() {
		if got := recover(); got == nil || !strings.Contains(got.(string), "is not registered, call operator.Register before operator.Converts") {
			t.Fatalf("panic = %v", got)
		}
	}()

	operator.Converts(func(in *loose, out *v2.Orphan) {}, func(in *v2.Orphan, out *loose) {})
}
