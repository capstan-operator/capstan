package operatortest_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func probeConfigMap(namespace, name string) *corev1.ConfigMap {
	return &corev1.ConfigMap{Namespace: namespace, Name: name, Labels: map[string]string{"app": "probe"}}
}

func listingProbes(t *testing.T, read ...operator.ReadOption) *operatortest.Cluster {
	t.Helper()
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		maps, err := r.List[corev1.ConfigMap](map[string]string{"app": "probe"}, read...)
		if err != nil {
			return operator.Fail(err)
		}
		cache.Status.Seen = joined(maps)

		return operator.Apply()
	}

	return operatortest.New(t, operator.Options{
		Resources:   fixture.Resources,
		Name:        "caches",
		Group:       fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) { c.Reconcile(handler).Watches[corev1.ConfigMap]() },
	}, operatortest.WithExtraNamespace())
}

func joined(maps []*corev1.ConfigMap) string {
	var names []string
	for _, m := range maps {
		names = append(names, m.Namespace+"/"+m.Name)
	}
	slices.Sort(names)

	return strings.Join(names, ",")
}

func expected(entries ...string) string {
	slices.Sort(entries)

	return strings.Join(entries, ",")
}

func seeing(want string) func(*fixture.Cache) bool {
	return func(s *fixture.Cache) bool { return s.Status.Seen == want }
}

func TestAClusterListInAllNamespacesSeesAnotherWatchedNamespaceAndNotAnUnwatchedOne(t *testing.T) {
	cluster := listingProbes(t, operator.InAllNamespaces())
	unwatched := &corev1.Namespace{GenerateName: "unwatched-"}
	if err := cluster.Client().Create(t.Context(), unwatched); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cluster.Client().Delete(context.WithoutCancel(t.Context()), unwatched) })
	own, other := cluster.Namespace(), cluster.OtherNamespace()
	cluster.Create(probeConfigMap("", "own"))
	cluster.Create(probeConfigMap(other, "elsewhere"))
	cluster.Create(probeConfigMap(unwatched.Name, "hidden"))
	cluster.Create(namedCache("sessions"))

	cluster.AssertThat[fixture.Cache]("sessions", "the watched namespaces", seeing(expected(own+"/own", other+"/elsewhere")))
}

func TestAClusterListWithoutInAllNamespacesSeesOnlyTheNamespaceOfTheSubject(t *testing.T) {
	cluster := listingProbes(t)
	cluster.Create(probeConfigMap("", "own"))
	cluster.Create(probeConfigMap(cluster.OtherNamespace(), "elsewhere"))
	cluster.Create(namedCache("sessions"))

	cluster.AssertThat[fixture.Cache]("sessions", "its own namespace", seeing(cluster.Namespace()+"/own"))
}

func TestAChangeInAnotherNamespaceReconcilesTheSubjectThatListedAllNamespaces(t *testing.T) {
	cluster := listingProbes(t, operator.InAllNamespaces())
	own, other := cluster.Namespace(), cluster.OtherNamespace()
	cluster.Create(probeConfigMap("", "own"))
	cluster.Create(namedCache("sessions"))
	cluster.AssertThat[fixture.Cache]("sessions", "only its own", seeing(own+"/own"))

	cluster.Create(probeConfigMap(other, "elsewhere"))
	cluster.AssertThat[fixture.Cache]("sessions", "the new object", seeing(expected(own+"/own", other+"/elsewhere")))

	if err := cluster.Client().Delete(t.Context(), probeConfigMap(other, "elsewhere")); err != nil {
		t.Fatal(err)
	}
	cluster.AssertThat[fixture.Cache]("sessions", "the deletion", seeing(own+"/own"))
}

func TestAListedKindLandsInTheClusterRoleThatBuildWrites(t *testing.T) {
	cluster := listingProbes(t, operator.InAllNamespaces())
	dir := inTempProject(t)

	cluster.Operator().Command("build").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	docs := documents(t, string(data))
	var role rbacv1.ClusterRole
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(docs[0].Object, &role); err != nil {
		t.Fatal(err)
	}
	got := ruleFor(role.Rules, "", "configmaps")
	if role.Kind != "ClusterRole" || got == nil || !slices.Contains(got.Verbs, "list") || !slices.Contains(got.Verbs, "watch") {
		t.Fatalf("kind %s, configmaps rule %+v in:\n%s", role.Kind, got, data)
	}
}
