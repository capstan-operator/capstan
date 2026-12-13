package manifest_test

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/utils/ptr"

	"github.com/capstan-operator/capstan/crd"
	"github.com/capstan-operator/capstan/manifest"
	"github.com/capstan-operator/capstan/manifest/internal/fixture"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func spec(t *testing.T) manifest.Spec {
	t.Helper()
	def, err := crd.For(schema.GroupVersion{Group: "cache.acme.io", Version: "v1"}, &fixture.Cache{})
	if err != nil {
		t.Fatal(err)
	}

	return manifest.Spec{
		Name: "sessions",
		CRDs: []*apiextensionsv1.CustomResourceDefinition{def},
		Roles: []runtime.Object{&rbacv1.ClusterRole{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole"},
			ObjectMeta: metav1.ObjectMeta{Name: "sessions"},
			Rules: []rbacv1.PolicyRule{
				{APIGroups: []string{""}, Resources: []string{"events"}, Verbs: []string{"create", "patch"}},
				{APIGroups: []string{"cache.acme.io"}, Resources: []string{"caches"}, Verbs: []string{"get", "list", "watch", "update", "patch"}},
			},
		}},
	}
}

func webhooks(s manifest.Spec) manifest.Spec {
	s.Validating = &admissionregistrationv1.ValidatingWebhookConfiguration{
		TypeMeta:   metav1.TypeMeta{APIVersion: "admissionregistration.k8s.io/v1", Kind: "ValidatingWebhookConfiguration"},
		ObjectMeta: metav1.ObjectMeta{Name: "sessions"},
		Webhooks: []admissionregistrationv1.ValidatingWebhook{{
			Name:                    "caches.cache.acme.io",
			AdmissionReviewVersions: []string{"v1"},
			SideEffects:             ptr.To(admissionregistrationv1.SideEffectClassNone),
			ClientConfig: admissionregistrationv1.WebhookClientConfig{
				Service: &admissionregistrationv1.ServiceReference{Name: "sessions", Namespace: "sessions", Path: ptr.To("/validate")},
			},
		}},
	}
	s.Mutating = &admissionregistrationv1.MutatingWebhookConfiguration{
		TypeMeta:   metav1.TypeMeta{APIVersion: "admissionregistration.k8s.io/v1", Kind: "MutatingWebhookConfiguration"},
		ObjectMeta: metav1.ObjectMeta{Name: "sessions"},
	}

	return s
}

func settings(name string, kind string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "cache.acme.io/v1",
		"kind":       kind,
		"metadata":   map[string]any{"name": name},
		"spec":       map[string]any{},
	}}
}

func matchesGolden(t *testing.T, got []byte, golden string) {
	t.Helper()
	if *update {
		if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("output differs from %s, run with -update to see the diff:\n%s", golden, got)
	}
}

func paths(files map[string][]byte) []string {
	var out []string
	for name := range files {
		out = append(out, name)
	}
	slices.Sort(out)

	return out
}

func TestTheFilesMatchTheGoldenFiles(t *testing.T) {
	s := webhooks(spec(t))
	s.Settings = []*unstructured.Unstructured{settings("cluster", "CacheSettings")}

	files, err := s.Files()
	if err != nil {
		t.Fatal(err)
	}

	for name, content := range files {
		matchesGolden(t, content, filepath.Join("testdata/deploy", name))
	}
	assertNoStaleGolden(t, "testdata/deploy", files)
}

func TestOnlyWhatTheCodeUsesIsWritten(t *testing.T) {
	files, err := spec(t).Files()
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"crds/caches.cache.acme.io.yaml", "rbac/role.yaml"}
	if diff := cmp.Diff(want, paths(files)); diff != "" {
		t.Fatalf("files (-want +got):\n%s", diff)
	}
}

func TestSettingsObjectsOfOneNameShareAFileInTheirOrder(t *testing.T) {
	s := spec(t)
	s.Settings = []*unstructured.Unstructured{settings("cluster", "CacheSettings"), settings("cluster", "BackupSettings")}

	files, err := s.Files()
	if err != nil {
		t.Fatal(err)
	}

	got := string(files["settings/cluster.yaml"])
	if strings.Count(got, "---\n") != 1 || strings.Index(got, "CacheSettings") > strings.Index(got, "BackupSettings") {
		t.Fatalf("settings/cluster.yaml:\n%s", got)
	}
}

func TestInstallHoldsOnlyTheCRDs(t *testing.T) {
	got, err := webhooks(spec(t)).Install()
	if err != nil {
		t.Fatal(err)
	}

	if strings.Count(string(got), "kind: CustomResourceDefinition") != 1 || strings.Contains(string(got), "ClusterRole") || strings.Contains(string(got), "Webhook") {
		t.Fatalf("install:\n%s", got)
	}
}

func TestASpecWithoutANameIsAnError(t *testing.T) {
	_, err := manifest.Spec{}.Files()

	if err == nil || !strings.Contains(err.Error(), "Options.Name") {
		t.Fatalf("err = %v", err)
	}
}

func TestDifferencesNameWhatIsMissingStaleAndChanged(t *testing.T) {
	want := map[string][]byte{"crds/a.yaml": []byte("a"), "rbac/role.yaml": []byte("new"), "settings/cluster.yaml": []byte("s")}
	have := map[string][]byte{"crds/a.yaml": []byte("a"), "rbac/role.yaml": []byte("old"), "crds/gone.yaml": []byte("g")}

	got := manifest.Differences(want, have)

	wantDiff := []string{"crds/gone.yaml: not generated", "rbac/role.yaml: differs", "settings/cluster.yaml: missing"}
	if diff := cmp.Diff(wantDiff, got); diff != "" {
		t.Fatalf("differences (-want +got):\n%s", diff)
	}
}

func assertNoStaleGolden(t *testing.T, dir string, files map[string][]byte) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if _, ok := files[rel]; !ok {
			t.Errorf("golden file %s has no matching output", p)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
