package main

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

const upstreamModule = "go.laravel.com"

type rewriteRule struct{ From, To string }

func applyRules(text string, rules []rewriteRule) string {
	for _, r := range rules {
		text = strings.ReplaceAll(text, r.From, r.To)
	}
	return text
}

func rewriteSource(src []byte, filename, localModule string, rules []rewriteRule) ([]byte, error) {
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
		updated, err := rewriteLiteral(lit, localModule, rules)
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
	if rewriteComments(file, rules) {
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

func rewriteLiteral(lit *ast.BasicLit, localModule string, rules []rewriteRule) (bool, error) {
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		return false, err
	}
	updated := value
	if value == upstreamModule || strings.HasPrefix(value, upstreamModule+"/") {
		updated = localModule + strings.TrimPrefix(value, upstreamModule)
	}
	updated = applyRules(updated, rules)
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

func rewriteComments(file *ast.File, rules []rewriteRule) bool {
	changed := false
	for _, group := range file.Comments {
		for _, c := range group.List {
			if updated := applyRules(c.Text, rules); updated != c.Text {
				c.Text = updated
				changed = true
			}
		}
	}
	return changed
}
