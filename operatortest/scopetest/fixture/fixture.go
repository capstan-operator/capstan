package fixture

import (
	"slices"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
)

var GroupVersion = schema.GroupVersion{Group: "scope.example.com", Version: "v1"}

var Resources = []operator.Kind{
	operator.KindOf(GroupVersion, &Zone{}),
	operator.KindOf(GroupVersion, &Gauge{}),
}

// Zone is a cluster-scoped kind that puts a ConfigMap in every namespace its selector matches.
type Zone struct {
	operator.Resource

	Spec   ZoneSpec   `json:"spec,omitempty"`
	Status ZoneStatus `json:"status,omitempty"`
}

func (z *Zone) DeepCopyObject() runtime.Object { return operator.Copy(z) }

type ZoneSpec struct {
	Selector map[string]string `json:"selector,omitempty"`
}

type ZoneStatus struct {
	operator.Status
	Namespaces int32 `json:"namespaces,omitempty"`
}

func (Zone) Scope() operator.Scope { return operator.ClusterScoped }

func ReconcileZone(r *operator.Request, zone *Zone) *operator.Result {
	namespaces, err := r.List[corev1.Namespace](zone.Spec.Selector)
	if err != nil {
		return operator.NotReady("ListFailed", err)
	}

	var maps []client.Object
	for _, ns := range namespaces {
		maps = append(maps, &corev1.ConfigMap{Name: zone.Name, Namespace: ns.Name})
	}
	zone.Status.Namespaces = int32(len(maps))

	return operator.Apply(maps...)
}

// Gauge is a namespaced kind that reports the ConfigMaps of its namespace labelled gauge=<name>.
type Gauge struct {
	operator.Resource

	Status GaugeStatus `json:"status,omitempty"`
}

func (g *Gauge) DeepCopyObject() runtime.Object { return operator.Copy(g) }

type GaugeStatus struct {
	operator.Status
	Seen []string `json:"seen,omitempty"`
}

func ReconcileGauge(r *operator.Request, gauge *Gauge) *operator.Result {
	maps, err := r.List[corev1.ConfigMap](map[string]string{"gauge": gauge.Name})
	if err != nil {
		return operator.NotReady("ListFailed", err)
	}

	gauge.Status.Seen = nil
	for _, m := range maps {
		gauge.Status.Seen = append(gauge.Status.Seen, m.Name)
	}
	slices.Sort(gauge.Status.Seen)

	return operator.Apply()
}
