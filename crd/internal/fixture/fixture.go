package fixture

import (
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/capstan-operator/capstan/schema"
)

// Widget is a thing that a cluster runs.
type Widget struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   WidgetSpec   `json:"spec,omitempty"`
	Status WidgetStatus `json:"status,omitempty"`
}

type WidgetSpec struct {
	// Replicas is how many widgets exist.
	// It may be zero.
	Replicas int32  `json:"replicas"`
	Flavor   string `json:"flavor,omitempty"`
	// Name never changes.
	Name    string             `json:"name,omitempty"`
	Enabled bool               `json:"enabled,omitempty"`
	Weight  float64            `json:"weight,omitempty"`
	Count   int64              `json:"count,omitempty"`
	Ratio   *float32           `json:"ratio,omitempty"`
	Started *metav1.Time       `json:"started,omitempty"`
	Port    intstr.IntOrString `json:"port,omitempty"`
	Labels  map[string]string  `json:"labels,omitempty"`
	Tags    []string           `json:"tags,omitempty"`
	Memory  resource.Quantity  `json:"memory"`
	Storage Storage            `json:"storage,omitempty"`
	Disks   []Disk             `json:"disks,omitempty"`
	Ignored string             `json:"-"`
	Shared  `json:",inline"`
}

// Shared is mixed into the spec.
type Shared struct {
	// Region is where the widgets live.
	Region string `json:"region,omitempty"`
}

// Storage describes where widgets are kept.
type Storage struct {
	Class string `json:"class"`
}

type Disk struct {
	Name   string `json:"name"`
	SizeGB int32  `json:"sizeGB,omitempty"`
}

type WidgetStatus struct {
	Phase      string             `json:"phase,omitempty"`
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

func (s *WidgetSpec) Rules() schema.Rules {
	return schema.For(s,
		schema.Field(&s.Replicas, schema.Min(0), schema.Max(10), schema.Default(1)),
		schema.Field(&s.Flavor, schema.In("small", "large"), schema.Default("small")),
		schema.Field(&s.Name, schema.Pattern(`^[a-z]+$`), schema.Immutable()),
		schema.Field(&s.Storage.Class, schema.Immutable()),
		schema.Field(&s.Region, schema.Required()),
		schema.CEL("self.replicas > 0 || !self.enabled", "an enabled widget needs replicas"),
	)
}

func (Widget) ShortNames() []string { return []string{"wd", "widget"} }

func (w *Widget) DeepCopyObject() runtime.Object {
	c := *w

	return &c
}
