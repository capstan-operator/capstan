package fixture

import (
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
)

var GroupVersion = schema.GroupVersion{Group: "broken.example.com", Version: "v1"}

type Lonely struct {
	operator.Resource
}

func (l *Lonely) DeepCopyObject() runtime.Object { return operator.Copy(l) }

func (l *Lonely) Singleton() string { return "only" }

var Resources = []operator.Kind{
	operator.KindOf(GroupVersion, &Lonely{}),
}
