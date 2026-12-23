package operator

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	"github.com/capstan-operator/capstan/internal/diag"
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

func sizeWith(edit func(*apiextensionsv1.JSONSchemaProps)) *apiextensionsv1.CustomResourceDefinition {
	def := backupDefinition("the backup")
	spec := def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]
	size := spec.Properties["size"]
	edit(&size)
	spec.Properties["size"] = size
	def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"] = spec

	return def
}

func positive(message string) func(*apiextensionsv1.JSONSchemaProps) {
	return func(p *apiextensionsv1.JSONSchemaProps) {
		p.XValidations = apiextensionsv1.ValidationRules{{Rule: "self > 0", Message: message}}
	}
}

func immutableSize() func(*apiextensionsv1.JSONSchemaProps) {
	return func(p *apiextensionsv1.JSONSchemaProps) {
		p.XValidations = apiextensionsv1.ValidationRules{{Rule: "self == oldSelf", Message: "size is immutable"}}
	}
}

func TestEachStructuralChangeCrdifyHasNoCheckForIsABreakingChange(t *testing.T) {
	preserve := true
	cases := map[string]struct {
		released, current func(*apiextensionsv1.JSONSchemaProps)
		breaking          bool
	}{
		"adding a CEL rule": {func(*apiextensionsv1.JSONSchemaProps) {}, immutableSize(), true},
		"changing a CEL rule": {immutableSize(), func(p *apiextensionsv1.JSONSchemaProps) {
			p.XValidations = apiextensionsv1.ValidationRules{{Rule: "self > 0"}}
		}, true},
		"rewording a CEL message":            {positive("a"), positive("b"), false},
		"removing a CEL rule":                {immutableSize(), func(*apiextensionsv1.JSONSchemaProps) {}, false},
		"changing the format":                {func(p *apiextensionsv1.JSONSchemaProps) { p.Format = "int64" }, func(p *apiextensionsv1.JSONSchemaProps) { p.Format = "int32" }, true},
		"turning on preserve unknown fields": {func(*apiextensionsv1.JSONSchemaProps) {}, func(p *apiextensionsv1.JSONSchemaProps) { p.XPreserveUnknownFields = &preserve }, true},
		"turning on int or string":           {func(*apiextensionsv1.JSONSchemaProps) {}, func(p *apiextensionsv1.JSONSchemaProps) { p.XIntOrString = true }, true},
		"changing the list map keys":         {func(p *apiextensionsv1.JSONSchemaProps) { p.XListMapKeys = []string{"a"} }, func(p *apiextensionsv1.JSONSchemaProps) { p.XListMapKeys = []string{"b"} }, true},
		"a change no check covers":           {func(*apiextensionsv1.JSONSchemaProps) {}, func(p *apiextensionsv1.JSONSchemaProps) { p.MultipleOf = new(2.0) }, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			root := releasedRoot(t, sizeWith(c.released))

			got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{sizeWith(c.current)})

			if err != nil || (len(got) > 0) != c.breaking {
				t.Fatalf("breaking = %v, problems = %v, err = %v", c.breaking, got, err)
			}
		})
	}
}

func TestAVersionRemovedFromTheResourcesIsStillCheckedAgainstItsSchemaFile(t *testing.T) {
	root := releasedRoot(t, backupDefinition("the backup"))
	other := backupDefinition("the backup")
	other.Name = "restores.example.com"
	other.Spec.Names = apiextensionsv1.CustomResourceDefinitionNames{Kind: "Restore", Plural: "restores", Singular: "restore", ListKind: "RestoreList"}
	other.Spec.Versions[0].Name = "v2"

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{other})

	if err != nil || len(got) != 1 || got[0].version != "v1" {
		t.Fatalf("problems = %+v, err = %v", got, err)
	}
}

func TestAReleasedSchemaWithAFieldLevelImmutableOnAnOptionalFieldBuildsWithoutABreakingChangeReport(t *testing.T) {
	root := releasedRoot(t, sizeWith(immutableSize()))
	current := backupDefinition("the backup")
	spec := current.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]
	spec.XValidations = apiextensionsv1.ValidationRules{{
		Rule:    "has(self.size) == has(oldSelf.size) && (!has(self.size) || self.size == oldSelf.size)",
		Message: "size is immutable",
	}}
	current.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"] = spec

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{current})

	if err != nil || len(got) != 0 {
		t.Fatalf("problems = %v, err = %v", got, err)
	}
}

func TestAnImmutableRuleAddedToAnOptionalFieldAfterReleaseIsStillABreakingChange(t *testing.T) {
	root := releasedRoot(t, backupDefinition("the backup"))
	current := backupDefinition("the backup")
	spec := current.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]
	spec.XValidations = apiextensionsv1.ValidationRules{{Rule: "has(self.size) == has(oldSelf.size) && (!has(self.size) || self.size == oldSelf.size)"}}
	current.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"] = spec

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{current})

	if err != nil || len(got) != 1 {
		t.Fatalf("problems = %v, err = %v", got, err)
	}
}

func TestABreakingChangePointsAtTheRemovedPropertyInTheSchemaFile(t *testing.T) {
	root := releasedRoot(t, backupDefinition("the backup"))
	current := backupDefinition("the backup")
	delete(current.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties, "size")
	problems, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{current})
	if err != nil || len(problems) != 1 {
		t.Fatalf("problems = %v, err = %v", problems, err)
	}

	var d *diag.Diagnostic
	if !errors.As(breakingChangesError(root, problems), &d) {
		t.Fatal("want a diagnostic")
	}

	if d.Snippet == nil || strings.TrimSpace(d.Snippet.Text) != `"size": {` || !strings.HasSuffix(d.Location, "schema.json:"+strconv.Itoa(d.Snippet.Line)) {
		t.Fatalf("location = %q, snippet = %+v", d.Location, d.Snippet)
	}
}

