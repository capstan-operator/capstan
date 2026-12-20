package scaffold

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestSettingsWritesAClusterScopedKindThatAllowsOneNameAndRegistersIt(t *testing.T) {
	root := project(t, emptyControllers)
	write(t, root, "api/v1/groupversion.go", groupVersion)
	settings, err := NewSettings(root, "PostgresSettings", "", "v1")
	if err != nil {
		t.Fatal(err)
	}

	changes, err := settings.GenerateSettings(root)
	if err != nil {
		t.Fatal(err)
	}
	written := paths(changes)

	if want := []string{"api/v1/postgressettings.go", "bootstrap/app.go"}; !slices.Equal(written, want) {
		t.Errorf("GenerateSettings() = %v, want %v", written, want)
	}
	if bootstrap := read(t, root, "bootstrap/app.go"); !strings.Contains(bootstrap, "operator.KindOf(v1.GroupVersion, &v1.PostgresSettings{})") {
		t.Errorf("bootstrap/app.go lacks the KindOf line:\n%s", bootstrap)
	}
	got := read(t, root, "api/v1/postgressettings.go")
	for _, want := range []string{
		"func (p *PostgresSettings) Scope() operator.Scope { return operator.ClusterScoped }",
		`func (p *PostgresSettings) Singleton() string { return "cluster" }`,
		"return operator.Copy(p)",
		"type PostgresSettingsSpec struct{}",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("postgressettings.go lacks %q:\n%s", want, got)
		}
	}
}

func TestSettingsWritesTheGroupVersionWhenGivenAGroupAndNoneExists(t *testing.T) {
	root := project(t, emptyControllers)
	settings, err := NewSettings(root, "CacheSettings", "db.acme.io", "v1")
	if err != nil {
		t.Fatal(err)
	}

	changes, err := settings.GenerateSettings(root)
	if err != nil {
		t.Fatal(err)
	}
	written := paths(changes)

	if !slices.Contains(written, "api/v1/groupversion.go") {
		t.Errorf("GenerateSettings() = %v, want it to contain %q", written, "api/v1/groupversion.go")
	}
}

func TestSettingsWithoutAGroupAndWithoutAGroupVersionAsksForTheGroup(t *testing.T) {
	_, err := NewSettings(t.TempDir(), "CacheSettings", "", "v1")

	if !errors.Is(err, ErrNoGroupVersion) {
		t.Errorf("NewSettings() error = %v, want ErrNoGroupVersion", err)
	}
}

func TestSettingsKindMustEndInSettingsAndNameWhatItConfigures(t *testing.T) {
	for _, kind := range []string{"Postgres", "Settings", "PostgresConfig"} {
		if _, err := NewSettings(t.TempDir(), kind, "db.acme.io", "v1"); err == nil || !strings.Contains(err.Error(), "must end in Settings") {
			t.Errorf("NewSettings(%q) error = %v, want it to contain %q", kind, err, "must end in Settings")
		}
	}
}

func TestSettingsRefusesAnExistingFileAndWritesNothing(t *testing.T) {
	root := project(t, emptyControllers)
	write(t, root, "api/v1/groupversion.go", groupVersion)
	write(t, root, "api/v1/cachesettings.go", "package v1\n")
	before := snapshot(t, root)
	settings, err := NewSettings(root, "CacheSettings", "", "v1")
	if err != nil {
		t.Fatal(err)
	}

	_, err = settings.GenerateSettings(root)

	if err == nil || !strings.Contains(err.Error(), "api/v1/cachesettings.go already exists") {
		t.Errorf("GenerateSettings() error = %v, want it to contain %q", err, "api/v1/cachesettings.go already exists")
	}
	if got := len(snapshot(t, root)); got != len(before) {
		t.Errorf("files after GenerateSettings() = %d, want %d", got, len(before))
	}
}

func TestResolveVersionTakesTheOnlyVersionOfTheProject(t *testing.T) {
	root := project(t, emptyControllers)
	write(t, root, "api/v1alpha1/groupversion.go", groupVersion)

	got, err := ResolveVersion(root, "")
	if err != nil {
		t.Fatal(err)
	}

	if got != "v1alpha1" {
		t.Errorf("ResolveVersion() = %q, want v1alpha1", got)
	}
}

func TestResolveVersionFallsBackToV1WithNoAPI(t *testing.T) {
	got, err := ResolveVersion(project(t, emptyControllers), "")
	if err != nil {
		t.Fatal(err)
	}

	if got != "v1" {
		t.Errorf("ResolveVersion() = %q, want v1", got)
	}
}

func TestResolveVersionWithSeveralVersionsListsThemAndAsksForTheFlag(t *testing.T) {
	root := project(t, emptyControllers)
	write(t, root, "api/v1alpha1/groupversion.go", groupVersion)
	write(t, root, "api/v1/groupversion.go", groupVersion)

	_, err := ResolveVersion(root, "")

	if err == nil || !strings.Contains(err.Error(), "v1alpha1, v1") || !strings.Contains(err.Error(), "--version") {
		t.Fatalf("err = %v", err)
	}
	if got, err := ResolveVersion(root, "v1"); err != nil || got != "v1" {
		t.Errorf("ResolveVersion(v1) = %q, %v", got, err)
	}
}

func TestSettingsUseTheOnlyVersionOfTheProject(t *testing.T) {
	root := project(t, emptyControllers)
	write(t, root, "api/v1alpha1/groupversion.go", groupVersion)

	settings, err := NewSettings(root, "PostgresSettings", "", "")
	if err != nil {
		t.Fatal(err)
	}
	changes, err := settings.GenerateSettings(root)
	if err != nil {
		t.Fatal(err)
	}
	written := paths(changes)

	if want := []string{"api/v1alpha1/postgressettings.go", "bootstrap/app.go"}; !slices.Equal(written, want) {
		t.Errorf("GenerateSettings() = %v, want %v", written, want)
	}
}

func TestSettingsTakesTheModuleFromGoMod(t *testing.T) {
	root := project(t, emptyControllers)
	write(t, root, "api/v1/groupversion.go", groupVersion)

	settings, err := NewSettings(root, "LimitsSettings", "", "v1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := settings.GenerateSettings(root); err != nil {
		t.Fatal(err)
	}

	if bootstrap := read(t, root, "bootstrap/app.go"); !strings.Contains(bootstrap, `"app/api/v1"`) {
		t.Errorf("bootstrap/app.go lacks the import of app/api/v1:\n%s", bootstrap)
	}
}
