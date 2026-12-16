package operator

import (
	"os"
	"path/filepath"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
)

func backupDefinition(description string) *apiextensionsv1.CustomResourceDefinition {
	return &apiextensionsv1.CustomResourceDefinition{
		APIVersion: "apiextensions.k8s.io/v1", Kind: "CustomResourceDefinition",
		Name: "backups.example.com",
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

func settingsDefinition(spec apiextensionsv1.JSONSchemaProps) *apiextensionsv1.CustomResourceDefinition {
	def := backupDefinition("")
	def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"] = spec

	return def
}

func defaultedRetention() apiextensionsv1.JSONSchemaProps {
	return apiextensionsv1.JSONSchemaProps{Type: "integer", Default: &apiextensionsv1.JSON{Raw: []byte("30")}}
}

func TestDefaultedFieldAddedToAnEmptySpecIsNotABreakingChange(t *testing.T) {
	root := releasedRoot(t, settingsDefinition(apiextensionsv1.JSONSchemaProps{Type: "object"}))
	current := settingsDefinition(apiextensionsv1.JSONSchemaProps{
		Type:       "object",
		Properties: map[string]apiextensionsv1.JSONSchemaProps{"retentionDays": defaultedRetention()},
		Default:    &apiextensionsv1.JSON{Raw: []byte(`{"retentionDays":30}`)},
	})

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{current})

	if err != nil || len(got) != 0 {
		t.Fatalf("problems = %v, err = %v", got, err)
	}
}

func TestADefaultAddedToAnExistingFieldIsStillABreakingChange(t *testing.T) {
	released := apiextensionsv1.JSONSchemaProps{Type: "object", Properties: map[string]apiextensionsv1.JSONSchemaProps{"retentionDays": {Type: "integer"}}}
	root := releasedRoot(t, settingsDefinition(released))
	current := settingsDefinition(apiextensionsv1.JSONSchemaProps{
		Type:       "object",
		Properties: map[string]apiextensionsv1.JSONSchemaProps{"retentionDays": defaultedRetention()},
	})

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{current})

	if err != nil || len(got) != 1 {
		t.Fatalf("problems = %v, err = %v", got, err)
	}
}

func TestAMapReplacedByAStructWithADefaultedFieldIsStillABreakingChange(t *testing.T) {
	released := apiextensionsv1.JSONSchemaProps{Type: "object", Properties: map[string]apiextensionsv1.JSONSchemaProps{
		"labels": {Type: "object", AdditionalProperties: &apiextensionsv1.JSONSchemaPropsOrBool{Allows: true, Schema: &apiextensionsv1.JSONSchemaProps{Type: "string"}}},
	}}
	root := releasedRoot(t, settingsDefinition(released))
	current := settingsDefinition(apiextensionsv1.JSONSchemaProps{Type: "object", Properties: map[string]apiextensionsv1.JSONSchemaProps{
		"labels": {
			Type:       "object",
			Properties: map[string]apiextensionsv1.JSONSchemaProps{"retentionDays": defaultedRetention()},
			Default:    &apiextensionsv1.JSON{Raw: []byte(`{"retentionDays":30}`)},
		},
	}})

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{current})

	if err != nil || len(got) == 0 {
		t.Fatalf("problems = %v, err = %v", got, err)
	}
}

func TestAnOpenObjectReplacedByAStructWithADefaultedFieldIsStillABreakingChange(t *testing.T) {
	preserve := true
	released := apiextensionsv1.JSONSchemaProps{Type: "object", Properties: map[string]apiextensionsv1.JSONSchemaProps{
		"extra": {Type: "object", XPreserveUnknownFields: &preserve},
	}}
	root := releasedRoot(t, settingsDefinition(released))
	current := settingsDefinition(apiextensionsv1.JSONSchemaProps{Type: "object", Properties: map[string]apiextensionsv1.JSONSchemaProps{
		"extra": {
			Type:       "object",
			Properties: map[string]apiextensionsv1.JSONSchemaProps{"retentionDays": defaultedRetention()},
			Default:    &apiextensionsv1.JSON{Raw: []byte(`{"retentionDays":30}`)},
		},
	}})

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{current})

	if err != nil || len(got) == 0 {
		t.Fatalf("problems = %v, err = %v", got, err)
	}
}

func withWindow(format string) *apiextensionsv1.CustomResourceDefinition {
	def := backupDefinition("the backup")
	spec := def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]
	spec.Properties["window"] = apiextensionsv1.JSONSchemaProps{Type: "string", Format: format}
	def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"] = spec

	return def
}

func TestAddingTheDurationFormatToAReleasedStringFieldIsNotABreakingChange(t *testing.T) {
	root := releasedRoot(t, withWindow(""))

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{withWindow("duration")})

	if err != nil || len(got) != 0 {
		t.Fatalf("problems = %+v, err = %v", got, err)
	}
}
