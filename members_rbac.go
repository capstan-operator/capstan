package operator

import (
	"context"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func memberSecretRules() []rbacv1.PolicyRule {
	return []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: readVerbs}}
}

func memberAccess(opts Options) (scopedAccess, error) {
	need := scopedAccess{namespaced: access{}, cluster: access{}, leader: access{}}
	for _, b := range *routerOf(opts).bindings {
		if !b.members {
			continue
		}
		for _, k := range b.memberKinds {
			group, resource, err := resourceOf(k.new())
			if err != nil {
				return scopedAccess{}, err
			}
			need.of(k.new()).allow(group, resource, ownedVerbs...)
		}
		for _, k := range b.memberReads {
			group, resource, err := resourceOf(k.new())
			if err != nil {
				return scopedAccess{}, err
			}
			need.of(k.new()).allow(group, resource, readVerbs...)
		}
		for _, k := range b.memberKindReads {
			group, resource := resourceOfKind(k.gvk)
			need.ofKind(k.gvk).allow(group, resource, readVerbs...)
		}
		if b.memberLogs {
			need.namespaced.allow("", "pods/log", "get")
		}
	}

	return need, nil
}

func memberRolesOf(opts Options, target deployment) ([]runtime.Object, error) {
	if !usesMembers(routerOf(opts)) {
		return nil, nil
	}
	need, err := memberAccess(opts)
	if err != nil {
		return nil, err
	}
	name := opts.Name + "-member"
	labels := map[string]string{"app.kubernetes.io/name": opts.Name}
	clusterRole := func(rules []rbacv1.PolicyRule) runtime.Object {
		return &rbacv1.ClusterRole{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole"},
			ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
			Rules:      rules,
		}
	}
	if target.watchNamespace == "" {
		all := access{}
		all.merge(need.namespaced)
		all.merge(need.cluster)

		return []runtime.Object{clusterRole(all.rules())}, nil
	}
	roles := []runtime.Object{&rbacv1.Role{
		TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "Role"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: target.watchNamespace, Labels: labels},
		Rules:      need.namespaced.rules(),
	}}
	if cluster := need.cluster.rules(); len(cluster) > 0 {
		roles = append(roles, clusterRole(cluster))
	}

	return roles, nil
}

func listMembers(ctx context.Context, opts Options) string {
	names, err := memberNames(ctx, opts)
	switch {
	case err != nil:
		return "unavailable: " + err.Error()
	case len(names) == 0:
		return "none, label a Secret with " + memberKeysOf(memberPrefixOf(opts)).member
	}

	return strings.Join(names, ", ")
}

func memberNames(ctx context.Context, opts Options) ([]string, error) {
	cl := ClientFrom(ctx)
	if cl == nil {
		cfg, err := ctrl.GetConfig()
		if err != nil {
			return nil, err
		}
		if cl, err = client.New(cfg, client.Options{Scheme: Scheme()}); err != nil {
			return nil, err
		}
	}
	key := memberKeysOf(memberPrefixOf(opts)).member
	var secrets corev1.SecretList
	err := cl.List(ctx, &secrets, client.InNamespace(identityOf(opts).namespace), client.HasLabels{key})
	if err != nil {
		return nil, err
	}
	names := make([]string, len(secrets.Items))
	for i := range secrets.Items {
		names[i] = memberNameOf(&secrets.Items[i], key)
	}
	slices.Sort(names)

	return names, nil
}
