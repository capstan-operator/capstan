package crd_test

import (
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/capstan-operator/capstan/crd"
	ruleschema "github.com/capstan-operator/capstan/schema"
)

type lockSpec struct {
	Region    string `json:"region,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
}

func (s *lockSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s,
		ruleschema.Field(&s.Region, ruleschema.Immutable()),
		ruleschema.Field(&s.Namespace, ruleschema.Immutable()),
		ruleschema.Field(&s.Name, ruleschema.Immutable()),
	)
}

type lock struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              lockSpec `json:"spec"`
}

func (l *lock) DeepCopyObject() runtime.Object { return l }

func lockSpecSchema(t *testing.T) apiextensionsv1.JSONSchemaProps {
	t.Helper()
	def, err := crd.For(group, &lock{})
	if err != nil {
		t.Fatal(err)
	}

	return def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]
}

func TestImmutableOnAnOptionalFieldAlsoForbidsSettingAndUnsettingIt(t *testing.T) {
	spec := lockSpecSchema(t)
	var region string
	for _, rule := range spec.XValidations {
		if rule.Message == "region is immutable" {
			region = rule.Rule
		}
	}
	env, err := cel.NewEnv(cel.Variable("self", cel.DynType), cel.Variable("oldSelf", cel.DynType))
	if err != nil {
		t.Fatal(err)
	}
	ast, issues := env.Compile(region)
	if issues.Err() != nil {
		t.Fatalf("rule %q: %v", region, issues.Err())
	}
	program, err := env.Program(ast)
	if err != nil {
		t.Fatal(err)
	}
	allowed := func(old, current map[string]any) bool {
		out, _, err := program.Eval(map[string]any{"self": current, "oldSelf": old})
		if err != nil {
			t.Fatal(err)
		}

		return out.Value() == true
	}

	cases := []struct {
		name     string
		old, now map[string]any
		want     bool
	}{
		{"unchanged and absent", map[string]any{}, map[string]any{}, true},
		{"unchanged and set", map[string]any{"region": "eu"}, map[string]any{"region": "eu"}, true},
		{"changed", map[string]any{"region": "eu"}, map[string]any{"region": "us"}, false},
		{"set later", map[string]any{}, map[string]any{"region": "eu"}, false},
		{"unset later", map[string]any{"region": "eu"}, map[string]any{}, false},
	}
	for _, c := range cases {
		if got := allowed(c.old, c.now); got != c.want {
			t.Errorf("%s: allowed = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestImmutableOnARequiredFieldStaysOnTheField(t *testing.T) {
	name := lockSpecSchema(t).Properties["name"]

	if len(name.XValidations) != 1 || name.XValidations[0].Rule != "self == oldSelf" {
		t.Fatalf("validations = %+v", name.XValidations)
	}
}

func TestImmutableOnAFieldNamedLikeACELKeywordEscapesIt(t *testing.T) {
	spec := lockSpecSchema(t)

	var found bool
	for _, rule := range spec.XValidations {
		found = found || rule.Message == "namespace is immutable" && rule.Rule == "has(self.__namespace__) == has(oldSelf.__namespace__) && (!has(self.__namespace__) || self.__namespace__ == oldSelf.__namespace__)"
	}
	if !found {
		t.Fatalf("validations = %+v", spec.XValidations)
	}
}

type specOnly struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              struct {
		Size int32 `json:"size"`
	} `json:"spec"`
}

func (o *specOnly) DeepCopyObject() runtime.Object { return o }

func (specOnly) Columns() []crd.Column {
	return []crd.Column{{Name: "Size", Type: "integer", JSONPath: ".spec.size"}, crd.AgeColumn()}
}

func TestColumnsOfAKindWithoutStatusAreKept(t *testing.T) {
	def, err := crd.For(group, &specOnly{})
	if err != nil {
		t.Fatal(err)
	}

	columns := def.Spec.Versions[0].AdditionalPrinterColumns

	if len(columns) != 2 || columns[0].Name != "Size" {
		t.Fatalf("columns = %+v", columns)
	}
}

type badName struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
}

func (o *badName) DeepCopyObject() runtime.Object { return o }
func (badName) Scope() crd.Scope                  { return crd.Cluster }
func (badName) Singleton() string                 { return "Not_A_Name" }

func TestASingletonNameThatIsNotAValidObjectNameIsRejected(t *testing.T) {
	_, err := crd.For(group, &badName{})

	if err == nil || !strings.Contains(err.Error(), `"Not_A_Name"`) {
		t.Fatalf("err = %v", err)
	}
}
