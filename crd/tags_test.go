package crd_test

import (
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"
	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/crd"
	ruleschema "github.com/capstan-operator/capstan/schema"
)

type tagSpec struct {
	Zero  string   `json:"zero,omitzero"`
	Empty string   `json:"empty,omitempty"`
	None  string   `json:"none"`
	List  []string `json:"list,omitzero"`
}

type tagged struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              tagSpec `json:"spec,omitzero"`
}

func (o *tagged) DeepCopyObject() runtime.Object { return o }

type emptyTagged struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              emptyTagSpec   `json:"spec,omitempty"`
	Status            emptyTagStatus `json:"status,omitempty"`
}

type emptyTagSpec struct {
	Name string   `json:"name"`
	Tags []string `json:"tags,omitempty"`
}

type emptyTagStatus struct {
	Message string `json:"message,omitempty"`
}

func (o *emptyTagged) DeepCopyObject() runtime.Object { return o }

type zeroTagged struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              zeroTagSpec   `json:"spec,omitzero"`
	Status            zeroTagStatus `json:"status,omitzero"`
}

type zeroTagSpec struct {
	Name string   `json:"name"`
	Tags []string `json:"tags,omitzero"`
}

type zeroTagStatus struct {
	Message string `json:"message,omitzero"`
}

func (o *zeroTagged) DeepCopyObject() runtime.Object { return o }

type stubShaped struct {
	operator.Resource

	Spec   stubSpec   `json:"spec,omitzero"`
	Status stubStatus `json:"status,omitzero"`
}

type stubSpec struct {
	// Message is copied into the status message.
	Message string `json:"message"`
}

type stubStatus struct {
	operator.Status

	// Message is the message the operator last copied from the spec.
	Message string `json:"message,omitempty"`
}

func (s *stubSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s,
		ruleschema.Field(&s.Message, ruleschema.Required(), ruleschema.Min(1)),
	)
}

func (o *stubShaped) DeepCopyObject() runtime.Object { return operator.Copy(o) }

func yamlOf(t *testing.T, obj runtime.Object) string {
	t.Helper()
	def, err := crd.For(group, obj)
	if err != nil {
		t.Fatal(err)
	}
	data, err := crd.YAML(def)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func TestAFieldWithOmitzeroIsOptional(t *testing.T) {
	out, err := crd.For(group, &tagged{})
	if err != nil {
		t.Fatal(err)
	}

	required := out.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Required
	for _, name := range []string{"zero", "list"} {
		for _, got := range required {
			if got == name {
				t.Errorf("spec required = %v, want %q to be optional", required, name)
			}
		}
	}
}

func TestAFieldWithOmitemptyIsStillOptional(t *testing.T) {
	out, err := crd.For(group, &tagged{})
	if err != nil {
		t.Fatal(err)
	}

	for _, got := range out.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Required {
		if got == "empty" {
			t.Errorf("field %q with omitempty is required", got)
		}
	}
}

func TestAFieldWithNeitherTagIsStillRequired(t *testing.T) {
	out, err := crd.For(group, &tagged{})
	if err != nil {
		t.Fatal(err)
	}

	got := out.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Required
	if len(got) != 1 || got[0] != "none" {
		t.Fatalf("spec required = %v, want [none]", got)
	}
}

func TestReplacingOmitemptyWithOmitzeroLeavesTheCRDIdentical(t *testing.T) {
	before, err := crd.For(group, &emptyTagged{})
	if err != nil {
		t.Fatal(err)
	}
	after, err := crd.For(group, &zeroTagged{})
	if err != nil {
		t.Fatal(err)
	}

	want := before.Spec.Versions[0].Schema.OpenAPIV3Schema
	got := after.Spec.Versions[0].Schema.OpenAPIV3Schema
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("schema changed when omitempty became omitzero (-omitempty +omitzero):\n%s", diff)
	}
}

func TestTheCRDOfTheMakeResourceStubShapeMatchesItsSnapshot(t *testing.T) {
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, yamlOf(t, &stubShaped{}))
}
