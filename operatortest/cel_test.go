package operatortest

import (
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/crd"
	opschema "github.com/capstan-operator/capstan/schema"
)

type celSpec struct {
	Retention int32             `json:"retention,omitempty"`
	Quota     resource.Quantity `json:"quota,omitzero"`
	Endpoint  string            `json:"endpoint,omitempty"`
	Tags      []string          `json:"tags,omitempty"`
	Blocks    []celBlock        `json:"blocks,omitempty"`
}

type celBlock struct {
	Kind string `json:"kind,omitempty"`
}

var celRules []opschema.Rule

func (s *celSpec) Rules() opschema.Rules {
	return opschema.For(s, opschema.Each(&s.Blocks, func(b *celBlock) opschema.Rules {
		return opschema.For(b, blockRules...)
	}), opschema.CEL(celRules[0].(opschema.CELRule).Rule, "m"))
}

var blockRules []opschema.Rule

type celBucket struct {
	operator.Resource
	Spec celSpec `json:"spec"`
}

func (c *celBucket) DeepCopyObject() runtime.Object { return operator.Copy(c) }

func definitionOf(t *testing.T, rule string, block ...string) []*apiextensionsv1.CustomResourceDefinition {
	t.Helper()
	celRules = []opschema.Rule{opschema.CEL(rule, "m")}
	blockRules = nil
	for _, b := range block {
		blockRules = append(blockRules, opschema.CEL(b, "m"))
	}
	def, err := crd.For(schema.GroupVersion{Group: "example.com", Version: "v1"}, &celBucket{})
	if err != nil {
		t.Fatal(err)
	}

	return []*apiextensionsv1.CustomResourceDefinition{def}
}

func TestABadCELRuleNamesTheKindThePathTheRuleAndTheCompilerError(t *testing.T) {
	problems := celProblems(t.Context(), definitionOf(t, "self.retension >= 90"))

	want := `celBucket: spec x-kubernetes-validations[0] "self.retension >= 90": 1:`
	if len(problems) != 1 || !strings.HasPrefix(problems[0], want) || !strings.Contains(problems[0], "undefined field 'retension'") {
		t.Fatalf("problems = %q", problems)
	}
}

func TestABadCELRuleOnAListItemNamesTheItemPath(t *testing.T) {
	problems := celProblems(t.Context(), definitionOf(t, "true", "self.knd == 'a'"))

	if len(problems) != 1 || !strings.Contains(problems[0], "spec blocks items x-kubernetes-validations[0]") || !strings.Contains(problems[0], "undefined field 'knd'") {
		t.Fatalf("problems = %q", problems)
	}
}

func TestACELRuleOverTheCostLimitFails(t *testing.T) {
	rule := "self.tags.all(a, self.tags.all(b, self.tags.all(c, self.tags.all(d, a + b + c + d != ''))))"

	problems := celProblems(t.Context(), definitionOf(t, rule))

	if len(problems) == 0 || !strings.Contains(strings.Join(problems, "\n"), "estimated rule cost") {
		t.Fatalf("problems = %q", problems)
	}
}

func TestValidCELRulesPassWithKubernetesFunctionsAndOnListItems(t *testing.T) {
	defs := definitionOf(t,
		"self.retention >= 90 && quantity(self.quota).isLessThan(quantity('10Gi')) && isURL(self.endpoint)",
		"self.kind != 'none'",
	)

	if problems := celProblems(t.Context(), defs); len(problems) != 0 {
		t.Fatalf("problems = %q", problems)
	}
}

type celPlain struct {
	operator.Resource
	Spec struct {
		Size int `json:"size,omitempty"`
	} `json:"spec"`
	Meta metav1.ObjectMeta `json:"-"`
}

func (c *celPlain) DeepCopyObject() runtime.Object { return operator.Copy(c) }

func TestAResourceWithNoCELRulesPasses(t *testing.T) {
	def, err := crd.For(schema.GroupVersion{Group: "example.com", Version: "v1"}, &celPlain{})
	if err != nil {
		t.Fatal(err)
	}

	if problems := celProblems(t.Context(), []*apiextensionsv1.CustomResourceDefinition{def}); len(problems) != 0 {
		t.Fatalf("problems = %q", problems)
	}
}
