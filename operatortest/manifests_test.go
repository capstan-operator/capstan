package operatortest_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func cacheOptions() operator.Options {
	return operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(fixture.Reconcile).Owns[appsv1.StatefulSet]()
		},
	}
}

func documents(t *testing.T, data string) []*unstructured.Unstructured {
	t.Helper()
	var out []*unstructured.Unstructured
	decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(data), 4096)
	for {
		obj := &unstructured.Unstructured{}
		if err := decoder.Decode(&obj.Object); errors.Is(err, io.EOF) {
			return out
		} else if err != nil {
			t.Fatalf("decode: %v\n%s", err, data)
		}
		if len(obj.Object) > 0 {
			out = append(out, obj)
		}
	}
}

func kinds(docs []*unstructured.Unstructured) []string {
	out := make([]string, len(docs))
	for i, d := range docs {
		out[i] = d.GetKind()
	}

	return out
}

func inTempProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)

	return dir
}

func dryRun(t *testing.T, cfg *rest.Config, docs []*unstructured.Unstructured) {
	t.Helper()
	cl, err := client.New(cfg, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		err := cl.Patch(t.Context(), d.DeepCopy(), client.Apply, client.FieldOwner("test"), client.ForceOwnership, client.DryRunAll) //nolint:staticcheck // unstructured objects are not runtime.ApplyConfiguration
		if err != nil {
			t.Errorf("server-side dry run of %s %s: %v", d.GetKind(), d.GetName(), err)
		}
	}
}

