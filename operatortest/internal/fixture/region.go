package fixture

import (
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
)

var RegionGroupVersion = schema.GroupVersion{Group: "regions.example.org", Version: "v1"}

// Region is a cluster-scoped kind of another project.
type Region struct {
	operator.Resource

	Spec RegionSpec `json:"spec"`
}

func (s *Region) DeepCopyObject() runtime.Object { return operator.Copy(s) }

func (Region) Scope() operator.Scope { return operator.ClusterScoped }

type RegionSpec struct {
	Zone string `json:"zone"`
}

var RequiredRegions = []operator.Kind{operator.KindOf(RegionGroupVersion, &Region{})}
