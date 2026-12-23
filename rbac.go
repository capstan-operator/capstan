package operator

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"

	"github.com/capstan-operator/capstan/crd"
)

var (
	subjectVerbs = []string{"get", "list", "watch", "update", "patch"}
	statusVerbs  = []string{"get", "update", "patch"}
	ownedVerbs   = []string{"get", "list", "watch", "create", "update", "patch", "delete"}
	readVerbs    = []string{"get", "list", "watch"}
	eventVerbs   = []string{"create", "patch"}
)

type access map[string]map[string]map[string]bool

func (a access) allow(group, resource string, verbs ...string) {
	if a[group] == nil {
		a[group] = map[string]map[string]bool{}
	}
	if a[group][resource] == nil {
		a[group][resource] = map[string]bool{}
	}
	for _, v := range verbs {
		a[group][resource][v] = true
	}
}

func (a access) allowEvents() {
	a.allow("", "events", eventVerbs...)
	a.allow("events.k8s.io", "events", eventVerbs...)
}

func (a access) merge(other access) {
	for group, resources := range other {
		for resource, verbs := range resources {
			a.allow(group, resource, slices.Collect(maps.Keys(verbs))...)
		}
	}
}

// ScopedRules are the RBAC rules of an operator, split by where they apply.
type ScopedRules struct {
	// Namespaced are the rules for namespaced kinds and for events.
	Namespaced []rbacv1.PolicyRule
	// Cluster are the rules for cluster-scoped kinds.
	Cluster []rbacv1.PolicyRule
	// Leader are the rules for leader election, in the namespace of the operator.
	Leader []rbacv1.PolicyRule
}

// Rules returns the RBAC rules the controllers of opts need, grouped per API group and sorted.
func Rules(opts Options) ([]rbacv1.PolicyRule, error) {
	scoped, err := accessOf(opts)
	if err != nil {
		return nil, err
	}
	all := access{}
	all.merge(scoped.namespaced)
	all.merge(scoped.cluster)
	all.merge(scoped.leader)

	return all.rules(), nil
}

// RulesByScope is Rules split into namespaced kinds, cluster-scoped kinds and leader election.
func RulesByScope(opts Options) (ScopedRules, error) {
	scoped, err := accessOf(opts)
	if err != nil {
		return ScopedRules{}, err
	}

	return ScopedRules{Namespaced: scoped.namespaced.rules(), Cluster: scoped.cluster.rules(), Leader: scoped.leader.rules()}, nil
}

func eventRules() []rbacv1.PolicyRule {
	a := access{}
	a.allowEvents()

	return a.rules()
}

type scopedAccess struct {
	namespaced, cluster, leader access
	scheme                      *runtime.Scheme
}

func (s scopedAccess) of(obj client.Object) access {
	if clusterScoped(obj) {
		return s.cluster
	}

	return s.namespaced
}

func (s scopedAccess) allowKindReads(kinds []kindRead, all, logs bool) {
	if logs {
		s.namespaced.allow("", "pods/log", "get")
	}
	for _, k := range kinds {
		group, resource := resourceOfKind(k.gvk)
		s.ofKind(k).allow(group, resource, readVerbs...)
	}
	if all {
		s.namespaced.allow("*", "*", readVerbs...)
		s.cluster.allow("*", "*", readVerbs...)
	}
}

func (s scopedAccess) ofKind(k kindRead) access {
	if k.cluster {
		return s.cluster
	}
	if obj, err := s.scheme.New(k.gvk); err == nil {
		if o, ok := obj.(client.Object); ok {
			return s.of(o)
		}
	}

	return s.namespaced
}

func resourceOfKind(gvk schema.GroupVersionKind) (group, resource string) {
	return gvk.Group, crd.Resource(gvk.Kind)
}

func accessOf(opts Options) (scopedAccess, error) {
	s := scopedAccess{namespaced: access{}, cluster: access{}, leader: access{}, scheme: opts.Scheme()}
	s.namespaced.allowEvents()
	s.leader.allow("coordination.k8s.io", "leases", ownedVerbs...)

	router := routerOf(opts)
	for _, w := range *router.webhooks {
		if err := s.allowWebhook(w); err != nil {
			return scopedAccess{}, err
		}
	}
	for _, b := range *router.bindings {
		if err := s.allowBinding(b); err != nil {
			return scopedAccess{}, err
		}
	}

	return s, nil
}

func (s scopedAccess) allowWebhook(w *Webhook) error {
	reads := make([]client.Object, len(w.reads))
	for i, k := range w.reads {
		reads[i] = k.new()
	}
	if err := s.allowObjects(reads, readVerbs...); err != nil {
		return err
	}
	s.allowKindReads(w.kindReads, w.allKinds, w.logs)

	return nil
}

func (s scopedAccess) allowBinding(b *Binding) error {
	subject, owned, reads, patches := b.kinds()
	group, resource, err := resourceOf(s.scheme, subject)
	if err != nil {
		return err
	}
	a := s.of(subject)
	a.allow(group, resource, subjectVerbs...)
	if !builtinKind(subject) {
		a.allow(group, resource+"/status", statusVerbs...)
	}
	a.allow(group, resource+"/finalizers", "update")

	if err := s.allowObjects(owned, ownedVerbs...); err != nil {
		return err
	}
	if b.execs {
		s.namespaced.allow("", "pods/exec", "get", "create")
	}
	s.allowKindReads(b.kindReads, b.allKinds, b.logs)
	if err := s.allowObjects(reads, readVerbs...); err != nil {
		return err
	}

	return s.allowObjects(patches, "patch")
}

func (s scopedAccess) allowObjects(objs []client.Object, verbs ...string) error {
	for _, o := range objs {
		group, resource, err := resourceOf(s.scheme, o)
		if err != nil {
			return err
		}
		s.of(o).allow(group, resource, verbs...)
	}

	return nil
}

