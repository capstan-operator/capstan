package scaffold

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func database(t *testing.T) Resource {
	t.Helper()
	r, err := NewResource("Database", "db.acme.io", "v1", "db")
	if err != nil {
		t.Fatal(err)
	}
	r.Module = "app"

	return r
}

func TestNewResourceDerivesTheVersionAndLowercaseName(t *testing.T) {
	r := database(t)

	if r.Version != "v1" {
		t.Errorf("NewResource().Version = %q, want %q", r.Version, "v1")
	}
	if got := r.Lower(); got != "database" {
		t.Errorf("Lower() = %q, want %q", got, "database")
	}
}

func TestNewResourceRefusesBadInput(t *testing.T) {
	tests := map[string]struct{ kind, group, short, want string }{
		"lowercase kind":      {"database", "db.acme.io", "", "exported Go identifier"},
		"kind with a dash":    {"Data-base", "db.acme.io", "", "exported Go identifier"},
		"empty kind":          {"", "db.acme.io", "", "exported Go identifier"},
		"group without a dot": {"Database", "acme", "", "at least one dot"},
		"uppercase group":     {"Database", "DB.acme.io", "", "at least one dot"},
		"short with a dot":    {"Database", "db.acme.io", "d.b", "short name"},
		"short equals kind":   {"Database", "db.acme.io", "database", "equals the lowercase kind"},
		"keyword package":     {"Type", "db.acme.io", "", "Go keyword"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := NewResource(tt.kind, tt.group, "v1", tt.short)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("NewResource(%q, %q, v1, %q) error = %v, want it to contain %q", tt.kind, tt.group, tt.short, err, tt.want)
			}
		})
	}
}

func TestWordsAndArticleFollowTheKind(t *testing.T) {
	tests := map[string]struct{ words, article string }{
		"Database":     {"database", "a"},
		"BackupJob":    {"backup job", "a"},
		"Index":        {"index", "an"},
		"HTTPEndpoint": {"http endpoint", "a"},
	}

	for kind, want := range tests {
		t.Run(kind, func(t *testing.T) {
			r := Resource{Kind: kind}

			if got := r.Words(); got != want.words {
				t.Errorf("Resource{Kind: %q}.Words() = %q, want %q", kind, got, want.words)
			}
			if got := r.Article(); got != want.article {
				t.Errorf("Resource{Kind: %q}.Article() = %q, want %q", kind, got, want.article)
			}
		})
	}
}

func docBlocks(t *testing.T) map[string]string {
	t.Helper()
	doc, err := os.ReadFile("testdata/make-resource.md")
	if err != nil {
		t.Fatal(err)
	}

	blocks := map[string]string{}
	re := regexp.MustCompile("(?s)## ([\\w/.]+)\n\n(?:[^\\n`]*\n\n)?```go\n(.*?)```")
	for _, m := range re.FindAllStringSubmatch(string(doc), -1) {
		blocks[m[1]] = m[2]
	}

	return blocks
}

func TestRenderedFilesMatchTheDocByteForByte(t *testing.T) {
	blocks := docBlocks(t)
	files, err := database(t).render()
	if err != nil {
		t.Fatal(err)
	}

	for _, f := range files {
		want, ok := blocks[f.path]
		if !ok {
			t.Errorf("%s is not in docs/make-resource.md", f.path)
			continue
		}
		if diff := cmp.Diff(want, string(f.content)); diff != "" {
			t.Errorf("%s differs from docs/make-resource.md (-want +got):\n%s", f.path, diff)
		}
	}
	if len(files) != 6 {
		t.Errorf("render() = %d files, want 6", len(files))
	}
}

func TestRenderedFilesFollowTheKindAndTheModule(t *testing.T) {
	r, err := NewResource("BackupJob", "ops.acme.io", "v1", "")
	if err != nil {
		t.Fatal(err)
	}

	r.Module = "example.com/app"

	files, err := r.render()
	if err != nil {
		t.Fatal(err)
	}

	byPath := map[string]string{}
	for _, f := range files {
		byPath[f.path] = string(f.content)
	}
	api := byPath["api/v1/backupjob.go"]
	if strings.Contains(api, "ShortNames") {
		t.Errorf("api/v1/backupjob.go has ShortNames, want none:\n%s", api)
	}
	if want := "// BackupJob is a backup job managed by the operator."; !strings.Contains(api, want) {
		t.Errorf("api/v1/backupjob.go lacks %q:\n%s", want, api)
	}
	reconcile := byPath["controllers/backupjob/reconcile.go"]
	for _, want := range []string{`"example.com/app/api/v1"`, "package backupjob"} {
		if !strings.Contains(reconcile, want) {
			t.Errorf("reconcile.go lacks %q:\n%s", want, reconcile)
		}
	}
}

