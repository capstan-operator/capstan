package scaffold

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func projectWithADatabase(t *testing.T) string {
	t.Helper()
	root := project(t, emptyControllers)
	if _, err := database(t).Generate(root); err != nil {
		t.Fatal(err)
	}

	return root
}

func read(t *testing.T, root, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func newVersion(t *testing.T, root, to, kind string) Evolution {
	t.Helper()
	evolution, err := NewVersion(root, to, kind)
	if err != nil {
		t.Fatal(err)
	}

	return evolution
}

func TestMakeVersionCopiesTheKindIntoTheNewVersionAndWritesTheConversionFiles(t *testing.T) {
	root := projectWithADatabase(t)
	evolution, err := NewVersion(root, "v2", "Database")
	if err != nil {
		t.Fatal(err)
	}

	changes, err := evolution.Generate(root)
	if err != nil {
		t.Fatal(err)
	}
	written := paths(changes)

	for _, want := range []string{"api/v2/database.go", "api/v2/groupversion.go", "api/v1/database_conversion.go", "api/v1/database_conversion_test.go", "bootstrap/app.go"} {
		if !strings.Contains(strings.Join(written, " "), want) {
			t.Errorf("Generate() = %v, want it to contain %s", written, want)
		}
	}
	if got := read(t, root, "api/v2/database.go"); !strings.HasPrefix(got, "package v2\n") || !strings.Contains(got, "type Database struct") {
		t.Errorf("api/v2/database.go lacks the package v2 clause or the Database type:\n%s", got)
	}
	if got := read(t, root, "api/v2/groupversion.go"); !strings.Contains(got, `Version: "v2"`) || !strings.Contains(got, `Group: "db.acme.io"`) {
		t.Errorf("api/v2/groupversion.go lacks the v2 version or the db.acme.io group:\n%s", got)
	}
	conversion := read(t, root, "api/v1/database_conversion.go")
	for _, want := range []string{`v2 "app/api/v2"`, "func DatabaseToV2(in *Database, out *v2.Database) {}", "func DatabaseFromV2(in *v2.Database, out *Database) {}"} {
		if !strings.Contains(conversion, want) {
			t.Errorf("api/v1/database_conversion.go lacks %q:\n%s", want, conversion)
		}
	}
	if got := read(t, root, "api/v1/database_conversion_test.go"); !strings.Contains(got, "operatortest.AssertRoundTrip[v2.Database](t, bootstrap.Options(), factory.Database())") {
		t.Errorf("api/v1/database_conversion_test.go lacks the round trip assertion:\n%s", got)
	}
}

func TestMakeVersionAddsConvertsToTheConversionsOfBootstrapAndWritesNoInit(t *testing.T) {
	root := projectWithADatabase(t)
	evolution := newVersion(t, root, "v2", "Database")

	changes, err := evolution.Generate(root)
	if err != nil {
		t.Fatal(err)
	}

	got := read(t, root, "bootstrap/app.go")
	if !strings.Contains(got, "Conversions: []operator.Conversion{\n\t\t\toperator.Converts(v1.DatabaseToV2, v1.DatabaseFromV2),\n\t\t},") {
		t.Errorf("bootstrap/app.go lacks the Conversions line:\n%s", got)
	}
	if strings.Contains(read(t, root, "api/v1/database.go"), "func init()") || slices.Contains(paths(changes), "api/v1/database.go") {
		t.Error("make:version edited the kind file of the old version, want it untouched")
	}
}

func TestMakeVersionAddsTheNewVersionToTheResourcesOfBootstrap(t *testing.T) {
	root := projectWithADatabase(t)
	evolution := newVersion(t, root, "v2", "Database")

	if _, err := evolution.Generate(root); err != nil {
		t.Fatal(err)
	}

	got := read(t, root, "bootstrap/app.go")
	v1, v2 := strings.Index(got, "operator.KindOf(v1.GroupVersion, &v1.Database{})"), strings.Index(got, "operator.KindOf(v2.GroupVersion, &v2.Database{})")
	if v1 < 0 || v2 < v1 || !strings.Contains(got, `"app/api/v2"`) {
		t.Errorf("bootstrap/app.go does not list v1 then v2:\n%s", got)
	}
}

func TestMakeVersionLeavesTheControllerAlone(t *testing.T) {
	root := projectWithADatabase(t)
	before := read(t, root, "controllers/database/reconcile.go") + read(t, root, "controllers/controllers.go")
	evolution := newVersion(t, root, "v2", "Database")

	if _, err := evolution.Generate(root); err != nil {
		t.Fatal(err)
	}

	if after := read(t, root, "controllers/database/reconcile.go") + read(t, root, "controllers/controllers.go"); after != before {
		t.Error("the controller changed, want it unchanged")
	}
}

func TestMakeVersionRefusesAVersionThatIsNotNewerThanTheNewestOne(t *testing.T) {
	root := projectWithADatabase(t)

	_, err := NewVersion(root, "v1", "Database")

	if err == nil || !strings.Contains(err.Error(), "must be newer than v1") {
		t.Errorf("NewVersion(v1) error = %v, want it to contain %q", err, "must be newer than v1")
	}
}

func TestMakeVersionRefusesAnUnknownKind(t *testing.T) {
	root := projectWithADatabase(t)

	_, err := NewVersion(root, "v2", "Cache")

	if err == nil || !strings.Contains(err.Error(), "Cache is not a kind of this operator") {
		t.Errorf("NewVersion(Cache) error = %v, want it to contain %q", err, "Cache is not a kind of this operator")
	}
}

func TestMakeVersionRefusesAnExistingFileAndWritesNothing(t *testing.T) {
	root := projectWithADatabase(t)
	write(t, root, "api/v1/database_conversion.go", "package v1\n")
	before := snapshot(t, root)
	evolution := newVersion(t, root, "v2", "Database")

	_, err := evolution.Generate(root)

	if err == nil || !strings.Contains(err.Error(), "api/v1/database_conversion.go already exists") {
		t.Errorf("Generate() error = %v, want it to contain %q", err, "api/v1/database_conversion.go already exists")
	}
	if got := len(snapshot(t, root)); got != len(before) {
		t.Errorf("files after Generate() = %d, want %d", got, len(before))
	}
}

func TestMakeVersionChainsAfterTheNewestVersion(t *testing.T) {
	root := projectWithADatabase(t)
	first := newVersion(t, root, "v2", "Database")
	if _, err := first.Generate(root); err != nil {
		t.Fatal(err)
	}

	second, err := NewVersion(root, "v3", "Database")
	if err != nil {
		t.Fatal(err)
	}

	if second.From != "v2" {
		t.Errorf("NewVersion(v3).From = %q, want %q", second.From, "v2")
	}
}

func TestMakeVersionForASecondKindOfTheSameVersionWritesItsOwnConversionFiles(t *testing.T) {
	root := projectWithADatabase(t)
	cache, err := NewResource("Cache", "db.acme.io", "v1", "")
	if err != nil {
		t.Fatal(err)
	}
	cache.Module = "app"
	if _, err := cache.Generate(root); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"Database", "Cache"} {
		if _, err := newVersion(t, root, "v2", kind).Generate(root); err != nil {
			t.Fatalf("Generate(%s): %v", kind, err)
		}
	}

	if got := read(t, root, "api/v1/cache_conversion.go"); !strings.Contains(got, "func CacheToV2(in *Cache, out *v2.Cache) {}") {
		t.Errorf("api/v1/cache_conversion.go lacks CacheToV2:\n%s", got)
	}
	if got := read(t, root, "bootstrap/app.go"); !strings.Contains(got, "operator.Converts(v1.CacheToV2, v1.CacheFromV2)") || !strings.Contains(got, "operator.Converts(v1.DatabaseToV2, v1.DatabaseFromV2)") {
		t.Errorf("bootstrap/app.go lacks the conversions of both kinds:\n%s", got)
	}
}

func TestRenamePackageChangesOnlyThePackageClause(t *testing.T) {
	src := "// Package v1 holds the kinds.\npackage v1 // trailing\n\nconst text = `\npackage v1\n`\n\n/*\npackage v1\n*/\n"

	got, err := renamePackage([]byte(src), "v2")
	if err != nil {
		t.Fatal(err)
	}

	want := strings.Replace(src, "package v1 //", "package v2 //", 1)
	if string(got) != want {
		t.Errorf("renamePackage() =\n%s\nwant\n%s", got, want)
	}
}
