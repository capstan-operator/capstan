package main

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	pathpkg "path"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ast/astutil"
)

const upstreamModule = "go.laravel.com"

type rewriteRule struct{ From, To string }

func applyRules(text string, rules []rewriteRule, hits map[string]bool) string {
	for _, r := range rules {
		if strings.Contains(text, r.From) {
			hits[r.From] = true
		}
		text = strings.ReplaceAll(text, r.From, r.To)
	}
	return text
}

func rewriteSource(src []byte, filename, localModule string, rules []rewriteRule, hits map[string]bool) ([]byte, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	changed := false
	var failure error
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		updated, err := rewriteLiteral(lit, localModule, rules, hits)
		if err != nil {
			failure = err
			return false
		}
		changed = changed || updated
		return true
	})
	if failure != nil {
		return nil, failure
	}
	if rewriteComments(file, rules, hits) {
		changed = true
	}
	if !changed {
		return src, nil
	}
	var out bytes.Buffer
	if err := format.Node(&out, fset, file); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func rewriteLiteral(lit *ast.BasicLit, localModule string, rules []rewriteRule, hits map[string]bool) (bool, error) {
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		return false, err
	}
	updated := value
	if value == upstreamModule || strings.HasPrefix(value, upstreamModule+"/") {
		updated = localModule + strings.TrimPrefix(value, upstreamModule)
	}
	updated = applyRules(updated, rules, hits)
	if updated == value {
		return false, nil
	}
	if strings.HasPrefix(lit.Value, "`") && !strings.Contains(updated, "`") {
		lit.Value = "`" + updated + "`"
	} else {
		lit.Value = strconv.Quote(updated)
	}
	return true, nil
}

func rewriteComments(file *ast.File, rules []rewriteRule, hits map[string]bool) bool {
	changed := false
	for _, group := range file.Comments {
		for _, c := range group.List {
			if updated := applyRules(c.Text, rules, hits); updated != c.Text {
				c.Text = updated
				changed = true
			}
		}
	}
	return changed
}

func dropDecls(src []byte, filename, key string, names []string, hits map[string]bool) ([]byte, error) {
	if len(names) == 0 {
		return src, nil
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	qualifiers := dropFuncs(file, key, names, hits)
	if err := dropUnusedImports(fset, file, qualifiers); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := format.Node(&out, fset, file); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func dropFuncs(file *ast.File, key string, names []string, hits map[string]bool) map[string]bool {
	qualifiers := map[string]bool{}
	file.Decls = slices.DeleteFunc(file.Decls, func(d ast.Decl) bool {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || !slices.Contains(names, fn.Name.Name) {
			return false
		}
		hits[key+" "+fn.Name.Name] = true
		ast.Inspect(fn, func(n ast.Node) bool {
			if id, ok := qualifier(n); ok {
				qualifiers[id.Name] = true
			}
			return true
		})
		file.Comments = slices.DeleteFunc(file.Comments, func(g *ast.CommentGroup) bool {
			return fn.Pos() <= g.Pos() && g.End() <= fn.End() || g == fn.Doc
		})
		return true
	})
	return qualifiers
}

func qualifier(n ast.Node) (*ast.Ident, bool) {
	sel, ok := n.(*ast.SelectorExpr)
	if !ok {
		return nil, false
	}
	id, ok := sel.X.(*ast.Ident)
	return id, ok
}

func dropUnusedImports(fset *token.FileSet, file *ast.File, qualifiers map[string]bool) error {
	for _, spec := range slices.Clone(file.Imports) {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return err
		}
		if spec.Name == nil && qualifiers[pathpkg.Base(path)] && !astutil.UsesImport(file, path) {
			astutil.DeleteImport(fset, file, path)
		}
	}
	return nil
}