func project(t *testing.T, controllers string) string {
	t.Helper()
	root := t.TempDir()
	write(t, root, "go.mod", "module app\n")
	write(t, root, "controllers/controllers.go", controllers)
	write(t, root, "bootstrap/app.go", string(fixture(t, "bootstrap-empty.go.txt")))

	return root
}

func write(t *testing.T, root, path, content string) {
	t.Helper()
	full := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		out[p] = string(b)

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	return out
}

func TestGenerateRefusesAnExistingFileAndWritesNothing(t *testing.T) {
	root := project(t, emptyControllers)
	write(t, root, "tests/factory/database.go", "package factory\n")
	before := snapshot(t, root)

	_, err := database(t).Generate(root)

	if err == nil || !strings.Contains(err.Error(), "tests/factory/database.go already exists") {
		t.Errorf("Generate() error = %v, want it to contain %q", err, "tests/factory/database.go already exists")
	}
	after := snapshot(t, root)
	if len(after) != len(before) {
		t.Errorf("files after Generate() = %d, want %d", len(after), len(before))
	}
	for p, content := range before {
		if after[p] != content {
			t.Errorf("%s changed", p)
		}
	}
}

const emptyControllers = "package controllers\n\nimport \"github.com/capstan-operator/capstan\"\n\nfunc All(c *operator.Router, cfg *operator.Config) {}\n"

const groupVersion = "package v1\n\nvar GroupVersion = schema.GroupVersion{Group: \"db.acme.io\", Version: \"v1\"}\n"

func TestGenerateWritesNoGeneratedDeepcopyFile(t *testing.T) {
	root := project(t, emptyControllers)

	changes, err := database(t).Generate(root)
	if err != nil {
		t.Fatal(err)
	}
	written := paths(changes)

	for _, path := range written {
		if strings.Contains(path, "zz_generated") {
			t.Errorf("Generate() = %v, want no zz_generated file", written)
		}
	}
	got := read(t, root, "api/v1/database.go")
	if want := "return operator.Copy(d)"; !strings.Contains(got, want) {
		t.Errorf("database.go lacks %q:\n%s", want, got)
	}
}

func TestGenerateKeepsAGroupVersionWithTheSameGroup(t *testing.T) {
	root := project(t, emptyControllers)
	write(t, root, "api/v1/groupversion.go", groupVersion)

	changes, err := database(t).Generate(root)
	if err != nil {
		t.Fatal(err)
	}
	written := paths(changes)

	if got := read(t, root, "api/v1/groupversion.go"); got != groupVersion {
		t.Errorf("groupversion.go = %q, want %q", got, groupVersion)
	}
	if slices.Contains(written, "api/v1/groupversion.go") {
		t.Errorf("Generate() = %v, want no groupversion.go", written)
	}
	if _, err := os.Stat(filepath.Join(root, "api/v1/database.go")); err != nil {
		t.Errorf("database.go was not written: %v", err)
	}
}

func TestGenerateRefusesAGroupVersionWithAnotherGroupAndWritesNothing(t *testing.T) {
	root := project(t, emptyControllers)
	write(t, root, "api/v1/groupversion.go", groupVersion)
	before := snapshot(t, root)

	r := database(t)
	r.Group = "other.acme.io"
	_, err := r.Generate(root)

	for _, want := range []string{"api/v1/groupversion.go", "db.acme.io", "other.acme.io"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Generate() error = %v, want it to contain %q", err, want)
		}
	}
	if got := len(snapshot(t, root)); got != len(before) {
		t.Errorf("files after Generate() = %d, want %d", got, len(before))
	}
}

func TestGenerateRefusesAGroupVersionThatDeclaresNoGroup(t *testing.T) {
	root := project(t, emptyControllers)
	write(t, root, "api/v1/groupversion.go", "package v1\n")

	_, err := database(t).Generate(root)

	if err == nil || !strings.Contains(err.Error(), "declares no group") {
		t.Errorf("Generate() error = %v, want it to contain %q", err, "declares no group")
	}
}

func TestTwoResourcesShareOneProject(t *testing.T) {
	root := project(t, emptyControllers)
	write(t, root, "api/v1/groupversion.go", groupVersion)
	if _, err := database(t).Generate(root); err != nil {
		t.Fatal(err)
	}
	cache, err := NewResource("Cache", "db.acme.io", "v1", "")
	if err != nil {
		t.Fatal(err)
	}
	cache.Module = "app"

	if _, err := cache.Generate(root); err != nil {
		t.Fatal(err)
	}

	got := read(t, root, "controllers/controllers.go")
	for _, want := range []string{"database.Reconcile", "cache.Reconcile", `"app/controllers/cache"`, `"app/controllers/database"`} {
		if !strings.Contains(got, want) {
			t.Errorf("controllers.go misses %q:\n%s", want, got)
		}
	}
}

