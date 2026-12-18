package scaffold

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/capstan-operator/capstan/internal/diag"
)

const (
	frameworkImport = "github.com/capstan-operator/capstan"
	frameworkPkg    = "operator"
)

type importSpec struct{ name, path string }

type edit struct {
	from, to int
	text     string
}

// AddController adds the controller of r to the All function of a controllers.go source.
func AddController(src []byte, r Resource) ([]byte, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, controllersFile, src, parser.ParseComments)
	if err != nil {
		return nil, &diag.Diagnostic{Message: "cannot parse " + controllersFile, Cause: err, Helps: []string{"fix the syntax of " + controllersFile + " and run the command again"}}
	}

	fn, err := controllersFunc(file)
	if err != nil {
		return nil, err
	}

	pkgPath := r.Module + "/controllers/" + r.Lower()
	imports := existingImports(file)
	if slices.ContainsFunc(imports, func(i importSpec) bool { return i.path == pkgPath }) {
		return nil, refuse(fmt.Sprintf("%s already imports %s", controllersFile, pkgPath), "the controller is already there: pick another name for the kind")
	}
	for _, want := range []importSpec{{"", frameworkImport}, {"", pkgPath}} {
		if !slices.Contains(imports, want) && !slices.ContainsFunc(imports, func(i importSpec) bool { return i.path == want.path }) {
			imports = append(imports, want)
		}
	}

	line := fmt.Sprintf("c.Reconcile(%s.Reconcile)", r.Lower())
	edits := []edit{bodyEdit(fset, src, fn, line), importEdit(fset, file, imports, r.Module)}
	sort.Slice(edits, func(i, j int) bool { return edits[i].from > edits[j].from })

	out := bytes.Clone(src)
	for _, e := range edits {
		out = append(out[:e.from], append([]byte(e.text), out[e.to:]...)...)
	}

	return format.Source(out)
}

func controllersFunc(file *ast.File) (*ast.FuncDecl, error) {
	if fn := topLevelFunc(file, "All"); fn != nil {
		return fn, nil
	}
	if topLevelFunc(file, "Controllers") != nil {
		return nil, refuse(controllersFile+" has func Controllers, which is now named All", "rename func Controllers to func All in "+controllersFile+" and controllers.Controllers to controllers.All in "+bootstrapFile)
	}

	return nil, refuse(controllersFile+" has no All function", "declare func All(c *operator.Router, cfg *operator.Config) in "+controllersFile)
}

func topLevelFunc(file *ast.File, name string) *ast.FuncDecl {
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == name && fn.Body != nil {
			return fn
		}
	}

	return nil
}

func existingImports(file *ast.File) []importSpec {
	var out []importSpec
	for _, imp := range file.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		spec := importSpec{path: path}
		if imp.Name != nil {
			spec.name = imp.Name.Name
		}
		out = append(out, spec)
	}

	return out
}

func bodyEdit(fset *token.FileSet, src []byte, fn *ast.FuncDecl, line string) edit {
	at := fset.Position(fn.Body.Rbrace).Offset
	if bytes.HasSuffix(src[:at], []byte("\n")) {
		return edit{from: at, to: at, text: "\t" + line + "\n"}
	}

	return edit{from: at, to: at, text: "\n\t" + line + "\n"}
}

func importEdit(fset *token.FileSet, file *ast.File, imports []importSpec, module string) edit {
	block := renderImports(imports, module)
	for _, decl := range file.Decls {
		if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.IMPORT {
			return edit{from: fset.Position(gen.Pos()).Offset, to: fset.Position(gen.End()).Offset, text: block}
		}
	}
	at := fset.Position(file.Name.End()).Offset

	return edit{from: at, to: at, text: "\n\n" + block}
}

func renderImports(imports []importSpec, module string) string {
	groups := [4][]importSpec{}
	for _, imp := range imports {
		g := importGroup(imp.path, module)
		groups[g] = append(groups[g], imp)
	}

	var parts []string
	for _, g := range groups {
		sort.Slice(g, func(i, j int) bool { return g[i].path < g[j].path })
		var lines []string
		for _, imp := range g {
			if imp.name != "" {
				lines = append(lines, fmt.Sprintf("\t%s %q", imp.name, imp.path))
			} else {
				lines = append(lines, fmt.Sprintf("\t%q", imp.path))
			}
		}
		if len(lines) > 0 {
			parts = append(parts, strings.Join(lines, "\n"))
		}
	}

	return "import (\n" + strings.Join(parts, "\n\n") + "\n)"
}

func importGroup(path, module string) int {
	switch first, _, _ := strings.Cut(path, "/"); {
	case path == module || strings.HasPrefix(path, module+"/"):
		return 3
	case path == frameworkImport || strings.HasPrefix(path, frameworkImport+"/"):
		return 2
	case strings.Contains(first, "."):
		return 1
	}

	return 0
}
