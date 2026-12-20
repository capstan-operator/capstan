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

type importSpec struct{ name, path, doc, comment string }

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
	router, err := routerName(fn, r)
	if err != nil {
		return nil, err
	}

	pkgPath := r.Module + "/controllers/" + r.Lower()
	imports := existingImports(fset, src, file)
	if slices.ContainsFunc(imports, func(i importSpec) bool { return i.path == pkgPath }) {
		return nil, refuse(fmt.Sprintf("%s already imports %s", controllersFile, pkgPath), "the controller is already there: pick another name for the kind")
	}
	for _, want := range []importSpec{{path: frameworkImport}, {path: pkgPath}} {
		if !slices.Contains(imports, want) && !slices.ContainsFunc(imports, func(i importSpec) bool { return i.path == want.path }) {
			imports = append(imports, want)
		}
	}

	line := fmt.Sprintf("%s.Reconcile(%s.Reconcile)", router, r.Lower())
	edits := append([]edit{bodyEdit(fset, src, fn, line)}, importEdits(fset, src, file, imports, r.Module)...)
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

func routerName(fn *ast.FuncDecl, r Resource) (string, error) {
	var names []string
	for _, field := range fn.Type.Params.List {
		for _, name := range field.Names {
			names = append(names, name.Name)
		}
	}
	if len(names) == 0 || names[0] == "_" {
		return "", refuse("the All function in "+controllersFile+" does not name its router parameter", "declare func All(c *operator.Router, cfg *operator.Config) in "+controllersFile)
	}
	if slices.Contains(names, r.Lower()) {
		return "", refuse(fmt.Sprintf("kind %q gives the package name %q, which a parameter of All in %s already uses", r.Kind, r.Lower(), controllersFile), "pick another name for the kind")
	}

	return names[0], nil
}

func existingImports(fset *token.FileSet, src []byte, file *ast.File) []importSpec {
	var out []importSpec
	for _, imp := range file.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		spec := importSpec{path: path, doc: commentText(fset, src, imp.Doc), comment: commentText(fset, src, imp.Comment)}
		if imp.Name != nil {
			spec.name = imp.Name.Name
		}
		if !slices.Contains(out, spec) {
			out = append(out, spec)
		}
	}

	return out
}

func commentText(fset *token.FileSet, src []byte, group *ast.CommentGroup) string {
	if group == nil {
		return ""
	}

	return string(src[fset.Position(group.Pos()).Offset:fset.Position(group.End()).Offset])
}

func floatingComments(fset *token.FileSet, src []byte, file *ast.File) []string {
	attached := map[*ast.CommentGroup]bool{}
	for _, imp := range file.Imports {
		attached[imp.Doc], attached[imp.Comment] = true, true
	}
	var out []string
	for _, group := range file.Comments {
		for _, decl := range importDecls(file) {
			if group.Pos() > decl.Lparen && group.End() <= decl.End() && !attached[group] {
				out = append(out, commentText(fset, src, group))
			}
		}
	}

	return out
}

func importDecls(file *ast.File) []*ast.GenDecl {
	var out []*ast.GenDecl
	for _, decl := range file.Decls {
		if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.IMPORT {
			out = append(out, gen)
		}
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

func importEdits(fset *token.FileSet, src []byte, file *ast.File, imports []importSpec, module string) []edit {
	block := renderImports(imports, module, floatingComments(fset, src, file))
	decls := importDecls(file)
	if len(decls) == 0 {
		at := fset.Position(file.Name.End()).Offset

		return []edit{{from: at, to: at, text: "\n\n" + block}}
	}
	edits := []edit{{from: fset.Position(decls[0].Pos()).Offset, to: fset.Position(decls[0].End()).Offset, text: block}}
	for _, decl := range decls[1:] {
		edits = append(edits, edit{from: fset.Position(decl.Pos()).Offset, to: fset.Position(decl.End()).Offset})
	}

	return edits
}

func renderImports(imports []importSpec, module string, floating []string) string {
	groups := [4][]importSpec{}
	for _, imp := range imports {
		g := importGroup(imp.path, module)
		groups[g] = append(groups[g], imp)
	}

	var parts []string
	if len(floating) > 0 {
		parts = append(parts, "\t"+strings.Join(floating, "\n\t"))
	}
	for _, g := range groups {
		sort.SliceStable(g, func(i, j int) bool { return g[i].path < g[j].path })
		var lines []string
		for _, imp := range g {
			line := strconv.Quote(imp.path)
			if imp.name != "" {
				line = imp.name + " " + line
			}
			if imp.doc != "" {
				line = imp.doc + "\n" + line
			}
			if imp.comment != "" {
				line += " " + imp.comment
			}
			lines = append(lines, "\t"+strings.ReplaceAll(line, "\n", "\n\t"))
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