func TestGenerateWritesNothingWhenControllersHasNoAllFunction(t *testing.T) {
	root := project(t, "package controllers\n")

	_, err := database(t).Generate(root)

	if err == nil || !strings.Contains(err.Error(), "has no All function") {
		t.Errorf("Generate() error = %v, want it to contain %q", err, "has no All function")
	}
	if _, statErr := os.Stat(filepath.Join(root, "api")); statErr == nil {
		t.Error("api/ was written, want nothing written")
	}
}

func TestModulePathReadsGoMod(t *testing.T) {
	root := project(t, "")

	got, err := ModulePath(root)

	if err != nil || got != "app" {
		t.Errorf("ModulePath(root) = %q, %v, want %q, nil", got, err, "app")
	}
	if _, err := ModulePath(t.TempDir()); err == nil {
		t.Error("ModulePath(empty dir) error = nil, want an error without go.mod")
	}
}

func TestNewResourceWithVersionValidatesAndGeneratesIntoVersionedDir(t *testing.T) {
	for _, bad := range []string{"", "v0", "1", "v1alpha0", "v1gamma1", "V1"} {
		if _, err := NewResource("Bucket", "s3.acme.io", bad, ""); err == nil {
			t.Errorf("NewResource(version %q) error = nil, want an error", bad)
		}
	}

	root := project(t, emptyControllers)
	r, err := NewResource("Bucket", "s3.acme.io", "v1alpha1", "bkt")
	if err != nil {
		t.Fatal(err)
	}
	r.Module = "app"

	changes, err := r.Generate(root)
	if err != nil {
		t.Fatal(err)
	}
	written := paths(changes)

	for _, want := range []string{
		"api/v1alpha1/groupversion.go",
		"api/v1alpha1/bucket.go",
		"controllers/bucket/reconcile.go",
	} {
		if !slices.Contains(written, want) {
			t.Errorf("Generate() = %v, want it to contain %s", written, want)
		}
	}

	for path, wants := range map[string][]string{
		"api/v1alpha1/groupversion.go":    {"package v1alpha1", `Version: "v1alpha1"`},
		"controllers/bucket/reconcile.go": {`v1alpha1 "app/api/v1alpha1"`, "*v1alpha1.Bucket"},
		"tests/factory/bucket.go":         {`import v1alpha1 "app/api/v1alpha1"`},
	} {
		got := read(t, root, path)
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%s lacks %q:\n%s", path, want, got)
			}
		}
	}
}

func TestTestVarNeverEqualsTheImportedPackage(t *testing.T) {
	for kind, want := range map[string]string{"Database": "subject", "Subject": "item", "Item": "subject"} {
		r := Resource{Kind: kind, Version: "v1"}

		if got := r.TestVar(); got != want {
			t.Errorf("Resource{Kind: %q}.TestVar() = %q, want %q", kind, got, want)
		}
	}
}

func TestVarNeverEqualsAGeneratedName(t *testing.T) {
	tests := map[string]string{
		"Database":  "database",
		"BackupJob": "backupJob",
		"Subject":   "subject",
		"Outcome":   "subject",
		"Ready":     "subject",
		"New":       "subject",
		"X":         "subject",
	}

	for kind, want := range tests {
		r := Resource{Kind: kind, Version: "v1"}

		if got := r.Var(); got != want {
			t.Errorf("Resource{Kind: %q}.Var() = %q, want %q", kind, got, want)
		}
	}
}

func TestNewResourceRefusesAKindWhosePackageNameIsAlreadyImported(t *testing.T) {
	for _, kind := range []string{"Operator", "Operatortest", "Factory", "V1"} {
		_, err := NewResource(kind, "db.acme.io", "v1", "")

		if err == nil || !strings.Contains(err.Error(), "already import") {
			t.Errorf("NewResource(%q) error = %v, want it to contain %q", kind, err, "already import")
		}
	}
}

func TestWithFieldNamesTheSpecFieldInTheGoAndJSONForms(t *testing.T) {
	r, err := database(t).WithField("greetName")
	if err != nil {
		t.Fatal(err)
	}

	files, err := r.render()
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]string{}
	for _, f := range files {
		byPath[f.path] = string(f.content)
	}
	for path, wants := range map[string][]string{
		"api/v1/database.go":                     {"GreetName string `json:\"greetName\"`", "schema.Field(&s.GreetName,", `JSONPath: ".status.message"`},
		"controllers/database/reconcile.go":      {"database.Status.Message = database.Spec.GreetName"},
		"tests/factory/database.go":              {`DatabaseSpec{GreetName: "world"}`},
		"controllers/database/reconcile_test.go": {"o.Spec.GreetName = "},
	} {
		for _, want := range wants {
			if !strings.Contains(byPath[path], want) {
				t.Errorf("%s lacks %q:\n%s", path, want, byPath[path])
			}
		}
	}
}

