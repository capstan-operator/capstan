package fixture

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

type Cache struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   CacheSpec   `json:"spec,omitempty"`
	Status CacheStatus `json:"status,omitempty"`
}

type CacheSpec struct {
	Replicas int32 `json:"replicas"`
}

type CacheStatus struct {
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

func (s *Cache) DeepCopyObject() runtime.Object {
	c := *s

	return &c
}
