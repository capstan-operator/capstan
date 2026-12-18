package v2

import (
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
)

var GroupVersion = schema.GroupVersion{Group: "widget.example.com", Version: "v2"}

type Widget struct {
	operator.Resource

	Spec   WidgetSpec   `json:"spec"`
	Status WidgetStatus `json:"status"`
}

func (w *Widget) DeepCopyObject() runtime.Object { return operator.Copy(w) }

type WidgetSpec struct {
	Dimensions Dimensions `json:"dimensions,omitzero"`
	Color      string     `json:"color,omitempty"`
	Weight     int32      `json:"weight,omitempty"`
}

type Dimensions struct {
	Size string `json:"size,omitempty"`
}

type WidgetStatus struct {
	operator.Status
}

type Gadget struct {
	operator.Resource

	Spec   GadgetSpec   `json:"spec"`
	Status WidgetStatus `json:"status"`
}

func (g *Gadget) DeepCopyObject() runtime.Object { return operator.Copy(g) }

type GadgetSpec struct {
	Total int32  `json:"total,omitempty"`
	Label string `json:"label,omitempty"`
}

var Resources = []operator.Kind{
	operator.KindOf(GroupVersion, &Widget{}),
	operator.KindOf(GroupVersion, &Gadget{}),
}