func TestRulesGrantTheSubjectItsOwnedKindsEventsAndLeases(t *testing.T) {
	got, err := operator.Rules(cacheOptions())
	if err != nil {
		t.Fatal(err)
	}

	crud := []string{"get", "list", "watch", "create", "update", "patch", "delete"}
	want := []rbacv1.PolicyRule{
		{APIGroups: []string{""}, Resources: []string{"events"}, Verbs: []string{"create", "patch"}},
		{APIGroups: []string{"apps"}, Resources: []string{"statefulsets"}, Verbs: crud},
		{APIGroups: []string{"cache.example.com"}, Resources: []string{"caches"}, Verbs: []string{"get", "list", "watch", "update", "patch"}},
		{APIGroups: []string{"cache.example.com"}, Resources: []string{"caches/finalizers"}, Verbs: []string{"update"}},
		{APIGroups: []string{"cache.example.com"}, Resources: []string{"caches/status"}, Verbs: []string{"get", "update", "patch"}},
		{APIGroups: []string{"coordination.k8s.io"}, Resources: []string{"leases"}, Verbs: crud},
		{APIGroups: []string{"events.k8s.io"}, Resources: []string{"events"}, Verbs: []string{"create", "patch"}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("rules differ (-want +got):\n%s", diff)
	}
}

func TestAControllerThatExecsGetsThePodsExecPermission(t *testing.T) {
	opts := operator.Options{Resources: fixture.Resources, Name: "caches", Controllers: func(c *operator.Router, _ *operator.Config) {
		c.Reconcile(func(*operator.Request, *fixture.Cache) *operator.Result { return nil }).Execs()
	}}

	got, err := operator.Rules(opts)
	if err != nil {
		t.Fatal(err)
	}

	want := rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods/exec"}, Verbs: []string{"get", "create"}}
	if !slices.ContainsFunc(got, func(r rbacv1.PolicyRule) bool { return cmp.Equal(r, want) }) {
		t.Fatalf("no pods/exec rule in %+v", got)
	}
}

func TestRulesMergeResourcesOfOneGroupThatShareTheirVerbs(t *testing.T) {
	opts := operator.Options{Resources: fixture.Resources, Controllers: func(c *operator.Router, _ *operator.Config) {
		c.Reconcile(func(*operator.Request, *corev1.ConfigMap) *operator.Result { return nil }).Owns[corev1.Service]()
		c.Reconcile(func(*operator.Request, *corev1.Secret) *operator.Result { return nil }).Owns[corev1.Service]()
	}}

	got, err := operator.Rules(opts)
	if err != nil {
		t.Fatal(err)
	}

	var core []rbacv1.PolicyRule
	for _, r := range got {
		if r.APIGroups[0] == "" {
			core = append(core, r)
		}
	}
	want := []rbacv1.PolicyRule{
		{APIGroups: []string{""}, Resources: []string{"configmaps", "secrets"}, Verbs: []string{"get", "list", "watch", "update", "patch"}},
		{APIGroups: []string{""}, Resources: []string{"configmaps/finalizers", "secrets/finalizers"}, Verbs: []string{"update"}},
		{APIGroups: []string{""}, Resources: []string{"configmaps/status", "secrets/status"}, Verbs: []string{"get", "update", "patch"}},
		{APIGroups: []string{""}, Resources: []string{"events"}, Verbs: []string{"create", "patch"}},
		{APIGroups: []string{""}, Resources: []string{"services"}, Verbs: []string{"get", "list", "watch", "create", "update", "patch", "delete"}},
	}
	if diff := cmp.Diff(want, core); diff != "" {
		t.Fatalf("core rules (-want +got):\n%s", diff)
	}
}

func TestPatchesAndWatchesOnOneKindGiveOneReadKindAndThePatchVerb(t *testing.T) {
	var b *operator.Binding
	opts := operator.Options{Resources: fixture.Resources, Controllers: func(c *operator.Router, _ *operator.Config) {
		b = c.Reconcile(func(*operator.Request, *corev1.ConfigMap) *operator.Result { return nil }).
			Patches[corev1.PersistentVolumeClaim]().
			Watches[corev1.PersistentVolumeClaim]()
	}}

	got, err := operator.Rules(opts)
	if err != nil {
		t.Fatal(err)
	}

	var verbs [][]string
	for _, r := range got {
		if len(r.Resources) == 1 && r.Resources[0] == "persistentvolumeclaims" {
			verbs = append(verbs, r.Verbs)
		}
	}
	if len(b.ReadKinds()) != 1 || !cmp.Equal(verbs, [][]string{{"get", "list", "watch", "patch"}}) {
		t.Fatalf("read kinds = %v, verbs = %v", b.ReadKinds(), verbs)
	}
}

func TestARuleForAnUnregisteredKindNamesTheType(t *testing.T) {
	opts := operator.Options{Resources: fixture.Resources, Controllers: func(c *operator.Router, _ *operator.Config) {
		c.Reconcile(func(*operator.Request, *unregistered) *operator.Result { return nil })
	}}

	_, err := operator.Rules(opts)

	if err == nil || !strings.Contains(err.Error(), "unregistered") {
		t.Fatalf("err = %v", err)
	}
}

func TestInstallPrintWritesTheCRDsOnly(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())

	out := cluster.Operator().Command("install", "--print").AssertSuccess()

	if diff := cmp.Diff([]string{"CustomResourceDefinition", "CustomResourceDefinition"}, kinds(documents(t, out.Stdout))); diff != "" {
		t.Fatalf("kinds (-want +got):\n%s", diff)
	}
}

func TestInstallPrintTakesDescriptionsFromTheSourceOfTheWorkingDirectory(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())

	withSource := cluster.Operator().Command("install", "--print").AssertSuccess().Stdout
	inTempProject(t)
	withoutSource := cluster.Operator().Command("install", "--print").AssertSuccess().Stdout

	if !strings.Contains(withSource, "description: Cache is a cache of key-value pairs.") || strings.Contains(withoutSource, "description:") {
		t.Fatalf("with source:\n%s\nwithout source:\n%s", withSource, withoutSource)
	}
}

func TestInstallPrintIsStable(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())

	first := cluster.Operator().Command("install", "--print").Stdout
	second := cluster.Operator().Command("install", "--print").Stdout

	if first != second || first == "" {
		t.Fatalf("outputs differ or are empty:\n%s\n---\n%s", first, second)
	}
}

