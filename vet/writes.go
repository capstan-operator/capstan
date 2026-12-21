package vet

import (
	"go/ast"
	"strings"

	"golang.org/x/tools/go/analysis"
)

// Writes reports a client write in a handler.
var Writes = &analysis.Analyzer{
	Name: "writes",
	Doc:  "report Create, Update, Patch, Delete and DeleteAllOf on a client in a handler",
	Run:  runWrites,
}

var writeFixes = map[string]string{
	"Create":      "return the object with operator.Apply instead",
	"Update":      "return the object with operator.Apply instead",
	"Patch":       "return the object with operator.Patch instead",
	"Delete":      "return the object with operator.Delete instead",
	"DeleteAllOf": "list the objects with r.List and return them with operator.Delete instead",
}

func runWrites(pass *analysis.Pass) (any, error) {
	inHandlers(pass, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		fn := calledFunc(pass, call)
		if fn == nil || !inPackage(fn, controllerPath) {
			return true
		}
		fix, ok := writeFixes[fn.Name()]
		if !ok {
			return true
		}
		if strings.HasPrefix(receiverName(fn), "SubResource") || receiverName(fn) == "StatusWriter" {
			fix = "set the status on the subject, the framework writes it"
		}
		report(pass, "writes", call, "%s in a handler: %s", exprString(call.Fun), fix)

		return true
	})

	return nil, nil
}
