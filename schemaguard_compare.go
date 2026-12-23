package operator

import (
	"fmt"
	"slices"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/crdify/pkg/config"
	"sigs.k8s.io/crdify/pkg/validations"
	"sigs.k8s.io/crdify/pkg/validations/crd/existingfieldremoval"
	"sigs.k8s.io/crdify/pkg/validations/crd/scope"
	"sigs.k8s.io/crdify/pkg/validations/crd/storedversionremoval"
	"sigs.k8s.io/crdify/pkg/validations/property"
)

const structureValidationName = "capstan-structure"

func guardRegistry() validations.Registry {
	registry := validations.NewRegistry()
	existingfieldremoval.Register(registry)
	scope.Register(registry)
	storedversionremoval.Register(registry)
	property.RegisterDefault(registry)
	property.RegisterEnum(registry)
	property.RegisterMaximum(registry)
	property.RegisterMaxItems(registry)
	property.RegisterMaxLength(registry)
	property.RegisterMaxProperties(registry)
	property.RegisterMinimum(registry)
	property.RegisterMinItems(registry)
	property.RegisterMinLength(registry)
	property.RegisterMinProperties(registry)
	property.RegisterRequired(registry)
	property.RegisterType(registry)
	property.RegisterDescription(registry)
	property.RegisterPattern(registry)
	property.RegisterNullable(registry)
	registry.Register(structureValidationName, func(map[string]any) (validations.Validation, error) { return &structure{}, nil })

	return registry
}

type structure struct{ enforcement config.EnforcementPolicy }

func (*structure) Name() string { return structureValidationName }

func (s *structure) SetEnforcement(policy config.EnforcementPolicy) { s.enforcement = policy }

func (s *structure) Compare(a, b *apiextensionsv1.JSONSchemaProps) validations.ComparisonResult {
	errs := slices.DeleteFunc([]error{
		validationsAdded(a.XValidations, b.XValidations),
		formatChanged(a.Format, b.Format),
		flagChanged("x-kubernetes-preserve-unknown-fields", a.XPreserveUnknownFields, b.XPreserveUnknownFields),
		flagChanged("x-kubernetes-int-or-string", &a.XIntOrString, &b.XIntOrString),
		listKeysChanged(a.XListMapKeys, b.XListMapKeys),
	}, func(err error) bool { return err == nil })

	a.XValidations, b.XValidations = nil, nil
	a.Format, b.Format = "", ""
	a.XPreserveUnknownFields, b.XPreserveUnknownFields = nil, nil
	a.XIntOrString, b.XIntOrString = false, false
	a.XListMapKeys, b.XListMapKeys = nil, nil

	dropSharedValueSchemas(a, b)

	return validations.HandleErrors(s.Name(), s.enforcement, errs...)
}

// crdify compares a map value schema again at its own path, so the parent leaves it out.
func dropSharedValueSchemas(a, b *apiextensionsv1.JSONSchemaProps) {
	if a.AdditionalProperties == nil || b.AdditionalProperties == nil || a.AdditionalProperties.Schema == nil || b.AdditionalProperties.Schema == nil {
		return
	}
	a.AdditionalProperties.Schema, b.AdditionalProperties.Schema = nil, nil
}

func validationsAdded(old, current apiextensionsv1.ValidationRules) error {
	same := func(x, y apiextensionsv1.ValidationRule) bool {
		return x.Rule == y.Rule && ptr.Equal(x.Reason, y.Reason) && x.FieldPath == y.FieldPath && ptr.Equal(x.OptionalOldSelf, y.OptionalOldSelf)
	}
	var added []string
	for _, rule := range current {
		if !slices.ContainsFunc(old, func(o apiextensionsv1.ValidationRule) bool { return same(o, rule) }) {
			added = append(added, rule.Rule)
		}
	}
	if len(added) == 0 {
		return nil
	}

	return fmt.Errorf("x-kubernetes-validations added or changed: %q", added)
}

func formatChanged(old, current string) error {
	if old == current || old == "" && current == "duration" {
		return nil
	}

	return fmt.Errorf("format changed: %q -> %q", old, current)
}

func flagChanged(name string, old, current *bool) error {
	if isTrue(old) == isTrue(current) {
		return nil
	}

	return fmt.Errorf("%s changed: %t -> %t", name, isTrue(old), isTrue(current))
}

func listKeysChanged(old, current []string) error {
	if slices.Equal(old, current) {
		return nil
	}

	return fmt.Errorf("x-kubernetes-list-map-keys changed: %v -> %v", old, current)
}

func isTrue(b *bool) bool { return b != nil && *b }
