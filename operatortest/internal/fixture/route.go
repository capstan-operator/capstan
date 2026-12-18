package fixture

import (
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
)

var RouteGroupVersion = schema.GroupVersion{Group: "gateway.networking.k8s.io", Version: "v1"}

// TLSRoute is a kind of a group that the API server protects.
type TLSRoute struct {
	operator.Resource

	Spec TLSRouteSpec `json:"spec"`
}

func (s *TLSRoute) DeepCopyObject() runtime.Object { return operator.Copy(s) }

type TLSRouteSpec struct {
	Hostname string `json:"hostname"`
}

var RequiredRoutes = []operator.Kind{operator.KindOf(RouteGroupVersion, &TLSRoute{})}
