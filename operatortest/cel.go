package operatortest

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/install"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/validation"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/crd"
)

var (
	celScheme    = newCELScheme()
	schemaStep   = regexp.MustCompile(`\.?properties\[([^\]]+)\]`)
	versionIndex = regexp.MustCompile(`versions\[(\d+)\]`)
	compilation  = regexp.MustCompile(`^compilation failed: ERROR: <input>:`)
)

func newCELScheme() *runtime.Scheme {
	scheme := runtime.NewScheme()
	install.Install(scheme)

	return scheme
}

func assertCELRulesCompile(t testing.TB, opts operator.Options) {
	t.Helper()
	defs, err := operator.CustomResourceDefinitions(opts, crd.ConversionService{Name: "operator", Namespace: "operator"})
	if err != nil {
		t.Fatalf("build the CRDs: %v", err)
	}
	if problems := celProblems(t.Context(), defs); len(problems) > 0 {
		t.Fatalf("%s", strings.Join(problems, "\n"))
	}
}

func celProblems(ctx context.Context, defs []*apiextensionsv1.CustomResourceDefinition) []string {
	var out []string
	for _, def := range defs {
		internal := &apiextensions.CustomResourceDefinition{}
		if err := celScheme.Convert(def, internal, nil); err != nil {
			out = append(out, def.Spec.Names.Kind+": "+err.Error())

			continue
		}
		for _, failure := range validation.ValidateCustomResourceDefinition(ctx, internal) {
			if strings.Contains(failure.Field, "x-kubernetes-validations") {
				out = append(out, def.Spec.Names.Kind+": "+celMessage(internal, failure))
			}
		}
	}

	return out
}

func celMessage(def *apiextensions.CustomResourceDefinition, failure *field.Error) string {
	path := failure.Field
	if _, after, found := strings.Cut(path, "openAPIV3Schema"); found {
		path = after
	}
	path = strings.TrimSuffix(path, ".rule")
	path = strings.TrimSpace(schemaStep.ReplaceAllString(path, " $1"))
	path = strings.ReplaceAll(strings.ReplaceAll(path, ".items", " items"), ".x-kubernetes", " x-kubernetes")
	path = strings.TrimSpace(path)

	detail := compilation.ReplaceAllString(failure.Detail, "")
	if detail == failure.Detail {
		detail = strings.TrimPrefix(detail, "compilation failed: ")
	}

	return path + " " + ruleOf(def, failure) + ": " + detail
}

func ruleOf(def *apiextensions.CustomResourceDefinition, failure *field.Error) string {
	if rule, ok := failure.BadValue.(apiextensions.ValidationRule); ok && rule.Rule != "" {
		return strconv.Quote(rule.Rule)
	}
	if rule, ok := failure.BadValue.(string); ok && rule != "" {
		return strconv.Quote(rule)
	}
	root := schemaOf(def, failure.Field)
	if root == nil {
		return `""`
	}
	rules := map[string]string{}
	collectRules(root, "", rules)
	key := strings.TrimSuffix(failure.Field[strings.Index(failure.Field, "openAPIV3Schema")+len("openAPIV3Schema"):], ".rule")
	key = strings.TrimSpace(schemaStep.ReplaceAllString(key, " $1"))
	key = strings.ReplaceAll(strings.ReplaceAll(key, ".items", " items"), ".x-kubernetes", " x-kubernetes")

	return strconv.Quote(rules[strings.TrimSpace(key)])
}

func schemaOf(def *apiextensions.CustomResourceDefinition, path string) *apiextensions.JSONSchemaProps {
	matches := versionIndex.FindStringSubmatch(path)
	if matches == nil {
		if def.Spec.Validation == nil {
			return nil
		}

		return def.Spec.Validation.OpenAPIV3Schema
	}
	version, _ := strconv.Atoi(matches[1])
	if version >= len(def.Spec.Versions) || def.Spec.Versions[version].Schema == nil {
		return nil
	}

	return def.Spec.Versions[version].Schema.OpenAPIV3Schema
}

func collectRules(s *apiextensions.JSONSchemaProps, label string, out map[string]string) {
	if s == nil {
		return
	}
	for i, rule := range s.XValidations {
		out[strings.TrimSpace(label+" x-kubernetes-validations["+strconv.Itoa(i)+"]")] = rule.Rule
	}
	for name, property := range s.Properties {
		collectRules(&property, label+" "+name, out)
	}
	if s.Items != nil {
		collectRules(s.Items.Schema, label+" items", out)
	}
	if s.AdditionalProperties != nil {
		collectRules(s.AdditionalProperties.Schema, label+" additionalProperties", out)
	}
}
