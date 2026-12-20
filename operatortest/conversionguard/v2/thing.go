package v2

import (
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
)

var GroupVersion = schema.GroupVersion{Group: "guard.example.com", Version: "v2"}

type Tag string

type Tier struct {
	Level string `json:"level,omitempty"`
}

type Thing struct {
	operator.Resource

	Spec   ThingSpec   `json:"spec"`
	Status ThingStatus `json:"status"`
}

func (t *Thing) DeepCopyObject() runtime.Object { return operator.Copy(t) }

type ThingSpec struct {
	*Tier
	Tag

	Name  string `json:"name,omitempty"`
	Extra string `json:"extra,omitempty"`
}

type ThingStatus struct {
	operator.Status

	Phase string `json:"phase,omitempty"`
}

var Resources = []operator.Kind{operator.KindOf(GroupVersion, &Thing{})}
