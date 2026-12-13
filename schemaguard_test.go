package operator

import (
	"os"
	"path/filepath"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func backupDefinition(description string) *apiextensionsv1.CustomResourceDefinition {
	return &apiextensionsv1.CustomResourceDefinition{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apiextensions.k8s.io/v1", Kind: "CustomResourceDefinition"},
		ObjectMeta: metav1.ObjectMeta{Name: "backups.example.com"},
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group: "example.com",
			Names: apiextensionsv1.CustomResourceDefinitionNames{Kind: "Backup", Plural: "backups", Singular: "backup", ListKind: "BackupList"},
			Scope: apiextensionsv1.NamespaceScoped,
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{
				Name:    "v1",
				Served:  true,
				Storage: true,
				Schema: &apiextensionsv1.CustomResourceValidation{OpenAPIV3Schema: &apiextensionsv1.JSONSchemaProps{
					Type: "object",
					Properties: map[string]apiextensionsv1.JSONSchemaProps{
						"spec": {Type: "object", Description: description, Properties: map[string]apiextensionsv1.JSONSchemaProps{
							"size": {Type: "integer", Description: description},
						}},
					},
				}},
			}},
		},
	}
}

func releasedRoot(t *testing.T, def *apiextensionsv1.CustomResourceDefinition) string {
	t.Helper()
	files, err := schemaFiles([]*apiextensionsv1.CustomResourceDefinition{def})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for path, data := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, path), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return root
}

func TestChangedDescriptionIsNotABreakingChange(t *testing.T) {
	root := releasedRoot(t, backupDefinition("the backup"))

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{backupDefinition("the backup, reworded")})

	if err != nil || len(got) != 0 {
		t.Fatalf("problems = %v, err = %v", got, err)
	}
}

func TestAddedDescriptionIsNotABreakingChange(t *testing.T) {
	root := releasedRoot(t, backupDefinition(""))

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{backupDefinition("the backup")})

	if err != nil || len(got) != 0 {
		t.Fatalf("problems = %v, err = %v", got, err)
	}
}

func TestRemovedPropertyIsStillABreakingChange(t *testing.T) {
	root := releasedRoot(t, backupDefinition("the backup"))
	current := backupDefinition("the backup")
	delete(current.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties, "size")

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{current})

	if err != nil || len(got) != 1 {
		t.Fatalf("problems = %v, err = %v", got, err)
	}
}