func TestInstallRefusesAnArgumentItDoesNotKnow(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())

	for _, args := range [][]string{{"--bogus"}, {"stray"}, {"--namespace=ops"}, {"--no-rbac"}} {
		if out := cluster.Operator().Command("install", append([]string{"--print"}, args...)...); out.Code != 1 || out.Stderr == "" {
			t.Errorf("install %v: code=%d stderr=%q", args, out.Code, out.Stderr)
		}
	}
}

func TestTheGeneratedFilesPassAServerSideDryRun(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)

	cluster.Operator().Command("build", "--out=deploy").AssertSuccess()

	for _, file := range []string{"crds/caches.cache.example.com.yaml", "rbac/role.yaml"} {
		data, err := os.ReadFile(filepath.Join(dir, "deploy", file))
		if err != nil {
			t.Fatal(err)
		}
		dryRun(t, cluster.RESTConfig(), documents(t, string(data)))
	}
}

func TestInstallAppliesTheCRDsToTheClusterOfTheKubeconfigTwice(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	t.Setenv("KUBECONFIG", kubeconfigFor(t, cluster.RESTConfig()))

	cluster.Operator().Command("install").AssertSuccess()
	out := cluster.Operator().Command("install").AssertSuccess()

	cl, err := client.New(cluster.RESTConfig(), client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	def := &apiextensionsv1.CustomResourceDefinition{}
	if err := cl.Get(t.Context(), client.ObjectKey{Name: "caches.cache.example.com"}, def); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Stdout+out.Stderr, "applied CustomResourceDefinition caches.cache.example.com") {
		t.Fatalf("output = %q %q", out.Stdout, out.Stderr)
	}
	if managers := def.ManagedFields; len(managers) == 0 || managers[0].Manager != "caches" {
		t.Fatalf("managed fields = %+v", managers)
	}
}

func TestInstallWithoutAClusterFailsWithAMessage(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))

	out := cluster.Operator().Command("install")

	if out.Code != 1 || out.Stderr == "" {
		t.Fatalf("code=%d stderr=%q", out.Code, out.Stderr)
	}
}

func listing(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		out = append(out, filepath.ToSlash(rel))

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return out
}

func TestBuildWritesTheCRDsTheRBACTheSettingsAndTheOperatorFiles(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)

	cluster.Operator().Command("build", "--out=deploy").AssertSuccess()

	want := []string{
		"crds/caches.cache.example.com.yaml", "crds/cachesettings.cache.example.com.yaml",
		"operator/bindings.yaml", "operator/deployment.yaml", "operator/serviceaccount.yaml",
		"rbac/role.yaml", "settings/cluster.yaml",
	}
	if diff := cmp.Diff(want, listing(t, filepath.Join(dir, "deploy"))); diff != "" {
		t.Fatalf("files (-want +got):\n%s", diff)
	}
	if _, err := os.Stat(filepath.Join(dir, "charts")); !os.IsNotExist(err) {
		t.Fatalf("build wrote a chart: %v", err)
	}
}

func TestTheRoleFileHoldsOnlyTheClusterRoleOfTheOperator(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)

	cluster.Operator().Command("build").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	docs := documents(t, string(data))
	if diff := cmp.Diff([]string{"ClusterRole"}, kinds(docs)); diff != "" {
		t.Fatalf("kinds (-want +got):\n%s", diff)
	}
	if name := docs[0].GetName(); name != "caches" {
		t.Fatalf("name = %q", name)
	}
	if strings.Contains(string(data), "LEADER_ELECTION") || strings.Contains(string(data), "METRICS_ADDR") {
		t.Fatalf("role:\n%s", data)
	}
}