func TestAnUnchangedValidationRuleWithAReasonAndOptionalOldSelfIsNotAddedOrChanged(t *testing.T) {
	rules := func() apiextensionsv1.ValidationRules {
		reason, optional := apiextensionsv1.FieldValueForbidden, true

		return apiextensionsv1.ValidationRules{{Rule: "self.size > 0", Reason: &reason, OptionalOldSelf: &optional}}
	}

	if err := validationsAdded(rules(), rules()); err != nil {
		t.Fatal(err)
	}
}

func releasedStruct(properties map[string]apiextensionsv1.JSONSchemaProps, def string) apiextensionsv1.JSONSchemaProps {
	spec := apiextensionsv1.JSONSchemaProps{Type: "object", Properties: properties}
	if def != "" {
		spec.Default = &apiextensionsv1.JSON{Raw: []byte(def)}
	}

	return spec
}

func TestDefaultedFieldAddedToAReleasedStructWithFieldsIsNotABreakingChange(t *testing.T) {
	note := apiextensionsv1.JSONSchemaProps{Type: "string"}
	root := releasedRoot(t, settingsDefinition(releasedStruct(map[string]apiextensionsv1.JSONSchemaProps{"note": note}, "")))
	current := settingsDefinition(releasedStruct(map[string]apiextensionsv1.JSONSchemaProps{
		"note":     note,
		"maxCount": {Type: "integer", Default: &apiextensionsv1.JSON{Raw: []byte("5")}},
	}, `{"maxCount":5}`))

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{current})

	if err != nil || len(got) != 0 {
		t.Fatalf("problems = %v, err = %v", got, err)
	}
}

func TestDefaultedFieldAddedBesideAReleasedDefaultedFieldIsNotABreakingChange(t *testing.T) {
	root := releasedRoot(t, settingsDefinition(releasedStruct(map[string]apiextensionsv1.JSONSchemaProps{"retentionDays": defaultedRetention()}, `{"retentionDays":30}`)))
	current := settingsDefinition(releasedStruct(map[string]apiextensionsv1.JSONSchemaProps{
		"retentionDays": defaultedRetention(),
		"maxCount":      {Type: "integer", Default: &apiextensionsv1.JSON{Raw: []byte("5")}},
	}, `{"maxCount":5,"retentionDays":30}`))

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{current})

	if err != nil || len(got) != 0 {
		t.Fatalf("problems = %v, err = %v", got, err)
	}
}

func TestAChangedDefaultOfAnExistingFieldInAReleasedStructIsStillABreakingChange(t *testing.T) {
	root := releasedRoot(t, settingsDefinition(releasedStruct(map[string]apiextensionsv1.JSONSchemaProps{"retentionDays": defaultedRetention()}, `{"retentionDays":30}`)))
	changed := apiextensionsv1.JSONSchemaProps{Type: "integer", Default: &apiextensionsv1.JSON{Raw: []byte("60")}}
	current := settingsDefinition(releasedStruct(map[string]apiextensionsv1.JSONSchemaProps{"retentionDays": changed}, `{"retentionDays":60}`))

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{current})

	if err != nil || len(got) == 0 {
		t.Fatalf("problems = %v, err = %v", got, err)
	}
}

func TestDefaultedFieldAddedTwoLevelsDeepInAReleasedStructIsNotABreakingChange(t *testing.T) {
	size := apiextensionsv1.JSONSchemaProps{Type: "integer", Default: &apiextensionsv1.JSON{Raw: []byte("10")}}
	tier := apiextensionsv1.JSONSchemaProps{Type: "string", Default: &apiextensionsv1.JSON{Raw: []byte(`"gold"`)}}
	released := releasedStruct(map[string]apiextensionsv1.JSONSchemaProps{
		"disk": releasedStruct(map[string]apiextensionsv1.JSONSchemaProps{"size": size}, `{"size":10}`),
	}, `{"disk":{"size":10}}`)
	root := releasedRoot(t, settingsDefinition(released))
	grown := releasedStruct(map[string]apiextensionsv1.JSONSchemaProps{
		"disk": releasedStruct(map[string]apiextensionsv1.JSONSchemaProps{"size": size, "tier": tier}, `{"size":10,"tier":"gold"}`),
	}, `{"disk":{"size":10,"tier":"gold"}}`)
	current := settingsDefinition(grown)

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{current})

	if err != nil || len(got) != 0 {
		t.Fatalf("problems = %v, err = %v", got, err)
	}
}

func TestAReleasedIntegerDefaultAboveTwoToThe53IsNotAChange(t *testing.T) {
	big := apiextensionsv1.JSONSchemaProps{Type: "integer", Default: &apiextensionsv1.JSON{Raw: []byte("9007199254740993")}}
	spec := apiextensionsv1.JSONSchemaProps{Type: "object", Properties: map[string]apiextensionsv1.JSONSchemaProps{"retentionDays": big}}
	root := releasedRoot(t, settingsDefinition(spec))

	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{settingsDefinition(spec)})

	if err != nil || len(got) != 0 {
		t.Fatalf("problems = %v, err = %v", got, err)
	}
}
