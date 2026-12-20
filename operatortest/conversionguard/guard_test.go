package conversionguard_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/crd"
	v1 "github.com/capstan-operator/capstan/operatortest/conversionguard/v1"
	v2 "github.com/capstan-operator/capstan/operatortest/conversionguard/v2"
)

func options() operator.Options {
	return operator.Options{Name: "guard", Resources: slices.Concat(v1.Resources, v2.Resources), Conversions: v1.Conversions}
}

func TestTheLostFieldsAnnotationCannotWriteStatusMetadataOrAFieldTheSourceVersionHolds(t *testing.T) {
	thing := &v1.Thing{Spec: v1.ThingSpec{Name: "kept"}}
	thing.Name = "t"
	thing.Annotations = map[string]string{operator.LostFieldsAnnotation(options(), thing): `{"status.phase":"hacked","metadata.finalizers":["x"],"metadata.name":"other","spec.name":"overwritten","spec.extra":"restored"}`}

	got, err := operator.ConvertTo(options(), thing, v2.GroupVersion)

	if err != nil {
		t.Fatal(err)
	}
	up := got.(*v2.Thing)
	if up.Status.Phase != "" || len(up.Finalizers) != 0 || up.Name != "t" || up.Spec.Name != "kept" {
		t.Fatalf("status %q, finalizers %v, name %q, spec.name %q", up.Status.Phase, up.Finalizers, up.Name, up.Spec.Name)
	}
	if up.Spec.Extra != "restored" {
		t.Fatalf("a spec field that v1 cannot hold is not restored: %q", up.Spec.Extra)
	}
}

func TestAV2StatusFieldIsNotKeptInTheLostFieldsAnnotationOfV1(t *testing.T) {
	thing := &v2.Thing{Spec: v2.ThingSpec{Extra: "x"}, Status: v2.ThingStatus{Phase: "Running"}}
	thing.Name = "t"

	got, err := operator.ConvertTo(options(), thing, v1.GroupVersion)

	if err != nil {
		t.Fatal(err)
	}
	kept := got.GetAnnotations()[operator.LostFieldsAnnotation(options(), got)]
	if strings.Contains(kept, "status") || !strings.Contains(kept, `"spec.extra":"x"`) {
		t.Fatalf("annotation = %q", kept)
	}
}

func TestAnEmbeddedPointerStructAndAnEmbeddedNamedStringSurviveARoundTripThroughV1(t *testing.T) {
	thing := &v2.Thing{Spec: v2.ThingSpec{Tier: &v2.Tier{Level: "gold"}, Tag: "blue", Name: "n"}}
	thing.Name = "t"

	down, err := operator.ConvertTo(options(), thing, v1.GroupVersion)
	if err != nil {
		t.Fatal(err)
	}
	back, err := operator.ConvertTo(options(), down, v2.GroupVersion)

	if err != nil {
		t.Fatal(err)
	}
	spec := back.(*v2.Thing).Spec
	if spec.Tier == nil || spec.Level != "gold" || spec.Tag != "blue" || spec.Name != "n" {
		t.Fatalf("spec = %+v", spec)
	}
}

func TestAConversionWithItsTypeArgumentsReversedIsRefused(t *testing.T) {
	reversed := operator.Converts(func(_ *v2.Thing, _ *v1.Thing) {}, func(_ *v1.Thing, _ *v2.Thing) {})
	opts := options()
	opts.Conversions = []operator.Conversion{reversed}

	_, err := operator.CustomResourceDefinitions(opts, crd.ConversionService{})

	if err == nil || !strings.Contains(err.Error(), "the first type argument must be the older version") {
		t.Fatalf("err = %v", err)
	}
}