func TestTheSettingsObjectNamesTheOnlyAllowedNameAndGetsTheSchemaDefaultsMapsIncluded(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)
	cluster.Operator().Command("build").AssertSuccess()
	data, err := os.ReadFile(filepath.Join(dir, "deploy/settings/cluster.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cluster.AssertCreateRejected(&fixture.CacheSettings{Name: "other"}, "the only allowed name is cluster")

	settings := documents(t, string(data))[0]
	if err := cluster.Client().Create(t.Context(), settings); err != nil {
		t.Fatal(err)
	}

	if got := cluster.Get[fixture.CacheSettings]("cluster").Spec.Currency; got != "EUR" {
		t.Fatalf("currency = %q, want EUR", got)
	}
	if got := cluster.Get[fixture.CacheSettings]("cluster").Spec.Labels; !cmp.Equal(got, map[string]string{"tier": "gold"}) {
		t.Fatalf("labels = %v, want the map default", got)
	}
}

func TestBuildWithWatchNamespaceWritesRolesForThatNamespaceTheClusterScopedKindsAndTheLeases(t *testing.T) {
	opts := cacheOptions()
	opts.Controllers = func(c *operator.Router, _ *operator.Config) {
		c.Reconcile(fixture.Reconcile).Owns[appsv1.StatefulSet]().Reads[fixture.CacheSettings]()
	}
	cluster := operatortest.New(t, opts)
	dir := inTempProject(t)

	cluster.Operator().Command("build", "--watch-namespace=db", "--namespace=ops").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	docs := documents(t, string(data))
	if diff := cmp.Diff([]string{"Role", "ClusterRole", "Role"}, kinds(docs)); diff != "" {
		t.Fatalf("kinds (-want +got):\n%s", diff)
	}
	if docs[0].GetName() != "caches" || docs[0].GetNamespace() != "db" || docs[2].GetName() != "caches-leader" || docs[2].GetNamespace() != "ops" {
		t.Fatalf("roles = %s/%s and %s/%s", docs[0].GetNamespace(), docs[0].GetName(), docs[2].GetNamespace(), docs[2].GetName())
	}
	if strings.Contains(fmt.Sprint(docs[0].Object["rules"]), "leases") || strings.Contains(fmt.Sprint(docs[0].Object["rules"]), "cachesettings") {
		t.Fatalf("the namespaced role holds the leases or the cluster-scoped kind: %v", docs[0].Object["rules"])
	}
	if !strings.Contains(fmt.Sprint(docs[1].Object["rules"]), "cachesettings") || !strings.Contains(fmt.Sprint(docs[2].Object["rules"]), "leases") {
		t.Fatalf("cluster role = %v, leader role = %v", docs[1].Object["rules"], docs[2].Object["rules"])
	}
}

func TestBuildWithWatchNamespaceRefusesAControllerOfAClusterScopedKind(t *testing.T) {
	opts := cacheOptions()
	opts.Controllers = func(c *operator.Router, _ *operator.Config) {
		c.Reconcile(func(*operator.Request, *fixture.CacheSettings) *operator.Result { return nil })
	}
	cluster := operatortest.New(t, opts)
	inTempProject(t)

	out := cluster.Operator().Command("build", "--watch-namespace=db")

	if out.Code != 1 || !strings.Contains(out.Stderr, "cluster-scoped") {
		t.Fatalf("code=%d stderr=%q", out.Code, out.Stderr)
	}
}

func TestBuildCheckPassesAfterBuildAndFailsWhenAFileChangesIsMissingOrIsStale(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)
	cluster.Operator().Command("build").AssertSuccess()
	cluster.Operator().Command("build", "--check").AssertSuccess()

	role := filepath.Join(dir, "deploy/rbac/role.yaml")
	if err := os.WriteFile(role, []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, "deploy/crds/old.yaml")
	if err := os.WriteFile(stale, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "deploy/settings/cluster.yaml")); err != nil {
		t.Fatal(err)
	}

	out := cluster.Operator().Command("build", "--check")

	for _, want := range []string{"rbac/role.yaml: differs", "crds/old.yaml: not generated", "settings/cluster.yaml: missing"} {
		if out.Code != 1 || !strings.Contains(out.Stderr, want) {
			t.Fatalf("code=%d stderr=%q, want %q", out.Code, out.Stderr, want)
		}
	}
}

