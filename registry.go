package operator

import (
	"fmt"
	"reflect"
	"slices"

	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan/crd"
)

// Column is a column of kubectl get, declared by a Columns method on the resource.
type Column = crd.Column

// ReadyColumn is the status of the Ready condition, the default first column.
func ReadyColumn() Column { return crd.ReadyColumn() }

// AgeColumn is the age of the object, the default last column.
func AgeColumn() Column { return crd.AgeColumn() }

// ReadyReason is a column with the reason of the Ready condition.
func ReadyReason(name string) Column { return crd.ReadyReason(name) }

// ReadyMessage is a column with the message of the Ready condition.
func ReadyMessage(name string) Column { return crd.ReadyMessage(name) }

// Scope tells whether the objects of a kind live in a namespace or in the whole cluster.
type Scope = crd.Scope

const (
	NamespaceScoped = crd.Namespaced
	ClusterScoped   = crd.Cluster
)

// CustomType is a resource kind listed in Options.Resources.
type CustomType struct {
	GroupVersion schema.GroupVersion
	Object       client.Object
}

// Kind is one element of Options.Resources: a resource type and its group version.
type Kind struct {
	gv  schema.GroupVersion
	obj runtime.Object
}

// KindOf names the resource kind obj in the group version gv. A resource whose DeepCopyObject returns operator.Copy gets its List type, added as <Kind>List.
func KindOf(gv schema.GroupVersion, obj runtime.Object) Kind {
	return Kind{gv: gv, obj: obj}
}

type kindSet struct {
	links  []conversionLink
	scheme *runtime.Scheme
	custom []CustomType
	seen   map[reflect.Type]bool
}

func newScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(s); err != nil {
		panic(err)
	}
	if err := eventsv1.AddToScheme(s); err != nil {
		panic(err)
	}

	return s
}

func newKindSet(resources []Kind, conversions []Conversion) (*kindSet, error) {
	set := &kindSet{scheme: newScheme(), seen: map[reflect.Type]bool{}}
	for _, c := range conversions {
		set.links = append(set.links, c.link)
	}
	byGroup := map[schema.GroupVersion][]runtime.Object{}
	var order []schema.GroupVersion
	for _, k := range resources {
		if _, ok := byGroup[k.gv]; !ok {
			order = append(order, k.gv)
		}
		byGroup[k.gv] = append(byGroup[k.gv], k.obj)
	}
	for _, gv := range order {
		if err := set.add(gv, byGroup[gv]); err != nil {
			return nil, err
		}
	}

	return set, nil
}

func (s *kindSet) add(gv schema.GroupVersion, objs []runtime.Object) error {
	lists, err := s.listsOf(objs)
	if err != nil {
		return err
	}
	for _, obj := range objs {
		s.scheme.AddKnownTypes(gv, obj)

		t := reflect.TypeOf(obj)
		if o, ok := obj.(client.Object); ok && !s.seen[t] {
			s.custom = append(s.custom, CustomType{GroupVersion: gv, Object: o})
		}
		s.seen[t] = true
	}
	for kind, list := range lists {
		s.scheme.AddKnownTypeWithName(gv.WithKind(kind), list)
	}
	metav1.AddToGroupVersion(s.scheme, gv)

	return nil
}

func (s *kindSet) listsOf(objs []runtime.Object) (map[string]runtime.Object, error) {
	explicit := map[string]bool{}
	for _, obj := range objs {
		if _, isList := obj.(client.ObjectList); isList {
			explicit[reflect.TypeOf(obj).Elem().Name()] = true
		}
	}

	lists := map[string]runtime.Object{}
	for _, obj := range objs {
		if _, isResource := obj.(client.Object); !isResource || s.seen[reflect.TypeOf(obj)] {
			continue
		}
		kind := reflect.TypeOf(obj).Elem().Name()
		if explicit[kind+"List"] {
			continue
		}
		obj.DeepCopyObject()
		list, found := listOf(reflect.TypeOf(obj).Elem())
		if !found {
			return nil, fmt.Errorf("%s has no list type, make DeepCopyObject return operator.Copy(p)", kind)
		}
		lists[kind+"List"] = list
	}

	return lists, nil
}

func (s *kindSet) isCustom(obj client.Object) bool {
	return s.seen[reflect.TypeOf(obj)]
}

// Scheme returns the scheme of the built-in kinds and of the kinds in o.Resources. It panics when a resource has no list type.
func (o Options) Scheme() *runtime.Scheme {
	return o.mustKinds().scheme
}

// CustomTypes lists the resource kinds in o.Resources, not the list types, in order.
func (o Options) CustomTypes() []CustomType {
	return slices.Clone(o.mustKinds().custom)
}

func (o Options) mustKinds() *kindSet {
	set, err := newKindSet(o.Resources, o.Conversions)
	if err != nil {
		panic(fmt.Sprintf("operator.Options.Resources: %v", err))
	}

	return set
}
