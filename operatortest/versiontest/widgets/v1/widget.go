package v1

import (
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
	v2 "github.com/capstan-operator/capstan/operatortest/versiontest/widgets/v2"
)

var GroupVersion = schema.GroupVersion{Group: "widget.example.com", Version: "v1"}

type Widget struct {
	operator.Resource

	Spec   WidgetSpec   `json:"spec"`
	Status WidgetStatus `json:"status"`
}

func (w *Widget) DeepCopyObject() runtime.Object { return operator.Copy(w) }

type WidgetSpec struct {
	Size  string `json:"size,omitempty"`
	Color string `json:"color,omitempty"`
}

type WidgetStatus struct {
	operator.Status
}

func ToV2(in *Widget, out *v2.Widget) { out.Spec.Dimensions.Size = in.Spec.Size }

func FromV2(in *v2.Widget, out *Widget) { out.Spec.Size = in.Spec.Dimensions.Size }

type Gadget struct {
	operator.Resource

	Spec   GadgetSpec   `json:"spec"`
	Status WidgetStatus `json:"status"`
}

func (g *Gadget) DeepCopyObject() runtime.Object { return operator.Copy(g) }

type GadgetSpec struct {
	Count int32  `json:"count,omitempty"`
	Label string `json:"label,omitempty"`
}

func GadgetToV2(in *Gadget, out *v2.Gadget) { out.Spec.Total = in.Spec.Count }

func GadgetFromV2(_ *v2.Gadget, _ *Gadget) {}

var Resources = []operator.Kind{
	operator.KindOf(GroupVersion, &Widget{}),
	operator.KindOf(GroupVersion, &Gadget{}),
}

var Conversions = []operator.Conversion{
	operator.Converts(ToV2, FromV2),
	operator.Converts(GadgetToV2, GadgetFromV2),
}
