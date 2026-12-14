package main

import (
	"bytes"
	"go/format"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

const upstreamModule = "go.laravel.com"

func rewriteImports(src []byte, filename, localModule string) ([]byte, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	changed := false
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, err
		}
		if path != upstreamModule && !strings.HasPrefix(path, upstreamModule+"/") {
			continue
		}
		spec.Path.Value = strconv.Quote(localModule + strings.TrimPrefix(path, upstreamModule))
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