func TestBuildCheckFailsWhenAnAPISchemaSnapshotIsStaleOrMissing(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)
	cluster.Operator().Command("build").AssertSuccess()
	snapshot := filepath.Join(dir, "api/v1/schema.json")

	if err := os.WriteFile(snapshot, []byte("[]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := cluster.Operator().Command("build", "--check")
	if err := os.Remove(snapshot); err != nil {
		t.Fatal(err)
	}
	missing := cluster.Operator().Command("build", "--check")

	if stale.Code != 1 || !strings.Contains(stale.Stderr, "api/v1/schema.json: differs") {
		t.Fatalf("stale: code=%d stderr=%q", stale.Code, stale.Stderr)
	}
	if missing.Code != 1 || !strings.Contains(missing.Stderr, "api/v1/schema.json: missing") {
		t.Fatalf("missing: code=%d stderr=%q", missing.Code, missing.Stderr)
	}
}

func TestBuildCheckWritesNothing(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)

	out := cluster.Operator().Command("build", "--check")

	if out.Code != 1 {
		t.Fatalf("code=%d stderr=%q", out.Code, out.Stderr)
	}
	if files := listing(t, dir); len(files) != 0 {
		t.Fatalf("files = %v", files)
	}
}

func TestBuildReplacesWhatItWroteBeforeInItsFolders(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)
	cluster.Operator().Command("build").AssertSuccess()
	stale := filepath.Join(dir, "deploy/crds/stale.yaml")
	if err := os.WriteFile(stale, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(dir, "deploy/kustomization.yaml")
	if err := os.WriteFile(mine, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}

	cluster.Operator().Command("build").AssertSuccess()

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale file survived: %v", err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Fatalf("a file outside the generated folders went: %v", err)
	}
}

func TestBuildWritesTheSchemaOfEachVersionToItsAPIFolder(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)

	cluster.Operator().Command("build").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "api/v1/schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var list []map[string]any
	if err := json.Unmarshal(data, &list); err != nil || len(list) != 2 || list[0]["kind"] != "CustomResourceDefinition" {
		t.Fatalf("err = %v, schema.json:\n%s", err, data)
	}
}

func editReleasedSchema(t *testing.T, dir string, edit func(spec map[string]any)) {
	t.Helper()
	path := filepath.Join(dir, "api/v1/schema.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var list []map[string]any
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatal(err)
	}
	for _, def := range list {
		if name, _, _ := unstructured.NestedString(def, "metadata", "name"); name != "caches.cache.example.com" {
			continue
		}
		versions, _, _ := unstructured.NestedSlice(def, "spec", "versions")
		props, _, _ := unstructured.NestedMap(versions[0].(map[string]any), "schema", "openAPIV3Schema", "properties", "spec", "properties")
		edit(props)
		if err := unstructured.SetNestedMap(versions[0].(map[string]any), props, "schema", "openAPIV3Schema", "properties", "spec", "properties"); err != nil {
			t.Fatal(err)
		}
		if err := unstructured.SetNestedSlice(def, versions, "spec", "versions"); err != nil {
			t.Fatal(err)
		}
	}
	data, err = json.MarshalIndent(list, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBuildFailsWhenAFieldOfTheReleasedSchemaIsGoneAndWritesNothing(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)
	cluster.Operator().Command("build").AssertSuccess()
	editReleasedSchema(t, dir, func(spec map[string]any) { spec["legacy"] = map[string]any{"type": "string"} })
	if err := os.RemoveAll(filepath.Join(dir, "deploy")); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, "api/v1/schema.json"))

	out := cluster.Operator().Command("build")

	after, _ := os.ReadFile(filepath.Join(dir, "api/v1/schema.json"))
	if out.Code != 1 || !strings.Contains(out.Stderr, "legacy") || !strings.Contains(out.Stderr, "caches.cache.example.com") {
		t.Fatalf("code=%d stderr=%q", out.Code, out.Stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "deploy")); !os.IsNotExist(err) || string(before) != string(after) {
		t.Fatalf("build wrote files despite the failure: %v", err)
	}
}

