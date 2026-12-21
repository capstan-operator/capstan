// Package scaffold renders the make:resource, make:settings and make:version files and registers the controller.
package scaffold

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"text/template"

	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/stubs"
)

const controllersFile = "controllers/controllers.go"

type stub struct {
	template string
	path     func(Resource) string
}

type file struct {
	path    string
	content []byte
}

var stubFiles = []stub{
	{"groupversion.go.tmpl", func(r Resource) string { return r.apiDir() + "/groupversion.go" }},
	{"resource.go.tmpl", func(r Resource) string { return r.apiDir() + "/" + r.Lower() + ".go" }},
	{"reconcile.go.tmpl", func(r Resource) string { return "controllers/" + r.Lower() + "/reconcile.go" }},
	{"reconcile_test.go.tmpl", func(r Resource) string { return "controllers/" + r.Lower() + "/reconcile_test.go" }},
	{"factory.go.tmpl", func(r Resource) string { return "tests/factory/" + r.Lower() + ".go" }},
	{"feature_test.go.tmpl", func(r Resource) string { return "tests/feature/" + r.Lower() + "_test.go" }},
}

func (r Resource) apiDir() string {
	return "api/" + cmp.Or(r.Version, defaultVersion)
}

// Change is a file that a generator wrote, relative to the root. Updated is
// true when the file existed and the generator edited it.
type Change struct {
	Path    string
	Updated bool
}

func created(paths []string) []Change {
	changes := make([]Change, len(paths))
	for i, path := range paths {
		changes[i] = Change{Path: path}
	}

	return changes
}

// Generate writes the resource files under root and registers the controller.
// It returns the files it wrote, relative to root.
func (r Resource) Generate(root string) ([]Change, error) {
	if err := r.requireModule(); err != nil {
		return nil, err
	}
	files, err := r.render()
	if err != nil {
		return nil, err
	}
	if files, err = r.keepGroupVersion(root, files); err != nil {
		return nil, err
	}
	if err := refuseExisting(root, files); err != nil {
		return nil, err
	}
	controllers, err := r.register(root)
	if err != nil {
		return nil, err
	}
	bootstrap, err := r.registerKind(root)
	if err != nil {
		return nil, err
	}

	return commit(root, files, []file{{controllersFile, controllers}, {bootstrapFile, bootstrap}})
}

func (r Resource) requireModule() error {
	if r.Module == "" {
		return refuse("the resource has no module path, so the generated imports would be wrong", "set Resource.Module from the go.mod of the project")
	}

	return nil
}

var groupDeclaration = regexp.MustCompile(`Group:\s*"([^"]*)"`)

func (r Resource) keepGroupVersion(root string, files []file) ([]file, error) {
	path := r.apiDir() + "/groupversion.go"
	src, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		return files, nil
	}

	m := groupDeclaration.FindSubmatch(src)
	if m == nil {
		return nil, refuse(fmt.Sprintf("%s declares no group, cannot tell whether it matches %s", path, r.Group), "declare the group in "+path+", or pass --group")
	}
	if string(m[1]) != r.Group {
		return nil, refuse(fmt.Sprintf("%s declares group %s, but this resource uses group %s", path, m[1], r.Group), "pass --group="+string(m[1])+", or leave --group out to use it")
	}

	return slices.DeleteFunc(files, func(f file) bool { return f.path == path }), nil
}

func (r Resource) register(root string) ([]byte, error) {
	src, err := os.ReadFile(filepath.Join(root, controllersFile))
	if err != nil {
		return nil, &diag.Diagnostic{Message: "cannot read " + controllersFile, Cause: err, Helps: []string{"run the command from the root of your operator"}}
	}

	return AddController(src, r)
}

func (r Resource) render() ([]file, error) { return r.renderStubs(stubFiles) }

func (r Resource) renderStubs(list []stub) ([]file, error) {
	out := make([]file, 0, len(list))
	for _, s := range list {
		src, err := stubs.FS.ReadFile(s.template)
		if err != nil {
			return nil, err
		}
		tmpl, err := template.New(s.template).Delims("[[", "]]").Option("missingkey=error").Parse(string(src))
		if err != nil {
			return nil, err
		}

		var buf bytes.Buffer
		if err := tmpl.Execute(&buf, r.data()); err != nil {
			return nil, err
		}
		formatted, err := format.Source(buf.Bytes())
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.template, err)
		}
		out = append(out, file{path: s.path(r), content: formatted})
	}

	return out, nil
}

type data struct {
	Resource
	Lower     string
	Words     string
	Article   string
	Receiver  string
	TestVar   string
	FieldName string
	FieldJSON string
}

func (r Resource) data() data {
	r.Version = cmp.Or(r.Version, defaultVersion)

	return data{Resource: r, Lower: r.Lower(), Words: r.Words(), Article: r.Article(), Receiver: r.Lower()[:1], TestVar: r.TestVar(), FieldName: r.FieldName(), FieldJSON: r.FieldJSON()}
}

func refuseExisting(root string, files []file) error {
	for _, f := range files {
		p := f.path
		if _, err := os.Lstat(filepath.Join(root, p)); err == nil {
			return refuse(fmt.Sprintf("%s already exists, nothing was written", p), "pick another name, or delete the file to generate it again")
		}
	}

	return nil
}

func writeAll(root string, files []file) ([]string, error) {
	var written []string
	for _, f := range files {
		full := filepath.Join(root, f.path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return written, err
		}
		out, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return written, err
		}
		written = append(written, f.path)
		_, err = out.Write(f.content)
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return written, err
		}
	}

	return written, nil
}

func commit(root string, files, rewrites []file) ([]Change, error) {
	written, err := writeAll(root, files)
	var originals []file
	for i := 0; err == nil && i < len(rewrites); i++ {
		var original []byte
		if original, err = os.ReadFile(filepath.Join(root, rewrites[i].path)); err != nil {
			break
		}
		originals = append(originals, file{rewrites[i].path, original})
		err = os.WriteFile(filepath.Join(root, rewrites[i].path), rewrites[i].content, 0o644)
	}
	if err != nil {
		errs := []error{err, remove(root, written)}
		for _, o := range originals {
			errs = append(errs, os.WriteFile(filepath.Join(root, o.path), o.content, 0o644))
		}

		return nil, errors.Join(errs...)
	}

	changes := created(written)
	for _, r := range rewrites {
		changes = append(changes, Change{Path: r.path, Updated: true})
	}

	return changes, nil
}

func remove(root string, paths []string) error {
	var errs []error
	for _, p := range paths {
		errs = append(errs, os.Remove(filepath.Join(root, p)))
	}

	return errors.Join(errs...)
}
