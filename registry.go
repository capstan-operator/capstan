package operator

import (
	"fmt"
	"reflect"
	"sync"

	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan/crd"
)

// Column is an extra column of kubectl get, declared by a Columns method on the resource.
type Column = crd.Column

// Scope tells whether the objects of a kind live in a namespace or in the whole cluster.
type Scope = crd.Scope

const (
	NamespaceScoped = crd.Namespaced
	ClusterScoped   = crd.Cluster
)

// CustomType is a resource kind registered with Register.
type CustomType struct {
	GroupVersion schema.GroupVersion
	Object       client.Object
}

var registry = struct {
	sync.Mutex
	scheme *runtime.Scheme
	custom []CustomType
	seen   map[reflect.Type]bool
}{scheme: newScheme(), seen: map[reflect.Type]bool{}}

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

// Register adds the types of one group version to the framework scheme.
// A resource whose DeepCopyObject returns operator.Copy gets its List type, registered as <Kind>List.
func Register(gv schema.GroupVersion, objs ...runtime.Object) {
	registry.Lock()
	defer registry.Unlock()

	lists := listsOf(objs)
	for _, obj := range objs {
		registry.scheme.AddKnownTypes(gv, obj)

		t := reflect.TypeOf(obj)
		if o, ok := obj.(client.Object); ok && !registry.seen[t] {
			registry.custom = append(registry.custom, CustomType{GroupVersion: gv, Object: o})
		}
		registry.seen[t] = true
	}
	for kind, list := range lists {
		registry.scheme.AddKnownTypeWithName(gv.WithKind(kind), list)
	}
	metav1.AddToGroupVersion(registry.scheme, gv)
}

func listsOf(objs []runtime.Object) map[string]runtime.Object {
	explicit := map[string]bool{}
	for _, obj := range objs {
		if _, isList := obj.(client.ObjectList); isList {
			explicit[reflect.TypeOf(obj).Elem().Name()] = true
		}
	}

	lists := map[string]runtime.Object{}
	for _, obj := range objs {
		if _, isResource := obj.(client.Object); !isResource || registry.seen[reflect.TypeOf(obj)] {
			continue
		}
		kind := reflect.TypeOf(obj).Elem().Name()
		if explicit[kind+"List"] {
			continue
		}
		obj.DeepCopyObject()
		list, found := listOf(reflect.TypeOf(obj).Elem())
		if !found {
			panic(fmt.Sprintf("operator.Register: %s has no list type, make DeepCopyObject return operator.Copy(p)", kind))
		}
		lists[kind+"List"] = list
	}

	return lists
}

// Scheme returns the scheme of the registered types and the built-in kinds.
func Scheme() *runtime.Scheme {
	registry.Lock()
	defer registry.Unlock()

	return registry.scheme
}

// CustomTypes lists the registered resource kinds, not the list types, in registration order.
func CustomTypes() []CustomType {
	registry.Lock()
	defer registry.Unlock()

	return append([]CustomType(nil), registry.custom...)
}

func isCustom(obj client.Object) bool {
	registry.Lock()
	defer registry.Unlock()

	return registry.seen[reflect.TypeOf(obj)]
}
