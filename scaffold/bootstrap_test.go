package scaffold

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestAddKindMatchesTheGoldenFile(t *testing.T) {
	got, err := AddKind(fixture(t, "bootstrap-empty.go.txt"), "app", "v1", "Database")
	if err != nil {
		t.Fatal(err)
	}

	want := docBlocks(t)["bootstrap/app.go"]
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Errorf("AddKind() mismatch (-want +got):\n%s", diff)
	}
}

func TestAddKindKeepsTheKindsThatAreAlreadyListed(t *testing.T) {
	first, err := AddKind(fixture(t, "bootstrap-empty.go.txt"), "app", "v1", "Database")
	if err != nil {
		t.Fatal(err)
	}

	got, err := AddKind(first, "app", "v1", "Cache")
	if err != nil {
		t.Fatal(err)
	}

	database, cache := strings.Index(string(got), "&v1.Database{}"), strings.Index(string(got), "&v1.Cache{}")
	if database < 0 || cache < database {
		t.Errorf("AddKind() does not list Database then Cache:\n%s", got)
	}
	if strings.Count(string(got), `"app/api/v1"`) != 1 {
		t.Errorf("AddKind() imports api/v1 more than once:\n%s", got)
	}
}

func TestAddKindAddsTheResourcesFieldWhenThereIsNone(t *testing.T) {
	src := "package bootstrap\n\nimport \"github.com/capstan-operator/capstan\"\n\nfunc Options() operator.Options {\n\treturn operator.Options{\n\t\tName: \"app\",\n\t\tControllers: nil,\n\t}\n}\n"

	got, err := AddKind([]byte(src), "app", "v1", "Database")
	if err != nil {
		t.Fatal(err)
	}

	resources, controllers := strings.Index(string(got), "Resources: []operator.Kind{"), strings.Index(string(got), "Controllers:")
	if resources < 0 || controllers < resources || !strings.Contains(string(got), "operator.KindOf(v1.GroupVersion, &v1.Database{}),") {
		t.Errorf("AddKind() lacks a Resources field before Controllers:\n%s", got)
	}
}

func TestAddKindRefusesAKindThatIsAlreadyListed(t *testing.T) {
	first, err := AddKind(fixture(t, "bootstrap-empty.go.txt"), "app", "v1", "Database")
	if err != nil {
		t.Fatal(err)
	}

	_, err = AddKind(first, "app", "v1", "Database")

	if err == nil || !strings.Contains(err.Error(), "already lists v1.Database in Resources") {
		t.Errorf("AddKind() error = %v", err)
	}
}

func TestAddKindRefusesABootstrapWithoutOptions(t *testing.T) {
	_, err := AddKind([]byte("package bootstrap\n"), "app", "v1", "Database")

	if err == nil || !strings.Contains(err.Error(), "has no operator.Options value") {
		t.Errorf("AddKind() error = %v", err)
	}
}

func TestAddConversionCreatesTheConversionsFieldAfterResources(t *testing.T) {
	src, err := AddKind(fixture(t, "bootstrap-empty.go.txt"), "app", "v1", "Database")
	if err != nil {
		t.Fatal(err)
	}

	got, err := AddConversion(src, "app", "v1", "ToV2", "FromV2")
	if err != nil {
		t.Fatal(err)
	}

	resources, conversions, controllers := strings.Index(string(got), "Resources:"), strings.Index(string(got), "Conversions: []operator.Conversion{"), strings.Index(string(got), "Controllers:")
	if resources < 0 || conversions < resources || controllers < conversions || !strings.Contains(string(got), "operator.Converts(v1.ToV2, v1.FromV2),") {
		t.Errorf("AddConversion() does not put Conversions between Resources and Controllers:\n%s", got)
	}
}

func TestAddConversionKeepsTheConversionsThatAreAlreadyListed(t *testing.T) {
	first, err := AddConversion(fixture(t, "bootstrap-empty.go.txt"), "app", "v1", "ToV2", "FromV2")
	if err != nil {
		t.Fatal(err)
	}

	got, err := AddConversion(first, "app", "v2", "ToV3", "FromV3")
	if err != nil {
		t.Fatal(err)
	}

	if strings.Index(string(got), "v1.ToV2") > strings.Index(string(got), "v2.ToV3") || strings.Count(string(got), "Conversions:") != 1 {
		t.Errorf("AddConversion() does not list v1 then v2 in one field:\n%s", got)
	}
}

func TestAddConversionRefusesAConversionThatIsAlreadyListed(t *testing.T) {
	first, err := AddConversion(fixture(t, "bootstrap-empty.go.txt"), "app", "v1", "ToV2", "FromV2")
	if err != nil {
		t.Fatal(err)
	}

	_, err = AddConversion(first, "app", "v1", "ToV2", "FromV2")

	if err == nil || !strings.Contains(err.Error(), "already lists v1.ToV2 in Conversions") {
		t.Errorf("AddConversion() error = %v", err)
	}
}

func TestAddKindRefusesAnEmptyModuleInsteadOfWritingARootImport(t *testing.T) {
	_, err := AddKind(fixture(t, "bootstrap-empty.go.txt"), "", "v1", "Database")

	if err == nil || !strings.Contains(err.Error(), "module path is empty") {
		t.Errorf("AddKind() error = %v, want it to contain %q", err, "module path is empty")
	}
}

func TestAddKindRefusesAResourcesFieldThatIsNotAListLiteral(t *testing.T) {
	src := "package bootstrap\n\nimport \"github.com/capstan-operator/capstan\"\n\nfunc Options() operator.Options {\n\treturn operator.Options{\n\t\tName: \"app\",\n\t\tResources: kinds(),\n\t}\n}\n"

	_, err := AddKind([]byte(src), "app", "v1", "Database")

	if err == nil || !strings.Contains(err.Error(), "Resources to an expression that is not a list literal") {
		t.Errorf("AddKind() error = %v, want it to contain %q", err, "not a list literal")
	}
}

func TestAddConversionRefusesAConversionsFieldThatIsNil(t *testing.T) {
	src := "package bootstrap\n\nimport \"github.com/capstan-operator/capstan\"\n\nfunc Options() operator.Options {\n\treturn operator.Options{\n\t\tName: \"app\",\n\t\tConversions: nil,\n\t}\n}\n"

	_, err := AddConversion([]byte(src), "app", "v1", "DatabaseToV2", "DatabaseFromV2")

	if err == nil || !strings.Contains(err.Error(), "Conversions to an expression that is not a list literal") {
		t.Errorf("AddConversion() error = %v, want it to contain %q", err, "not a list literal")
	}
}
