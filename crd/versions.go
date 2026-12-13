package crd

import (
	"fmt"
	"slices"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/version"
	"k8s.io/utils/ptr"
)

// ConversionPath is where the API server sends conversion requests.
const ConversionPath = "/convert"

// ConversionService is the Service that serves the conversion webhook.
type ConversionService struct {
	Name      string
	Namespace string
}

// Merge joins the CRDs of one kind into one CRD, with the newest version stored and a conversion webhook.
func Merge(defs []*apiextensionsv1.CustomResourceDefinition, service ConversionService) ([]*apiextensionsv1.CustomResourceDefinition, error) {
	var order []string
	byName := map[string][]*apiextensionsv1.CustomResourceDefinition{}
	for _, def := range defs {
		if _, seen := byName[def.Name]; !seen {
			order = append(order, def.Name)
		}
		byName[def.Name] = append(byName[def.Name], def)
	}

	out := make([]*apiextensionsv1.CustomResourceDefinition, 0, len(order))
	for _, name := range order {
		merged, err := mergeVersions(byName[name], service)
		if err != nil {
			return nil, err
		}
		out = append(out, merged)
	}

	return out, nil
}

func mergeVersions(defs []*apiextensionsv1.CustomResourceDefinition, service ConversionService) (*apiextensionsv1.CustomResourceDefinition, error) {
	if len(defs) == 1 {
		return defs[0], nil
	}

	slices.SortStableFunc(defs, func(a, b *apiextensionsv1.CustomResourceDefinition) int {
		return version.CompareKubeAwareVersionStrings(b.Spec.Versions[0].Name, a.Spec.Versions[0].Name)
	})
	merged := defs[0].DeepCopy()
	merged.Spec.Versions = nil
	for i, def := range defs {
		if def.Spec.Scope != merged.Spec.Scope {
			return nil, fmt.Errorf("%s: version %s is %s and version %s is %s", def.Name, defs[0].Spec.Versions[0].Name, merged.Spec.Scope, def.Spec.Versions[0].Name, def.Spec.Scope)
		}
		for _, v := range def.Spec.Versions {
			if slices.ContainsFunc(merged.Spec.Versions, func(have apiextensionsv1.CustomResourceDefinitionVersion) bool { return have.Name == v.Name }) {
				return nil, fmt.Errorf("%s: version %s is registered twice", def.Name, v.Name)
			}
			v.Storage = i == 0
			merged.Spec.Versions = append(merged.Spec.Versions, v)
		}
	}
	merged.Spec.Conversion = &apiextensionsv1.CustomResourceConversion{
		Strategy: apiextensionsv1.WebhookConverter,
		Webhook: &apiextensionsv1.WebhookConversion{
			ConversionReviewVersions: []string{"v1"},
			ClientConfig: &apiextensionsv1.WebhookClientConfig{Service: &apiextensionsv1.ServiceReference{
				Name:      service.Name,
				Namespace: service.Namespace,
				Path:      ptr.To(ConversionPath),
				Port:      ptr.To(int32(443)),
			}},
		},
	}

	return merged, nil
}

// StoredVersion returns the version the CRD stores.
func StoredVersion(def *apiextensionsv1.CustomResourceDefinition) string {
	for _, v := range def.Spec.Versions {
		if v.Storage {
			return v.Name
		}
	}

	return ""
}
