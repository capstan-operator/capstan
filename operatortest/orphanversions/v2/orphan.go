package v2

import (
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
)

type Orphan struct{ operator.Resource }

func (o *Orphan) DeepCopyObject() runtime.Object { return operator.Copy(o) }

var Resources = []operator.Kind{
	operator.KindOf(schema.GroupVersion{Group: "orphan.example.com", Version: "v2"}, &Orphan{}),
}
