package scaffold

import (
	"bytes"
	"cmp"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/capstan-operator/capstan/internal/diag"
)

const bootstrapFile = "bootstrap/app.go"

// AddKind adds operator.KindOf for kind of the API version to the Resources of the Options in a bootstrap/app.go source.
func AddKind(src []byte, module, apiVersion, kind string) ([]byte, error) {
	line := fmt.Sprintf("%s.KindOf(%s.GroupVersion, &%s.%s{})", frameworkPkg, apiVersion, apiVersion, kind)

	return addElement(src, listing{field: "Resources", elem: "Kind", line: line, pkgPath: module + "/api/" + apiVersion, module: module, label: apiVersion + "." + kind})
}

// AddConversion adds operator.Converts for the functions of the API version to the Conversions of the Options in a bootstrap/app.go source.
func AddConversion(src []byte, module, apiVersion, toFunc, fromFunc string) ([]byte, error) {
	line := fmt.Sprintf("%s.Converts(%s.%s, %s.%s)", frameworkPkg, apiVersion, toFunc, apiVersion, fromFunc)

	return addElement(src, listing{field: "Conversions", elem: "Conversion", line: line, pkgPath: module + "/api/" + apiVersion, module: module, label: apiVersion + "." + toFunc})
}

type listing struct {
	field, elem, line, pkgPath, module, label string
}

func addElement(src []byte, l listing) ([]byte, error) {
	if l.module == "" {
		return nil, refuse("the module path is empty, so the import of "+l.label+" would be invalid", "run the command from the root of your operator, where go.mod declares the module")
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, bootstrapFile, src, parser.ParseComments)
	if err != nil {
		return nil, &diag.Diagnostic{Message: "cannot parse " + bootstrapFile, Cause: err, Helps: []string{"fix the syntax of " + bootstrapFile + " and run the command again"}}
	}
	options := optionsLiteral(file)
	if options == nil {
		return nil, refuse(bootstrapFile+" has no operator.Options value", "declare func Options() operator.Options { return operator.Options{...} } in "+bootstrapFile)
	}

	imports := existingImports(fset, src, file)
	for _, want := range []string{frameworkImport, l.pkgPath} {
		if !slices.ContainsFunc(imports, func(i importSpec) bool { return i.path == want }) {
			imports = append(imports, importSpec{path: want})
		}
	}

	list, listed := listOf(options, l.field)
	if !listed && fieldOf(options, l.field) != nil {
		return nil, refuse(fmt.Sprintf("%s sets %s to an expression that is not a list literal, so %s cannot be added to it", bootstrapFile, l.field, l.label), fmt.Sprintf("write %s as a []%s.%s{...} literal in %s, or add the line yourself", l.field, frameworkPkg, l.elem, bootstrapFile))
	}
	if listed && bytes.Contains(src[fset.Position(list.Pos()).Offset:fset.Position(list.End()).Offset], []byte(l.line)) {
		return nil, refuse(fmt.Sprintf("%s already lists %s in %s", bootstrapFile, l.label, l.field), "it is already there: pick another name")
	}
	edits := append([]edit{fieldEdit(fset, options, list, listed, l)}, importEdits(fset, src, file, imports, l.module)...)
	sort.Slice(edits, func(i, j int) bool { return edits[i].from > edits[j].from })

	out := bytes.Clone(src)
	for _, e := range edits {
		out = append(out[:e.from], append([]byte(e.text), out[e.to:]...)...)
	}

	return format.Source(out)
}

func optionsLiteral(file *ast.File) *ast.CompositeLit {
	var found *ast.CompositeLit
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || found != nil {
			return found == nil
		}
		if sel, ok := lit.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Options" {
			found = lit
		}

		return found == nil
	})

	return found
}

func fieldOf(options *ast.CompositeLit, name string) *ast.KeyValueExpr {
	for _, elt := range options.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok && key.Name == name {
				return kv
			}
		}
	}

	return nil
}

func listOf(options *ast.CompositeLit, name string) (*ast.CompositeLit, bool) {
	kv := fieldOf(options, name)
	if kv == nil {
		return nil, false
	}
	lit, ok := kv.Value.(*ast.CompositeLit)

	return lit, ok
}

func fieldEdit(fset *token.FileSet, options, list *ast.CompositeLit, listed bool, l listing) edit {
	if listed {
		return appendElement(fset, list, l.line)
	}
	field := l.field + ": []" + frameworkPkg + "." + l.elem + "{\n" + l.line + ",\n}"
	if after := fieldOf(options, "Resources"); after != nil && l.field != "Resources" {
		at := fset.Position(after.End()).Offset

		return edit{from: at, to: at, text: ",\n" + field}
	}
	if before := fieldOf(options, "Controllers"); before != nil {
		at := fset.Position(before.Pos()).Offset

		return edit{from: at, to: at, text: field + ",\n"}
	}

	return appendElement(fset, options, field)
}

func appendElement(fset *token.FileSet, lit *ast.CompositeLit, element string) edit {
	if len(lit.Elts) == 0 {
		at := fset.Position(lit.Lbrace).Offset + 1

		return edit{from: at, to: at, text: "\n" + element + ",\n"}
	}
	at := fset.Position(lit.Elts[len(lit.Elts)-1].End()).Offset

	return edit{from: at, to: at, text: ",\n" + element}
}

func readBootstrap(root string) ([]byte, error) {
	src, err := os.ReadFile(filepath.Join(root, bootstrapFile))
	if err != nil {
		return nil, &diag.Diagnostic{Message: "cannot read " + bootstrapFile, Cause: err, Helps: []string{"run the command from the root of your operator"}}
	}

	return src, nil
}

func registerKind(root, module, apiVersion, kind string) ([]byte, error) {
	src, err := readBootstrap(root)
	if err != nil {
		return nil, err
	}

	return AddKind(src, module, apiVersion, kind)
}

func (r Resource) registerKind(root string) ([]byte, error) {
	return registerKind(root, r.Module, cmp.Or(r.Version, defaultVersion), r.Kind)
}
