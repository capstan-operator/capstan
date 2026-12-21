package operator

import (
	"slices"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	"github.com/capstan-operator/capstan/internal/crdprops"
)

type schemaProps = apiextensionsv1.JSONSchemaProps

func normalizeReleased(def *apiextensionsv1.CustomResourceDefinition) {
	for i := range def.Spec.Versions {
		schema := def.Spec.Versions[i].Schema
		if schema == nil || schema.OpenAPIV3Schema == nil {
			continue
		}
		_ = crdprops.Walk(schema.OpenAPIV3Schema, nil, func(parent *schemaProps, name string, child, _ *schemaProps) error {
			refreshParentDefault(child)
			moveOptionalImmutable(parent, name, child)

			return nil
		})
	}
}

func dropAddedParentDefaults(old, current *apiextensionsv1.CustomResourceDefinition) {
	for _, cv := range current.Spec.Versions {
		for _, ov := range old.Spec.Versions {
			if cv.Name != ov.Name || cv.Schema == nil || ov.Schema == nil || cv.Schema.OpenAPIV3Schema == nil || ov.Schema.OpenAPIV3Schema == nil {
				continue
			}
			_ = crdprops.Walk(cv.Schema.OpenAPIV3Schema, ov.Schema.OpenAPIV3Schema, func(_ *schemaProps, _ string, child, before *schemaProps) error {
				dropAddedDefault(child, before)

				return nil
			})
		}
	}
}

func refreshParentDefault(child *schemaProps) {
	if child.Type != "object" || len(child.Required) != 0 || child.Default == nil || string(child.Default.Raw) != "{}" {
		return
	}
	if value, err := crdprops.ChildDefaults(*child); err == nil && value != nil {
		child.Default = value
	}
}

func dropAddedDefault(child, before *schemaProps) {
	if before == nil || child.Type != "object" || before.Type != "object" || len(before.Properties) != 0 || before.AdditionalProperties != nil || isTrue(before.XPreserveUnknownFields) || before.Default != nil || child.Default == nil {
		return
	}
	if value, err := crdprops.ChildDefaults(*child); err == nil && value != nil && string(value.Raw) == string(child.Default.Raw) {
		child.Default = nil
	}
}

func moveOptionalImmutable(parent *schemaProps, name string, child *schemaProps) {
	ident, ok := crdprops.CELIdentifier(name)
	at := slices.IndexFunc(child.XValidations, func(r apiextensionsv1.ValidationRule) bool { return r.Rule == crdprops.ImmutableRule })
	if !ok || at < 0 || slices.Contains(parent.Required, name) {
		return
	}
	parent.XValidations = append(parent.XValidations, apiextensionsv1.ValidationRule{Rule: crdprops.OptionalImmutableRule(ident), Message: child.XValidations[at].Message})
	child.XValidations = slices.Delete(child.XValidations, at, at+1)
	if len(child.XValidations) == 0 {
		child.XValidations = nil
	}
}
