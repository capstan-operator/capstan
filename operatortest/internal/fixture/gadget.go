package fixture

import (
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
)

var GadgetGroupVersion = schema.GroupVersion{Group: "gadgets.example.org", Version: "v1beta1"}

// Gadget is a kind of another project.
type Gadget struct {
	operator.Resource

	Spec   GadgetSpec   `json:"spec"`
	Status GadgetStatus `json:"status"`
}

func (s *Gadget) DeepCopyObject() runtime.Object { return operator.Copy(s) }

type GadgetSpec struct {
	Size int32 `json:"size"`
}

type GadgetStatus struct {
	Phase string `json:"phase,omitempty"`
}

var Required = []operator.Kind{operator.KindOf(GadgetGroupVersion, &Gadget{})}
