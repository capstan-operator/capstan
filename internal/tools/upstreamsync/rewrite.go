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

func rewriteModulePaths(src []byte, filename, localModule string) ([]byte, error) {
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
		value, err := strconv.Unquote(lit.Value)
		if err != nil {
			failure = err
			return false
		}
		if value != upstreamModule && !strings.HasPrefix(value, upstreamModule+"/") {
			return true
		}
		value = localModule + strings.TrimPrefix(value, upstreamModule)
		if strings.HasPrefix(lit.Value, "`") {
			lit.Value = "`" + value + "`"
		} else {
			lit.Value = strconv.Quote(value)
		}
		changed = true
		return true
	})
	if failure != nil {
		return nil, failure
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
