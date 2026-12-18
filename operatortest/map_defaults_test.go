package operatortest_test

import (
	"slices"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/crd"
)

func TestAMapDefaultIsAnObjectDefaultOfTheFieldInTheCRD(t *testing.T) {
	defs, err := operator.CustomResourceDefinitions(cacheOptions(), crd.ConversionService{Name: "caches", Namespace: "caches"})
	if err != nil {
		t.Fatal(err)
	}

	index := slices.IndexFunc(defs, func(d *apiextensionsv1.CustomResourceDefinition) bool { return d.Spec.Names.Kind == "CacheSettings" })
	spec := defs[index].Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]
	labels := spec.Properties["labels"]
	if labels.Default == nil || string(labels.Default.Raw) != `{"tier":"gold"}` {
		t.Fatalf("labels default = %v", labels.Default)
	}
	if labels.AdditionalProperties == nil || labels.AdditionalProperties.Schema.Type != "string" {
		t.Fatalf("labels additionalProperties = %+v", labels.AdditionalProperties)
	}
}
