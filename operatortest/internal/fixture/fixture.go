package fixture

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
	opschema "github.com/capstan-operator/capstan/schema"
)

var GroupVersion = schema.GroupVersion{Group: "cache.example.com", Version: "v1"}

// Cache is a cache of key-value pairs.
type Cache struct {
	operator.Resource

	Spec   CacheSpec   `json:"spec,omitempty"`
	Status CacheStatus `json:"status,omitempty"`
}

func (s *Cache) DeepCopyObject() runtime.Object { return operator.Copy(s) }

type CacheSpec struct {
	Replicas int32 `json:"replicas"`
	Hold     bool  `json:"hold,omitempty"`
	Freeze   bool  `json:"freeze,omitempty"`

	Storage CacheStorage `json:"storage"`
}

type CacheStorage struct {
	Size string `json:"size,omitempty"`
}

func (s *CacheStorage) Rules() opschema.Rules {
	return opschema.For(s, opschema.Field(&s.Size, opschema.Default("10Gi")))
}

type CacheStatus struct {
	operator.Status
	Seen     string `json:"seen,omitempty"`
	Replicas int32  `json:"replicas,omitempty"`
}

func (s *CacheSpec) Rules() opschema.Rules {
	return opschema.For(s,
		opschema.Field(&s.Replicas, opschema.Min(0), opschema.Default(1)),
		opschema.CEL("self.storage.size != 'none'", "the storage size cannot be none"),
	)
}

func Reconcile(_ *operator.Request, cache *Cache) *operator.Result {
	if cache.Spec.Freeze {
		return operator.Apply().NotReadyf("Frozen", "nothing is applied")
	}
	cache.Status.Seen = cache.Name
	cache.Status.Replicas = cache.Spec.Replicas
	labels := operator.Labels(cache)
	result := operator.Apply(&appsv1.StatefulSet{
		Spec: appsv1.StatefulSetSpec{
			Replicas:    new(cache.Spec.Replicas),
			ServiceName: cache.Name,
			Selector:    &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				Labels: labels,
				Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: "cache", Image: "registry.k8s.io/pause:3.10"}}},
			},
		},
	})
	if cache.Spec.Hold {
		return result.NotReadyf("OnHold", "held by %s", cache.Name)
	}

	return result
}

// CacheSettings holds the settings every cache shares.
type CacheSettings struct {
	operator.Resource

	Spec CacheSettingsSpec `json:"spec"`
}

func (s *CacheSettings) DeepCopyObject() runtime.Object { return operator.Copy(s) }

func (CacheSettings) Scope() operator.Scope { return operator.ClusterScoped }

func (CacheSettings) Singleton() string { return "cluster" }

type CacheSettingsSpec struct {
	Currency string            `json:"currency"`
	Labels   map[string]string `json:"labels,omitempty"`
}

func (s *CacheSettingsSpec) Rules() opschema.Rules {
	return opschema.For(s,
		opschema.Field(&s.Currency, opschema.Default("EUR")),
		opschema.Field(&s.Labels, opschema.Default(map[string]string{"tier": "gold"})),
	)
}

var Resources = []operator.Kind{
	operator.KindOf(GroupVersion, &Cache{}),
	operator.KindOf(GroupVersion, &CacheSettings{}),
}
