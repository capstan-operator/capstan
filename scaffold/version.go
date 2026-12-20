package scaffold

import (
	"bytes"
	"errors"
	"fmt"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	"k8s.io/apimachinery/pkg/version"

	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/stubs"
)

// Evolution holds the names a new version of an existing kind is generated from.
type Evolution struct {
	Kind   string
	To     string
	From   string
	Group  string
	Module string
}

type versionData struct {
	Evolution
	Version                          string
	Lower, ToFunc, FromFunc, ToUpper string
}

func (v Evolution) data() versionData {
	upper := strings.ToUpper(v.To[:1]) + v.To[1:]

	return versionData{Evolution: v, Version: v.To, Lower: strings.ToLower(v.Kind), ToFunc: v.Kind + "To" + upper, FromFunc: v.Kind + "From" + upper, ToUpper: upper}
}

// NewVersion validates the names, finds the newest version of the kind under api/ and reads the group. It sets Module from go.mod.
func NewVersion(root, to, kind string) (Evolution, error) {
	var problems []problem
	if !versionName.MatchString(to) {
		problems = append(problems, problem{
			message: fmt.Sprintf("version %q must be a Kubernetes API version, such as v2, v1beta1 or v2alpha1", to),
			help:    "pass a version such as v2",
		})
	}
	if !kindName.MatchString(kind) || !token.IsIdentifier(kind) {
		problems = append(problems, kindProblem(kind))
	}
	if len(problems) > 0 {
		return Evolution{}, invalid(problems...)
	}

	module, err := ModulePath(root)
	if err != nil {
		return Evolution{}, err
	}
	from, err := newestVersionOf(root, kind)
	if err != nil {
		return Evolution{}, err
	}
	if version.CompareKubeAwareVersionStrings(to, from) <= 0 {
		return Evolution{}, refuse(
			fmt.Sprintf("version %s must be newer than %s, the newest version of %s", to, from, kind),
			"pass a version newer than "+from,
		)
	}
	group, err := GroupOf(root, from)
	if err != nil {
		return Evolution{}, err
	}

	return Evolution{Kind: kind, To: to, From: from, Group: group, Module: module}, nil
}

func newestVersionOf(root, kind string) (string, error) {
	dirs, err := os.ReadDir(filepath.Join(root, "api"))
	if err != nil {
		return "", &diag.Diagnostic{
			Message: "no api folder here",
			Cause:   err,
			Helps:   []string{"run the command from the root of your operator, the folder with api/ and controllers/"},
		}
	}
	var found []string
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(root, "api", d.Name(), strings.ToLower(kind)+".go")); err == nil && versionName.MatchString(d.Name()) {
			found = append(found, d.Name())
		}
	}
	if len(found) == 0 {
		return "", refuse(
			fmt.Sprintf("no api/<version>/%s.go: %s is not a kind of this operator", strings.ToLower(kind), kind),
			fmt.Sprintf("check the name of the kind, or run `capstan make:resource %s` to create it", kind),
		)
	}
	slices.SortFunc(found, version.CompareKubeAwareVersionStrings)

	return found[len(found)-1], nil
}

func (v Evolution) renderStub(name, path string) (file, error) {
	src, err := stubs.FS.ReadFile(name)
	if err != nil {
		return file{}, err
	}
	tmpl, err := template.New(name).Delims("[[", "]]").Option("missingkey=error").Parse(string(src))
	if err != nil {
		return file{}, err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, v.data()); err != nil {
		return file{}, err
	}
	formatted, err := format.Source(buf.Bytes())
	if err != nil {
		return file{}, fmt.Errorf("%s: %w", name, err)
	}

	return file{path: path, content: formatted}, nil
}

// Generate writes the new version under root and wires the old version to it. It returns the files it wrote or edited, relative to root.
func (v Evolution) Generate(root string) ([]Change, error) {
	lower := strings.ToLower(v.Kind)
	kindPath := fmt.Sprintf("api/%s/%s.go", v.From, lower)
	original, err := os.ReadFile(filepath.Join(root, kindPath))
	if err != nil {
		return nil, err
	}
	bootstrap, err := v.registerKind(root)
	if err != nil {
		return nil, err
	}

	copied, err := renamePackage(original, v.To)
	if err != nil {
		return nil, err
	}

	files := []file{{path: fmt.Sprintf("api/%s/%s.go", v.To, lower), content: copied}}
	for _, s := range []struct{ stub, path string }{
		{"groupversion.go.tmpl", fmt.Sprintf("api/%s/groupversion.go", v.To)},
		{"conversion.go.tmpl", fmt.Sprintf("api/%s/%s_conversion.go", v.From, lower)},
		{"conversion_test.go.tmpl", fmt.Sprintf("api/%s/%s_conversion_test.go", v.From, lower)},
	} {
		f, err := v.renderStub(s.stub, s.path)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	files, err = v.keepExistingGroupVersion(root, files)
	if err != nil {
		return nil, err
	}
	if err := refuseExisting(root, files); err != nil {
		return nil, err
	}

	written, err := writeAll(root, files)
	if err == nil {
		err = os.WriteFile(filepath.Join(root, bootstrapFile), bootstrap, 0o644)
	}
	if err != nil {
		return nil, errors.Join(err, remove(root, written))
	}

	return append(created(written), Change{Path: bootstrapFile, Updated: true}), nil
}

func renamePackage(src []byte, name string) ([]byte, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.PackageClauseOnly|parser.ParseComments)
	if err != nil {
		return nil, &diag.Diagnostic{Message: "cannot parse the kind file to copy", Cause: err, Helps: []string{"fix the syntax of the file and run the command again"}}
	}
	from, to := fset.Position(file.Name.Pos()).Offset, fset.Position(file.Name.End()).Offset

	return slices.Concat(src[:from], []byte(name), src[to:]), nil
}

func (v Evolution) registerKind(root string) ([]byte, error) {
	src, err := registerKind(root, v.Module, v.To, v.Kind)
	if err != nil {
		return nil, err
	}

	return AddConversion(src, v.Module, v.From, v.data().ToFunc, v.data().FromFunc)
}

func (v Evolution) keepExistingGroupVersion(root string, files []file) ([]file, error) {
	path := fmt.Sprintf("api/%s/groupversion.go", v.To)
	if _, err := os.Stat(filepath.Join(root, path)); err != nil {
		return files, nil
	}
	have, err := GroupOf(root, v.To)
	if err != nil {
		return nil, err
	}
	if have != v.Group {
		return nil, refuse(fmt.Sprintf("%s declares group %s, but %s uses group %s", path, have, v.From, v.Group), "give both versions the same group")
	}

	return slices.DeleteFunc(files, func(f file) bool { return f.path == path }), nil
}
