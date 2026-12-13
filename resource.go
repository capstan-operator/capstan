package operator

import (
	"reflect"
	"sync"

	"github.com/huandu/go-clone"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// Resource is the base of every custom resource: the kind, the API version and the metadata.
type Resource struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitzero"`
}

// Status is the base of every status. The framework writes these fields.
type Status struct {
	// Conditions are the latest observations of the resource.
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// ObservedGeneration is the generation of the spec that the operator last reconciled.
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// Selector selects the pods of the resource. The framework writes it for a resource that has Spec.Replicas and Status.Replicas, so HPA can scale it.
	Selector string `json:"selector,omitempty"`
}

// List is the list type of a resource. Register adds it as <Kind>List.
type List[T any] struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []T `json:"items"`
}

// DeepCopyObject implements runtime.Object.
func (l *List[T]) DeepCopyObject() runtime.Object { return clone.Clone(l).(*List[T]) }

var listTypes sync.Map

// Copy returns a deep copy of in. A resource implements DeepCopyObject with it.
func Copy[T any](in *T) *T {
	if in == nil {
		return nil
	}
	rememberList[T]()

	return clone.Clone(in).(*T)
}

func rememberList[T any]() {
	typ := reflect.TypeFor[T]()
	if _, known := listTypes.Load(typ); known {
		return
	}
	listTypes.Store(typ, func() runtime.Object { return &List[T]{} })
}

func listOf(typ reflect.Type) (runtime.Object, bool) {
	newList, ok := listTypes.Load(typ)
	if !ok {
		return nil, false
	}

	return newList.(func() runtime.Object)(), true
}
