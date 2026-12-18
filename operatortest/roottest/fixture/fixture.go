package fixture

import (
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
	opschema "github.com/capstan-operator/capstan/schema"
)

var GroupVersion = schema.GroupVersion{Group: "root.example.com", Version: "v1"}

type Team struct {
	operator.Resource

	Spec TeamSpec `json:"spec,omitempty"`
}

type TeamSpec struct {
	Size int `json:"size,omitempty"`
}

func (t *Team) DeepCopyObject() runtime.Object { return operator.Copy(t) }

func (t *Team) Rules() opschema.Rules {
	return opschema.For(t,
		opschema.CEL(`self.metadata.name.size() <= 10`, "The name must be at most 10 characters."),
	)
}

var Resources = []operator.Kind{
	operator.KindOf(GroupVersion, &Team{}),
}
