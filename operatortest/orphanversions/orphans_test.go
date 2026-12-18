package orphanversions_test

import (
	"slices"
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

var v1Resources = []operator.Kind{
	operator.KindOf(schema.GroupVersion{Group: "orphan.example.com", Version: "v1"}, &Orphan{}),
}

func TestAKindWithTwoVersionsAndNoConversionBetweenThemIsRefused(t *testing.T) {
	if _, err := operator.CustomResourceDefinitions(operator.Options{Resources: v1Resources}, crd.ConversionService{}); err != nil {
		t.Fatalf("one version: %v", err)
	}

	_, err := operator.CustomResourceDefinitions(operator.Options{Resources: slices.Concat(v1Resources, v2.Resources)}, crd.ConversionService{})

	if err == nil || !strings.Contains(err.Error(), "Orphan v1 has no conversion to v2: add operator.Converts(...) to Conversions in bootstrap") {
		t.Fatalf("err = %v", err)
	}
}

type loose struct{ operator.Resource }

func (l *loose) DeepCopyObject() runtime.Object { return operator.Copy(l) }

func TestBootRefusesAConversionToAKindThatIsNotInResources(t *testing.T) {
	opts := operator.Options{
		Resources:   v2.Resources,
		Conversions: []operator.Conversion{operator.Converts(func(_ *loose, _ *v2.Orphan) {}, func(_ *v2.Orphan, _ *loose) {})},
	}

	_, err := operator.Boot(t.Context(), opts)

	if err == nil || !strings.Contains(err.Error(), "loose is not in Options.Resources: add operator.KindOf(orphanversions_test.GroupVersion, &orphanversions_test.loose{}) to Resources in bootstrap") {
		t.Fatalf("err = %v", err)
	}
}

func TestBootRefusesAKindWithTwoVersionsAndNoConversion(t *testing.T) {
	_, err := operator.Boot(t.Context(), operator.Options{Resources: slices.Concat(v1Resources, v2.Resources)})

	if err == nil || !strings.Contains(err.Error(), "Orphan v1 has no conversion to v2: add operator.Converts(...) to Conversions in bootstrap") {
		t.Fatalf("err = %v", err)
	}
}