func TestBuildNamesTheLineOfTheReleasedSchemaThatTheCodeBreaksAndSuggestsANewVersion(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)
	cluster.Operator().Command("build").AssertSuccess()
	editReleasedSchema(t, dir, func(spec map[string]any) { spec["legacy"] = map[string]any{"type": "string"} })

	out := cluster.Operator().Command("build")

	if out.Code != 1 {
		t.Fatalf("code=%d", out.Code)
	}
	operatortest.AssertSnapshot(t, out.Stderr)
}

func TestBuildFailsWhenAFieldChangesTypeInTheSameVersion(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)
	cluster.Operator().Command("build").AssertSuccess()
	editReleasedSchema(t, dir, func(spec map[string]any) {
		replicas := spec["replicas"].(map[string]any)
		replicas["type"] = "string"
		delete(replicas, "format")
	})

	out := cluster.Operator().Command("build", "--check")

	if out.Code != 1 || !strings.Contains(out.Stderr, "replicas") {
		t.Fatalf("code=%d stderr=%q", out.Code, out.Stderr)
	}
}

func TestBuildAcceptsAReleasedSchemaWhoseParentDefaultWasAnEmptyObject(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)
	cluster.Operator().Command("build").AssertSuccess()
	editReleasedSchema(t, dir, func(spec map[string]any) { spec["storage"].(map[string]any)["default"] = map[string]any{} })

	cluster.Operator().Command("build").AssertSuccess()
}

func TestBuildStillFailsWhenTheDefaultOfAChildChanged(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)
	cluster.Operator().Command("build").AssertSuccess()
	editReleasedSchema(t, dir, func(spec map[string]any) {
		storage := spec["storage"].(map[string]any)
		storage["default"] = map[string]any{}
		storage["properties"].(map[string]any)["size"].(map[string]any)["default"] = "20Gi"
	})

	out := cluster.Operator().Command("build", "--check")

	if out.Code != 1 || !strings.Contains(out.Stderr, "default") {
		t.Fatalf("code=%d stderr=%q", out.Code, out.Stderr)
	}
}

func TestBuildAcceptsANewFieldAndWritesTheNewSchema(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)
	cluster.Operator().Command("build").AssertSuccess()
	editReleasedSchema(t, dir, func(spec map[string]any) { delete(spec, "hold") })

	cluster.Operator().Command("build").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "api/v1/schema.json"))
	if err != nil || !strings.Contains(string(data), `"hold"`) {
		t.Fatalf("err = %v, the new field is not in schema.json", err)
	}
}

func TestBuildWithoutAnOperatorNameFailsWithAMessage(t *testing.T) {
	opts := cacheOptions()
	opts.Name = ""
	cluster := operatortest.New(t, opts)
	inTempProject(t)

	out := cluster.Operator().Command("build")

	if out.Code != 1 || !strings.Contains(out.Stderr, "Options.Name") {
		t.Fatalf("code=%d stderr=%q", out.Code, out.Stderr)
	}
}

type unregistered struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
}

func (u *unregistered) DeepCopyObject() runtime.Object { return u }

func bindEdit() rbacv1.PolicyRule {
	return rbacv1.PolicyRule{APIGroups: []string{"rbac.authorization.k8s.io"}, Resources: []string{"clusterroles"}, ResourceNames: []string{"edit"}, Verbs: []string{"bind"}}
}

func TestPermissionsLandInTheClusterRoleThatBuildWrites(t *testing.T) {
	opts := cacheOptions()
	opts.Permissions = []rbacv1.PolicyRule{bindEdit()}
	cluster := operatortest.New(t, opts)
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
	if !slices.ContainsFunc(role.Rules, func(r rbacv1.PolicyRule) bool { return cmp.Equal(r, bindEdit()) }) {
		t.Fatalf("no bind rule in:\n%s", data)
	}
	if !slices.ContainsFunc(role.Rules, func(r rbacv1.PolicyRule) bool { return slices.Contains(r.Resources, "caches") }) {
		t.Fatalf("the generated rules are gone:\n%s", data)
	}
	dryRun(t, cluster.RESTConfig(), docs)
}

