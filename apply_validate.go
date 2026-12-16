package operator

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	celvalidation "k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/defaulting"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
)

type objectSchema struct {
	root       *apiextensionsv1.JSONSchemaProps
	structural *structuralschema.Structural
	openapi    validation.SchemaValidator
}

func newObjectSchema(root *apiextensionsv1.JSONSchemaProps) (*objectSchema, error) {
	structural, err := structuralOf(root)
	if err != nil {
		return nil, err
	}
	internal := &apiextensions.JSONSchemaProps{}
	if err := apiextensionsv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(root, internal, nil); err != nil {
		return nil, err
	}
	openapi, _, err := validation.NewSchemaValidator(internal)
	if err != nil {
		return nil, err
	}

	return &objectSchema{root: root, structural: structural, openapi: openapi}, nil
}

func structuralOf(node *apiextensionsv1.JSONSchemaProps) (*structuralschema.Structural, error) {
	internal := &apiextensions.JSONSchemaProps{}
	if err := apiextensionsv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(node, internal, nil); err != nil {
		return nil, err
	}

	return structuralschema.NewStructural(internal)
}

func (s *objectSchema) defaulted(obj map[string]any) map[string]any {
	copied := runtime.DeepCopyJSON(obj)
	defaulting.Default(copied, s.structural)

	return copied
}

func (s *objectSchema) prune(obj map[string]any) {
	pruning.Prune(obj, s.structural, true)
}

func (s *objectSchema) validate(ctx context.Context, obj map[string]any) field.ErrorList {
	full := s.defaulted(normalizeNumbers(s.root, runtime.DeepCopyJSON(obj)).(map[string]any))
	errs := validation.ValidateCustomResource(nil, full, s.openapi)
	errs = append(errs, durationErrors(s.root, full, nil)...)
	if len(errs) > 0 {
		return errs
	}
	cel := celvalidation.NewValidator(s.structural, true, celconfig.PerCallLimit)
	if cel == nil {
		return nil
	}
	celErrs, _ := cel.Validate(ctx, nil, s.structural, full, nil, celconfig.RuntimeCELCostBudget)

	return celErrs
}

func celErrors(ctx context.Context, node *apiextensionsv1.JSONSchemaProps, path *field.Path, value any) (field.ErrorList, error) {
	structural, err := structuralOf(node)
	if err != nil {
		return nil, err
	}
	copied := runtime.DeepCopyJSONValue(value)
	defaulting.Default(copied, structural)
	cel := celvalidation.NewValidator(structural, false, celconfig.PerCallLimit)
	if cel == nil {
		return nil, nil
	}
	errs, _ := cel.Validate(ctx, path, structural, copied, nil, celconfig.RuntimeCELCostBudget)

	return errs, nil
}

var selfField = regexp.MustCompile(`self\.([A-Za-z_][A-Za-z0-9_]*)`)

func referencedFields(node *apiextensionsv1.JSONSchemaProps, failure *field.Error) []string {
	var found []string
	for _, rule := range node.XValidations {
		if !ruleFailed(rule, failure) {
			continue
		}
		for _, m := range selfField.FindAllStringSubmatch(rule.Rule+" "+rule.MessageExpression, -1) {
			if _, ok := node.Properties[m[1]]; ok && !slices.Contains(found, m[1]) {
				found = append(found, m[1])
			}
		}
	}
	slices.Sort(found)

	return found
}

func ruleFailed(rule apiextensionsv1.ValidationRule, failure *field.Error) bool {
	return failure.Detail == rule.Message || failure.Detail == "failed rule: "+strings.TrimSpace(rule.Rule) ||
		(rule.MessageExpression != "" && rule.Message == "")
}

func describeFailure(failure *field.Error) string {
	path := strings.TrimPrefix(failure.Field, "spec.")
	if failure.Type == field.ErrorTypeRequired {
		return fmt.Sprintf("%s is required", path)
	}
	switch {
	case failure.Field == "":
		return failure.Detail
	case failure.Type == field.ErrorTypeInvalid && failure.Detail != "":
		return fmt.Sprintf("%s: %s", path, failure.Detail)
	}

	return fmt.Sprintf("%s: %s", path, failure.ErrorBody())
}
