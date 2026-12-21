package operator

import (
	"cmp"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/version"

	"github.com/capstan-operator/capstan/crd"
	"github.com/capstan-operator/capstan/manifest"
)

type deployment struct {
	service        string
	namespace      string
	watchNamespace string
	image          string
}

func (d deployment) withDefaults(opts Options) deployment {
	d.service = cmp.Or(d.service, opts.Name)
	d.namespace = cmp.Or(d.namespace, opts.Name)

	return d
}

// CustomResourceDefinitions returns one CRD per kind in opts.Resources, with all its versions, sorted by name.
func CustomResourceDefinitions(opts Options, service crd.ConversionService, with ...crd.Option) ([]*apiextensionsv1.CustomResourceDefinition, error) {
	set := opts.mustKinds()
	if err := set.verifyConversions(); err != nil {
		return nil, err
	}
	types := set.custom
	defs := make([]*apiextensionsv1.CustomResourceDefinition, len(types))
	for i, t := range types {
		def, err := crd.For(t.GroupVersion, t.Object, with...)
		if err != nil {
			return nil, err
		}
		defs[i] = def
	}
	merged, err := crd.Merge(defs, service)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(merged, func(a, b *apiextensionsv1.CustomResourceDefinition) int { return strings.Compare(a.Name, b.Name) })

	return merged, nil
}

func manifestSpec(opts Options, target deployment) (manifest.Spec, error) {
	target = target.withDefaults(opts)
	types := opts.CustomTypes()
	objs := make([]runtime.Object, len(types))
	for i, t := range types {
		objs[i] = t.Object
	}

	wd, err := os.Getwd()
	if err != nil {
		return manifest.Spec{}, err
	}
	docs := crd.WithDocs(crd.ReadDocs(wd, objs...))

	defs, err := CustomResourceDefinitions(opts, crd.ConversionService{Name: target.service, Namespace: target.namespace}, docs)
	if err != nil {
		return manifest.Spec{}, err
	}
	validating, mutating, err := webhookConfigurations(opts, target)
	if err != nil {
		return manifest.Spec{}, err
	}

	groups, err := webhookGroups(opts)
	if err != nil {
		return manifest.Spec{}, err
	}

	roles, err := rolesOf(opts, target, webhooksNeeded{groups: groups, definitions: defs})
	if err != nil {
		return manifest.Spec{}, err
	}

	memberRoles, err := memberRolesOf(opts, target)
	if err != nil {
		return manifest.Spec{}, err
	}

	run := workloadOf(opts, target, roles, validating != nil || mutating != nil || len(conversionNames(defs)) > 0)

	return manifest.Spec{
		Name: opts.Name, CRDs: defs, Roles: roles, MemberRoles: memberRoles, Settings: settingsOf(types), Validating: validating, Mutating: mutating,
		ServiceAccount: run.serviceAccount, Bindings: run.bindings, Service: run.service, Deployment: run.deployment,
	}, nil
}

func newestPerKind(types []CustomType) []CustomType {
	var out []CustomType
	index := map[schema.GroupKind]int{}
	for _, t := range types {
		key := schema.GroupKind{Group: t.GroupVersion.Group, Kind: reflect.TypeOf(t.Object).Elem().Name()}
		i, seen := index[key]
		switch {
		case !seen:
			index[key] = len(out)
			out = append(out, t)
		case version.CompareKubeAwareVersionStrings(t.GroupVersion.Version, out[i].GroupVersion.Version) > 0:
			out[i] = t
		}
	}

	return out
}

func settingsOf(types []CustomType) []*unstructured.Unstructured {
	var out []*unstructured.Unstructured
	for _, t := range newestPerKind(types) {
		name, ok := crd.SingletonOf(t.Object)
		if !ok {
			continue
		}
		out = append(out, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": t.GroupVersion.String(),
			"kind":       reflect.TypeOf(t.Object).Elem().Name(),
			"metadata":   map[string]any{"name": name},
			"spec":       map[string]any{},
		}})
	}
	slices.SortFunc(out, func(a, b *unstructured.Unstructured) int {
		return strings.Compare(a.GetKind()+a.GetName(), b.GetKind()+b.GetName())
	})

	return out
}

func rolesOf(opts Options, target deployment, need webhooksNeeded) ([]runtime.Object, error) {
	labels := map[string]string{"app.kubernetes.io/name": opts.Name}
	clusterRole := func(rules []rbacv1.PolicyRule) runtime.Object {
		return &rbacv1.ClusterRole{
			APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole",
			Name: opts.Name, Labels: labels,
			Rules: rules,
		}
	}
	role := func(name, namespace string, rules []rbacv1.PolicyRule) runtime.Object {
		return &rbacv1.Role{
			APIVersion: "rbac.authorization.k8s.io/v1", Kind: "Role",
			Name: name, Namespace: namespace, Labels: labels,
			Rules: rules,
		}
	}

	if err := checkPermissions(opts.Permissions, target.watchNamespace != ""); err != nil {
		return nil, err
	}

	certs := certificateRules(opts, target.service, need)
	var extra []runtime.Object
	if len(certs.namespaced) > 0 {
		extra = append(extra, role(opts.Name+"-webhooks", target.namespace, certs.namespaced))
	}

	if usesMembers(routerOf(opts)) {
		extra = append(extra, role(opts.Name+"-members", target.namespace, memberSecretRules()))
	}

	if target.watchNamespace == "" {
		rules, err := Rules(opts)
		if err != nil {
			return nil, err
		}

		return append([]runtime.Object{clusterRole(slices.Concat(rules, certs.cluster, opts.Permissions))}, extra...), nil
	}
	if hasClusterScopedSubject(opts) {
		return nil, fmt.Errorf("--watch-namespace cannot be used: a controller reconciles a cluster-scoped kind, which no namespace holds")
	}
	scoped, err := RulesByScope(opts)
	if err != nil {
		return nil, err
	}
	roles := []runtime.Object{role(opts.Name, target.watchNamespace, slices.Concat(scoped.Namespaced, opts.Permissions))}
	if (need.has(validatingPhase) || need.has(mutatingPhase)) && target.watchNamespace != target.namespace {
		roles = append(roles, role(opts.Name+"-events", target.namespace, eventRules()))
	}
	if cluster := append(scoped.Cluster, certs.cluster...); len(cluster) > 0 {
		roles = append(roles, clusterRole(cluster))
	}

	return append(append(roles, role(opts.Name+"-leader", target.namespace, scoped.Leader)), extra...), nil
}