func TestPermissionsLandInTheNamespaceRoleWithWatchNamespace(t *testing.T) {
	opts := cacheOptions()
	opts.Permissions = []rbacv1.PolicyRule{bindEdit()}
	cluster := operatortest.New(t, opts)
	dir := inTempProject(t)

	cluster.Operator().Command("build", "--watch-namespace=apps").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	docs := documents(t, string(data))
	for _, ns := range []string{"apps", "caches"} {
		cluster.Create(&corev1.Namespace{Name: ns})
	}
	dryRun(t, cluster.RESTConfig(), docs)
	for _, doc := range docs {
		has := strings.Contains(documentOf(t, doc), `"bind"`)
		if want := doc.GetKind() == "Role" && doc.GetNamespace() == "apps"; has != want {
			t.Errorf("%s %s has the bind rule = %v, want %v", doc.GetKind(), doc.GetName(), has, want)
		}
	}
}

func TestPermissionsThatCannotWorkFailBuild(t *testing.T) {
	cases := map[string]rbacv1.PolicyRule{
		"mixed resources and urls": {APIGroups: []string{""}, Resources: []string{"secrets"}, NonResourceURLs: []string{"/healthz"}, Verbs: []string{"get"}},
		"no verbs":                 {APIGroups: []string{""}, Resources: []string{"secrets"}},
		"no resources":             {APIGroups: []string{""}, Verbs: []string{"get"}},
		"no api groups":            {Resources: []string{"secrets"}, Verbs: []string{"get"}},
	}
	for name, rule := range cases {
		t.Run(name, func(t *testing.T) {
			opts := cacheOptions()
			opts.Permissions = []rbacv1.PolicyRule{rule}
			cluster := operatortest.New(t, opts)
			inTempProject(t)

			out := cluster.Operator().Command("build")

			if out.Code != 1 || !strings.Contains(out.Stderr, "Options.Permissions[0]") {
				t.Fatalf("code=%d stderr=%q", out.Code, out.Stderr)
			}
		})
	}
}

func TestNonResourceURLPermissionsWorkClusterWideAndFailWithWatchNamespace(t *testing.T) {
	opts := cacheOptions()
	opts.Permissions = []rbacv1.PolicyRule{{NonResourceURLs: []string{"/healthz"}, Verbs: []string{"get"}}}
	cluster := operatortest.New(t, opts)
	dir := inTempProject(t)

	cluster.Operator().Command("build").AssertSuccess()
	out := cluster.Operator().Command("build", "--watch-namespace=apps")

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "/healthz") {
		t.Fatalf("no nonResourceURLs rule:\n%s", data)
	}
	if out.Code != 1 || !strings.Contains(out.Stderr, "a Role cannot hold") {
		t.Fatalf("code=%d stderr=%q", out.Code, out.Stderr)
	}
}

func TestBuildReportsOnlyTheFilesThatChangedAndRewritesOnlyThose(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)
	cluster.Operator().Command("build").AssertSuccess()
	role := filepath.Join(dir, "deploy/rbac/role.yaml")
	if err := os.WriteFile(role, []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, "deploy/crds/old.yaml")
	if err := os.WriteFile(stale, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := cluster.Operator().Command("build")

	out.AssertSuccess()
	updated := strings.Count(out.Stderr, "updated ") + strings.Count(out.Stderr, "created ")
	if updated != 1 || !strings.Contains(out.Stderr, "updated "+filepath.Join("deploy", "rbac", "role.yaml")) || !strings.Contains(out.Stderr, "removed "+filepath.Join("deploy", "crds", "old.yaml")) {
		t.Fatalf("stdout = %q", out.Stderr)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale file kept: %v", err)
	}
}

func TestBuildWithNothingToChangeSaysSoInOneLine(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	inTempProject(t)
	cluster.Operator().Command("build").AssertSuccess()

	out := cluster.Operator().Command("build")

	out.AssertSuccess()
	if lines := strings.Split(strings.TrimSpace(out.Stderr), "\n"); len(lines) != 1 || !strings.Contains(lines[0], "is up to date") {
		t.Fatalf("stdout = %q", out.Stderr)
	}
}