// IsClusterScoped tells whether obj is cluster-scoped: a built-in kind, a CRD or a resource declared cluster-scoped.
func IsClusterScoped(obj client.Object) bool { return clusterScoped(obj) }

func clusterScoped(obj client.Object) bool {
	if _, ok := obj.(*apiextensionsv1.CustomResourceDefinition); ok {
		return true
	}
	if builtinClusterScoped(reflect.TypeOf(obj)) {
		return true
	}

	return crd.ScopeOf(obj) == crd.Cluster
}

const builtinAPIPrefix = "k8s.io/api/"

var builtinClusterKinds = map[string]bool{
	"admissionregistration/MutatingAdmissionPolicy":          true,
	"admissionregistration/MutatingAdmissionPolicyBinding":   true,
	"admissionregistration/MutatingWebhookConfiguration":     true,
	"admissionregistration/ValidatingAdmissionPolicy":        true,
	"admissionregistration/ValidatingAdmissionPolicyBinding": true,
	"admissionregistration/ValidatingWebhookConfiguration":   true,
	"apiserverinternal/StorageVersion":                       true,
	"authentication/SelfSubjectReview":                       true,
	"authentication/TokenReview":                             true,
	"authorization/SelfSubjectAccessReview":                  true,
	"authorization/SelfSubjectRulesReview":                   true,
	"authorization/SubjectAccessReview":                      true,
	"certificates/CertificateSigningRequest":                 true,
	"certificates/ClusterTrustBundle":                        true,
	"core/ComponentStatus":                                   true,
	"core/Namespace":                                         true,
	"core/Node":                                              true,
	"core/PersistentVolume":                                  true,
	"flowcontrol/FlowSchema":                                 true,
	"flowcontrol/PriorityLevelConfiguration":                 true,
	"imagepolicy/ImageReview":                                true,
	"networking/IPAddress":                                   true,
	"networking/IngressClass":                                true,
	"networking/ServiceCIDR":                                 true,
	"node/RuntimeClass":                                      true,
	"rbac/ClusterRole":                                       true,
	"rbac/ClusterRoleBinding":                                true,
	"resource/DeviceClass":                                   true,
	"resource/DeviceTaintRule":                               true,
	"resource/ResourcePoolStatusRequest":                     true,
	"resource/ResourceSlice":                                 true,
	"scheduling/PriorityClass":                               true,
	"storage/CSIDriver":                                      true,
	"storage/CSINode":                                        true,
	"storage/StorageClass":                                   true,
	"storage/VolumeAttachment":                               true,
	"storage/VolumeAttributesClass":                          true,
	"storagemigration/StorageVersionMigration":               true,
}

func builtinKind(obj client.Object) bool {
	t := reflect.TypeOf(obj)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	return t != nil && strings.HasPrefix(t.PkgPath(), builtinAPIPrefix)
}

func builtinClusterScoped(t reflect.Type) bool {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || !strings.HasPrefix(t.PkgPath(), builtinAPIPrefix) {
		return false
	}
	group, _, _ := strings.Cut(strings.TrimPrefix(t.PkgPath(), builtinAPIPrefix), "/")

	return builtinClusterKinds[group+"/"+t.Name()]
}

func resourceOf(scheme *runtime.Scheme, obj client.Object) (group, resource string, err error) {
	gvk, err := apiutil.GVKForObject(obj, scheme)
	if err != nil {
		return "", "", notRegistered(obj, err)
	}

	return gvk.Group, crd.Resource(gvk.Kind), nil
}

func (a access) rules() []rbacv1.PolicyRule {
	var rules []rbacv1.PolicyRule
	for _, group := range slices.Sorted(maps.Keys(a)) {
		byVerbs := map[string][]string{}
		for resource, verbs := range a[group] {
			key := strings.Join(slices.Sorted(maps.Keys(verbs)), ",")
			byVerbs[key] = append(byVerbs[key], resource)
		}

		start := len(rules)
		for key, resources := range byVerbs {
			slices.Sort(resources)
			rules = append(rules, rbacv1.PolicyRule{APIGroups: []string{group}, Resources: resources, Verbs: orderedVerbs(key)})
		}
		slices.SortFunc(rules[start:], func(x, y rbacv1.PolicyRule) int { return strings.Compare(x.Resources[0], y.Resources[0]) })
	}

	return rules
}

func orderedVerbs(key string) []string {
	verbs := strings.Split(key, ",")
	order := func(v string) int { return slices.Index(ownedVerbs, v) }
	slices.SortFunc(verbs, func(x, y string) int { return order(x) - order(y) })

	return verbs
}

func checkPermissions(rules []rbacv1.PolicyRule, inNamespace bool) error {
	for i, r := range rules {
		if len(r.Verbs) == 0 {
			return fmt.Errorf("Options.Permissions[%d] has no verbs", i)
		}
		if len(r.Resources) == 0 && len(r.NonResourceURLs) == 0 {
			return fmt.Errorf("Options.Permissions[%d] names no resources and no nonResourceURLs", i)
		}
		if len(r.Resources) > 0 && len(r.NonResourceURLs) > 0 {
			return fmt.Errorf("Options.Permissions[%d] mixes resources and nonResourceURLs, write two rules", i)
		}
		if inNamespace && len(r.NonResourceURLs) > 0 {
			return fmt.Errorf("Options.Permissions[%d] has nonResourceURLs, which a Role cannot hold: --watch-namespace cannot be used", i)
		}
		if len(r.Resources) > 0 && len(r.APIGroups) == 0 {
			return fmt.Errorf("Options.Permissions[%d] has resources and no apiGroups, use \"\" for the core group", i)
		}
	}

	return nil
}
