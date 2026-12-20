package v1

import (
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
	v2 "github.com/capstan-operator/capstan/operatortest/conversionguard/v2"
)

var GroupVersion = schema.GroupVersion{Group: "guard.example.com", Version: "v1"}

type Thing struct {
	operator.Resource

	Spec   ThingSpec   `json:"spec"`
	Status ThingStatus `json:"status"`
}

func (t *Thing) DeepCopyObject() runtime.Object { return operator.Copy(t) }

type ThingSpec struct {
	Name string `json:"name,omitempty"`
}

type ThingStatus struct {
	operator.Status
}

func ToV2(_ *Thing, _ *v2.Thing) {}

func FromV2(_ *v2.Thing, _ *Thing) {}

var Resources = []operator.Kind{operator.KindOf(GroupVersion, &Thing{})}

var Conversions = []operator.Conversion{operator.Converts(ToV2, FromV2)}
