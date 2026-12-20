package crd_test

import (
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/capstan-operator/capstan/crd"
	ruleschema "github.com/capstan-operator/capstan/schema"
)

type shape[S any] struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              S `json:"spec"`
}

func (o *shape[S]) DeepCopyObject() runtime.Object { return o }

type tier struct {
	Level string `json:"level,omitempty"`
}

func (t *tier) Rules() ruleschema.Rules {
	return ruleschema.For(t, ruleschema.Field(&t.Level, ruleschema.In("gold", "silver")))
}

type ownRulesSpec struct {
	tier
	Name string `json:"name,omitempty"`
}

func (s *ownRulesSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s, ruleschema.Field(&s.Name, ruleschema.Pattern(`^[a-z]+$`)))
}

type promotedRulesSpec struct {
	tier
}

func TestTheRulesOfAnEmbeddedTypeApplyEvenWhenTheOuterTypeHasItsOwn(t *testing.T) {
	def, err := crd.For(group, &shape[ownRulesSpec]{})
	if err != nil {
		t.Fatal(err)
	}

	spec := def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties

	if len(spec["level"].Enum) != 2 || spec["name"].Pattern != `^[a-z]+$` {
		t.Fatalf("level = %+v, name = %+v", spec["level"], spec["name"])
	}
}

func TestTheRulesOfAnEmbeddedTypeApplyOnceWhenTheOuterTypeInheritsThem(t *testing.T) {
	def, err := crd.For(group, &shape[promotedRulesSpec]{})
	if err != nil {
		t.Fatal(err)
	}

	level := def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties["level"]

	if len(level.Enum) != 2 {
		t.Fatalf("enum = %+v", level.Enum)
	}
}

type loopSpec struct {
	*loopSpec
	Name string `json:"name"`
}

func TestAnEmbeddedTypeThatContainsItselfIsAnErrorNotAStackOverflow(t *testing.T) {
	_, err := crd.For(group, &shape[loopSpec]{Spec: loopSpec{loopSpec: &loopSpec{}}})

	if err == nil || !strings.Contains(err.Error(), "contains itself") {
		t.Fatalf("err = %v", err)
	}
}

type Label string

type labelledSpec struct {
	Label
	hidden string
}

func TestAnEmbeddedNonStructIsAFieldNamedAfterItsTypeAndAnUnexportedOneIsSkipped(t *testing.T) {
	def, err := crd.For(group, &shape[labelledSpec]{Spec: labelledSpec{hidden: "x"}})
	if err != nil {
		t.Fatal(err)
	}

	spec := def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties

	if spec["Label"].Type != "string" || len(spec) != 1 {
		t.Fatalf("properties = %+v", spec)
	}
}

type diskSpec struct {
	Size int `json:"size,omitempty"`
}

type parentFirstSpec struct {
	Disk diskSpec `json:"disk"`
}

func (s *parentFirstSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s,
		ruleschema.Field(&s.Disk, ruleschema.Default(map[string]any{})),
		ruleschema.Field(&s.Disk.Size, ruleschema.Default(5)),
	)
}

type childFirstSpec struct {
	Disk diskSpec `json:"disk"`
}

func (s *childFirstSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s,
		ruleschema.Field(&s.Disk.Size, ruleschema.Default(5)),
		ruleschema.Field(&s.Disk, ruleschema.Default(map[string]any{})),
	)
}

func TestADefaultOnAnObjectWithDefaultedChildrenFailsWhateverTheOrderOfTheRules(t *testing.T) {
	_, parentFirst := crd.For(group, &shape[parentFirstSpec]{})
	_, childFirst := crd.For(group, &shape[childFirstSpec]{})

	if parentFirst == nil || childFirst == nil {
		t.Fatalf("parent first = %v, child first = %v", parentFirst, childFirst)
	}
}

type nestedDefaults struct {
	Disk diskSpec `json:"disk"`
}

type itemsSpec struct {
	Groups []nestedDefaults          `json:"groups,omitempty"`
	ByName map[string]nestedDefaults `json:"byName,omitempty"`
}

func (s *itemsSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s,
		ruleschema.Each(&s.Groups, func(g *nestedDefaults) ruleschema.Rules {
			return ruleschema.For(g, ruleschema.Field(&g.Disk.Size, ruleschema.Default(5)))
		}),
	)
}

func TestTheObjectsInsideListItemsAndMapValuesGetTheDefaultOfTheirDefaultedChildren(t *testing.T) {
	def, err := crd.For(group, &shape[itemsSpec]{})
	if err != nil {
		t.Fatal(err)
	}

	spec := def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties
	disk := spec["groups"].Items.Schema.Properties["disk"]

	if disk.Default == nil || string(disk.Default.Raw) != `{"size":5}` {
		t.Fatalf("disk default = %+v", disk.Default)
	}
}

func TestRefreshingParentDefaultsReachesMapValues(t *testing.T) {
	size := apiextensionsv1.JSONSchemaProps{Type: "integer", Default: &apiextensionsv1.JSON{Raw: []byte("5")}}
	disk := apiextensionsv1.JSONSchemaProps{
		Type:       "object",
		Properties: map[string]apiextensionsv1.JSONSchemaProps{"size": size},
		Default:    &apiextensionsv1.JSON{Raw: []byte("{}")},
	}
	value := apiextensionsv1.JSONSchemaProps{Type: "object", Properties: map[string]apiextensionsv1.JSONSchemaProps{"disk": disk}}
	root := apiextensionsv1.JSONSchemaProps{Type: "object", Properties: map[string]apiextensionsv1.JSONSchemaProps{
		"byName": {Type: "object", AdditionalProperties: &apiextensionsv1.JSONSchemaPropsOrBool{Allows: true, Schema: &value}},
	}}
	def := &apiextensionsv1.CustomResourceDefinition{Spec: apiextensionsv1.CustomResourceDefinitionSpec{
		Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{Schema: &apiextensionsv1.CustomResourceValidation{OpenAPIV3Schema: &root}}},
	}}

	crd.RefreshParentDefaults(def)

	if got := string(value.Properties["disk"].Default.Raw); got != `{"size":5}` {
		t.Fatalf("default = %s", got)
	}
}