func TestWithFieldKeepsMessageWhenNoneIsGiven(t *testing.T) {
	r, err := database(t).WithField("")
	if err != nil {
		t.Fatal(err)
	}

	if r.FieldJSON() != "message" || r.FieldName() != "Message" {
		t.Errorf("FieldJSON() = %q, FieldName() = %q, want message and Message", r.FieldJSON(), r.FieldName())
	}
}

func TestWithFieldRefusesNamesThatAreNotLowerCamelGoIdentifiers(t *testing.T) {
	for name, want := range map[string]string{
		"Greet":    "lowercase letter",
		"my-field": "lowercase letter",
		"1st":      "lowercase letter",
		"greet.x":  "lowercase letter",
		"type":     "Go keyword",
		"range":    "Go keyword",
		"rules":    "Rules method",
	} {
		_, err := database(t).WithField(name)

		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("WithField(%q) error = %v, want it to contain %q", name, err, want)
		}
	}
}

func paths(changes []Change) []string {
	out := make([]string, len(changes))
	for i, change := range changes {
		out[i] = change.Path
	}

	return out
}

func TestGenerateReportsOnlyTheControllersAndBootstrapFilesAsUpdated(t *testing.T) {
	root := project(t, emptyControllers)

	changes, err := database(t).Generate(root)
	if err != nil {
		t.Fatal(err)
	}

	var updated []string
	for _, change := range changes {
		if change.Updated {
			updated = append(updated, change.Path)
		}
	}
	if want := []string{"controllers/controllers.go", "bootstrap/app.go"}; !slices.Equal(updated, want) {
		t.Errorf("updated files = %v, want %v", updated, want)
	}
}

func TestNewResourceRefusesKindNamesThatCollideWithGeneratedImportsAndParameters(t *testing.T) {
	for _, kind := range []string{"Testing", "C", "Cfg"} {
		if _, err := NewResource(kind, "db.acme.io", "v1", ""); err == nil || !strings.Contains(err.Error(), "already import") {
			t.Errorf("NewResource(%q) error = %v, want it to contain %q", kind, err, "already import")
		}
	}
}

func TestGenerateRestoresTheControllersWhenTheBootstrapCannotBeWritten(t *testing.T) {
	root := project(t, emptyControllers)
	bootstrap := filepath.Join(root, bootstrapFile)
	if err := os.Chmod(bootstrap, 0o444); err != nil {
		t.Fatal(err)
	}
	if os.WriteFile(bootstrap, nil, 0o644) == nil {
		t.Skip("the file system ignores read-only files")
	}
	before := snapshot(t, root)

	if _, err := database(t).Generate(root); err == nil {
		t.Fatal("Generate() error = nil, want the bootstrap write error")
	}

	if diff := cmp.Diff(before, snapshot(t, root)); diff != "" {
		t.Errorf("Generate() left files behind (-before +after):\n%s", diff)
	}
}

func TestCommitRestoresEveryRewrittenFileWhenALaterWriteFails(t *testing.T) {
	root := project(t, emptyControllers)
	controllers := filepath.Join(root, controllersFile)
	if err := os.Chmod(controllers, 0o444); err != nil {
		t.Fatal(err)
	}
	if os.WriteFile(controllers, nil, 0o644) == nil {
		t.Skip("the file system ignores read-only files")
	}
	before := snapshot(t, root)
	files := []file{{path: "api/v1/new.go", content: []byte("package v1\n")}}
	rewrites := []file{{path: bootstrapFile, content: []byte("package bootstrap\n")}, {path: controllersFile, content: []byte("package controllers\n")}}

	if _, err := commit(root, files, rewrites); err == nil {
		t.Fatal("commit() error = nil, want the controllers write error")
	}

	if diff := cmp.Diff(before, snapshot(t, root)); diff != "" {
		t.Errorf("commit() left files behind (-before +after):\n%s", diff)
	}
}

func TestGenerateRefusesAResourceWithoutAModule(t *testing.T) {
	root := project(t, emptyControllers)
	r := database(t)
	r.Module = ""
	before := snapshot(t, root)

	_, err := r.Generate(root)

	if err == nil || !strings.Contains(err.Error(), "no module path") {
		t.Errorf("Generate() error = %v, want it to contain %q", err, "no module path")
	}
	if diff := cmp.Diff(before, snapshot(t, root)); diff != "" {
		t.Errorf("Generate() wrote files (-before +after):\n%s", diff)
	}
}
