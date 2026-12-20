package operatortest_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func validatingOptions() operator.Options {
	return webhooksOf(func(c *operator.Router) {
		c.Validate(func(_ *operator.Request, _, _ *fixture.Cache) error { return nil })
	})
}

func membersOptions() operator.Options {
	opts := cacheOptions()
	opts.Controllers = func(c *operator.Router, _ *operator.Config) {
		c.Reconcile(fixture.Reconcile).Members().OwnsInMembers[corev1.ConfigMap]()
	}

	return opts
}

func operatorFiles(t *testing.T, dir string) string {
	t.Helper()
	var out strings.Builder
	for _, name := range listing(t, filepath.Join(dir, "deploy/operator")) {
		data, err := os.ReadFile(filepath.Join(dir, "deploy/operator", name))
		if err != nil {
			t.Fatal(err)
		}
		out.WriteString("# " + name + "\n" + string(data))
	}

	return out.String()
}

func buildOperatorFiles(t *testing.T, opts operator.Options, args ...string) string {
	t.Helper()
	cluster := operatortest.New(t, opts)
	dir := inTempProject(t)

	cluster.Operator().Command("build", args...).AssertSuccess()

	return operatorFiles(t, dir)
}

func TestAnOperatorWithoutWebhooksGetsOneReplicaAndNoService(t *testing.T) {
	got := buildOperatorFiles(t, cacheOptions())

	operatortest.AssertSnapshot(t, got)
}

func TestAnOperatorWithWebhooksGetsTwoReplicasAServiceAndABindingForItsWebhookRole(t *testing.T) {
	got := buildOperatorFiles(t, validatingOptions())

	operatortest.AssertSnapshot(t, got)
}

func TestAnOperatorThatWatchesOneNamespaceGetsRoleBindingsAndTheNamespaceInItsEnvironment(t *testing.T) {
	opts := cacheOptions()
	opts.Controllers = func(c *operator.Router, _ *operator.Config) {
		c.Reconcile(fixture.Reconcile).Owns[appsv1.StatefulSet]().Reads[fixture.CacheSettings]()
	}

	got := buildOperatorFiles(t, opts, "--watch-namespace=db", "--namespace=ops")

	operatortest.AssertSnapshot(t, got)
}

func TestAnOperatorWithMembersGetsABindingForItsMembersRole(t *testing.T) {
	got := buildOperatorFiles(t, membersOptions())

	operatortest.AssertSnapshot(t, got)
}

func TestTheServiceAndTheEnvironmentFollowTheServiceFlag(t *testing.T) {
	got := buildOperatorFiles(t, validatingOptions(), "--service=caches-webhooks")

	for _, want := range []string{"name: caches-webhooks\n  namespace: caches", "name: WEBHOOK_SERVICE\n          value: caches-webhooks"} {
		if !strings.Contains(got, want) {
			t.Errorf("deploy/operator lacks %q:\n%s", want, got)
		}
	}
}

func TestTheImageFlagSetsTheImageOfTheDeployment(t *testing.T) {
	got := buildOperatorFiles(t, cacheOptions(), "--image=ghcr.io/acme/caches:1.0.0")

	if !strings.Contains(got, "image: ghcr.io/acme/caches:1.0.0\n") {
		t.Fatalf("deployment:\n%s", got)
	}
}

func TestTheImageIsTheOperatorNameWithTheDevTagWhenNoFlagIsGiven(t *testing.T) {
	got := buildOperatorFiles(t, cacheOptions())

	if !strings.Contains(got, "image: caches:dev\n") {
		t.Fatalf("deployment:\n%s", got)
	}
}

