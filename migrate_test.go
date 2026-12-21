package operator

import (
	"context"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func twoVersionDefinition() *apiextensionsv1.CustomResourceDefinition {
	def := backupDefinition("the backup")
	v2 := def.Spec.Versions[0].DeepCopy()
	v2.Name = "v2"
	def.Spec.Versions[0].Storage = false
	def.Spec.Versions = append(def.Spec.Versions, *v2)

	return def
}

func liveDefinition(storedVersion string, storing string) *unstructured.Unstructured {
	live := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": "backups.example.com"},
		"spec": map[string]any{"versions": []any{
			map[string]any{"name": "v1", "storage": storing == "v1"},
			map[string]any{"name": "v2", "storage": storing == "v2"},
		}},
		"status": map[string]any{"storedVersions": []any{storedVersion}},
	}}
	live.SetGroupVersionKind(schema.GroupVersionKind{Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinition"})

	return live
}

func TestMigrateRefusesWhenTheClusterCRDDoesNotStoreTheTargetVersion(t *testing.T) {
	def := twoVersionDefinition()
	def.Spec.Versions[1].Storage = true
	api := fake.NewClientBuilder().WithObjects(liveDefinition("v1", "v1")).Build()

	_, _, err := migrateKind(context.Background(), api, def)

	if err == nil || !strings.Contains(err.Error(), "does not store v2") {
		t.Fatalf("err = %v", err)
	}
}
