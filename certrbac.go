package operator

import (
	"slices"

	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
)

type certificateAccess struct {
	cluster    []rbacv1.PolicyRule
	namespaced []rbacv1.PolicyRule
}

func conversionNames(defs []*apiextensionsv1.CustomResourceDefinition) []string {
	var names []string
	for _, def := range defs {
		if def.Spec.Conversion != nil && def.Spec.Conversion.Strategy == apiextensionsv1.WebhookConverter {
			names = append(names, def.Name)
		}
	}

	return names
}

func certificateRules(opts Options, service string, need webhooksNeeded) certificateAccess {
	var access certificateAccess
	watch := func(group, resource string, names ...string) {
		access.cluster = append(access.cluster,
			rbacv1.PolicyRule{APIGroups: []string{group}, Resources: []string{resource}, Verbs: readVerbs},
			rbacv1.PolicyRule{APIGroups: []string{group}, Resources: []string{resource}, ResourceNames: names, Verbs: []string{"update", "patch"}},
		)
	}
	if need.has(validatingPhase) {
		watch("admissionregistration.k8s.io", "validatingwebhookconfigurations", opts.Name)
	}
	if need.has(mutatingPhase) {
		watch("admissionregistration.k8s.io", "mutatingwebhookconfigurations", opts.Name)
	}
	if names := conversionNames(need.definitions); len(names) > 0 {
		watch("apiextensions.k8s.io", "customresourcedefinitions", names...)
	}
	if len(access.cluster) > 0 {
		access.namespaced = []rbacv1.PolicyRule{
			{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: append(slices.Clone(readVerbs), "create")},
			{APIGroups: []string{""}, Resources: []string{"secrets"}, ResourceNames: []string{service + "-certs"}, Verbs: []string{"update", "patch"}},
		}
	}

	return access
}