func TestBuildCheckFailsWhenTheDeploymentIsOutOfDateAndWhenTheImageFlagChanges(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)
	cluster.Operator().Command("build").AssertSuccess()
	cluster.Operator().Command("build", "--check").AssertSuccess()

	if out := cluster.Operator().Command("build", "--check", "--image=caches:2"); out.Code != 1 || !strings.Contains(out.Stderr, "operator/deployment.yaml: differs") {
		t.Fatalf("code=%d stderr=%q", out.Code, out.Stderr)
	}
	if err := os.Remove(filepath.Join(dir, "deploy/operator/serviceaccount.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "deploy/operator/old.yaml"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := cluster.Operator().Command("build", "--check")

	for _, want := range []string{"operator/serviceaccount.yaml: missing", "operator/old.yaml: not generated"} {
		if out.Code != 1 || !strings.Contains(out.Stderr, want) {
			t.Fatalf("code=%d stderr=%q, want %q", out.Code, out.Stderr, want)
		}
	}
}

func TestBuildRemovesAStaleFileOfTheOperatorFolder(t *testing.T) {
	cluster := operatortest.New(t, validatingOptions())
	dir := inTempProject(t)
	cluster.Operator().Command("build").AssertSuccess()
	cluster.Operator().Command("build", "--check").AssertSuccess()

	stale := filepath.Join(dir, "deploy/operator/old.yaml")
	if err := os.WriteFile(stale, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cluster.Operator().Command("build").AssertSuccess()

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale file kept: %v", err)
	}
}

func TestTheOperatorFilesOfEachCaseDecodeAsTypedObjectsOfTheKindsThatRunTheOperator(t *testing.T) {
	cases := map[string]struct {
		opts operator.Options
		args []string
		want []string
	}{
		"no webhooks":     {cacheOptions(), nil, []string{"ClusterRoleBinding", "Deployment", "ServiceAccount"}},
		"webhooks":        {validatingOptions(), nil, []string{"ClusterRoleBinding", "RoleBinding", "Service", "Deployment", "ServiceAccount"}},
		"watch namespace": {cacheOptions(), []string{"--watch-namespace=db"}, []string{"RoleBinding", "RoleBinding", "Deployment", "ServiceAccount"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			cluster := operatortest.New(t, tc.opts)
			cluster.Operator().Command("build", tc.args...).AssertSuccess()

			got := decodedKinds(t, filepath.Join(dir, "deploy/operator"))
			if diff := cmp.Diff(sorted(tc.want), sorted(got)); diff != "" {
				t.Fatalf("objects (-want +got):\n%s", diff)
			}
		})
	}
}

func decodedKinds(t *testing.T, dir string) []string {
	t.Helper()
	var kinds []string
	for _, file := range listing(t, dir) {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		for _, doc := range documents(t, string(data)) {
			raw, err := doc.MarshalJSON()
			if err != nil {
				t.Fatal(err)
			}
			_, gvk, err := scheme.Codecs.UniversalDeserializer().Decode(raw, nil, nil)
			if err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			kinds = append(kinds, gvk.Kind)
		}
	}

	return kinds
}

func TestTheOperatorFilesPassAServerSideDryRun(t *testing.T) {
	cluster := operatortest.New(t, validatingOptions())
	dir := inTempProject(t)
	cluster.Operator().Command("build", "--namespace=caches-system").AssertSuccess()
	ns := &corev1.Namespace{}
	ns.Name = "caches-system"
	if err := cluster.Client().Create(t.Context(), ns); client.IgnoreAlreadyExists(err) != nil {
		t.Fatal(err)
	}

	for _, file := range listing(t, filepath.Join(dir, "deploy/operator")) {
		data, err := os.ReadFile(filepath.Join(dir, "deploy/operator", file))
		if err != nil {
			t.Fatal(err)
		}
		dryRun(t, cluster.RESTConfig(), documents(t, string(data)))
	}
}

func sorted(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)

	return out
}

func TestTheWebhookRoleLetsTheOperatorWriteOnlyItsOwnCertificateSecret(t *testing.T) {
	cluster := operatortest.New(t, validatingOptions())
	dir := inTempProject(t)

	cluster.Operator().Command("build", "--service=caches-webhooks").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var writes []rbacv1.PolicyRule
	for _, doc := range documents(t, string(data)) {
		if doc.GetKind() != "Role" || doc.GetName() != "caches-webhooks" {
			continue
		}
		var role rbacv1.Role
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(doc.Object, &role); err != nil {
			t.Fatal(err)
		}
		for _, rule := range role.Rules {
			if slices.Contains(rule.Verbs, "update") || slices.Contains(rule.Verbs, "patch") {
				writes = append(writes, rule)
			}
		}
	}

	want := []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"secrets"}, ResourceNames: []string{"caches-webhooks-certs"}, Verbs: []string{"update", "patch"}}}
	if diff := cmp.Diff(want, writes); diff != "" {
		t.Fatalf("rules that write (-want +got):\n%s", diff)
	}
}
