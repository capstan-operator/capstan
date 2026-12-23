package operator

import (
	"fmt"
	"reflect"
	"slices"
	"sync"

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

// Kind is one element of Options.Resources or Options.Requires: a resource type and its group version.
type Kind struct {
	gv  schema.GroupVersion
	obj runtime.Object
}

// KindOf names the resource kind obj in the group version gv. A resource whose DeepCopyObject returns operator.Copy gets its List type, added as <Kind>List.
func KindOf(gv schema.GroupVersion, obj runtime.Object) Kind {
	return Kind{gv: gv, obj: obj}
}

type kindSet struct {
	links    []conversionLink
	scheme   *runtime.Scheme
	custom   []CustomType
	required []CustomType
	seen     map[reflect.Type]bool
	owned    map[reflect.Type]bool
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

func newKindSet(resources, requires []Kind, conversions []Conversion) (*kindSet, error) {
	set := &kindSet{scheme: newScheme(), seen: map[reflect.Type]bool{}, owned: map[reflect.Type]bool{}}
	for _, c := range conversions {
		set.links = append(set.links, c.link)
	}
	if err := refuseSharedKinds(resources, requires); err != nil {
		return nil, err
	}
	if err := set.addAll(resources, false); err != nil {
		return nil, err
	}
	if err := set.addAll(requires, true); err != nil {
		return nil, err
	}

	return set, nil
}

func refuseSharedKinds(resources, requires []Kind) error {
	owned := map[string]bool{}
	for _, k := range resources {
		owned[groupKindOf(k)] = true
	}
	seen := map[string]schema.GroupVersion{}
	for _, k := range requires {
		key := groupKindOf(k)
		if owned[key] {
			return fmt.Errorf("%s is in both Resources and Requires: Resources is for kinds this operator defines, Requires for kinds another project defines", key)
		}
		if gv, ok := seen[key]; ok && gv != k.gv {
			return fmt.Errorf("%s is in Requires in two versions, %s and %s: list the one version the operator uses", key, gv.Version, k.gv.Version)
		}
		seen[key] = k.gv
	}

	return nil
}

func groupKindOf(k Kind) string {
	kind := reflect.TypeOf(k.obj).Elem().Name()
	if k.gv.Group == "" {
		return kind
	}

	return kind + "." + k.gv.Group
}

func (s *kindSet) addAll(kinds []Kind, required bool) error {
	byGroup := map[schema.GroupVersion][]Kind{}
	var order []schema.GroupVersion
	for _, k := range kinds {
		if _, ok := byGroup[k.gv]; !ok {
			order = append(order, k.gv)
		}
		byGroup[k.gv] = append(byGroup[k.gv], k)
	}
	for _, gv := range order {
		if err := s.add(gv, byGroup[gv], required); err != nil {
			return err
		}
	}

	return nil
}

func (s *kindSet) add(gv schema.GroupVersion, kinds []Kind, required bool) error {
	objs := make([]runtime.Object, len(kinds))
	for i, k := range kinds {
		objs[i] = k.obj
	}
	lists, err := s.listsOf(objs)
	if err != nil {
		return err
	}
	for _, k := range kinds {
		s.scheme.AddKnownTypes(gv, k.obj)

		t := reflect.TypeOf(k.obj)
		if o, ok := k.obj.(client.Object); ok && !s.seen[t] {
			if required {
				s.required = append(s.required, CustomType{GroupVersion: gv, Object: o})
			} else {
				s.custom = append(s.custom, CustomType{GroupVersion: gv, Object: o})
				s.owned[t] = true
			}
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
	return s != nil && s.owned[reflect.TypeOf(obj)]
}

func (s *kindSet) describe(obj client.Object) string {
	if s.seen[reflect.TypeOf(obj)] {
		return "required kind"
	}

	return "built-in kind"
}

func (s *kindSet) isRegistered(obj client.Object) bool {
	return s.seen[reflect.TypeOf(obj)]
}

type built struct {
	env         *Env
	cfg         *Config
	kinds       *kindSet
	controllers func(c *Router, cfg *Config)

	routerOnce sync.Once
	router     *Router
}

func newBuilt(opts Options, env *Env) (*built, error) {
	kinds, err := newKindSet(opts.Resources, opts.Requires, opts.Conversions)
	if err != nil {
		return nil, fmt.Errorf("Options: %w", err)
	}

	return &built{env: env, cfg: newConfig(opts, env), kinds: kinds, controllers: opts.Controllers}, nil
}

func (b *built) routerOf() *Router {
	b.routerOnce.Do(func() {
		b.router = newRouter(b.cfg)
		if b.controllers != nil {
			b.controllers(b.router, b.cfg)
		}
	})

	return b.router
}

// Scheme returns the scheme of the built-in kinds and of the kinds in o.Resources and o.Requires. It panics when a resource has no list type.
func (o Options) Scheme() *runtime.Scheme {
	return o.mustKinds().scheme
}

// CustomTypes lists the resource kinds in o.Resources, not the list types, in order.
func (o Options) CustomTypes() []CustomType {
	return slices.Clone(o.mustKinds().custom)
}

// RequiredTypes lists the resource kinds in o.Requires, in order.
func (o Options) RequiredTypes() []CustomType {
	return slices.Clone(o.mustKinds().required)
}

func (o Options) mustKinds() *kindSet {
	if o.built != nil {
		return o.built.kinds
	}
	set, err := newKindSet(o.Resources, o.Requires, o.Conversions)
	if err != nil {
		panic(fmt.Sprintf("operator.Options: %v", err))
	}

	return set
}
