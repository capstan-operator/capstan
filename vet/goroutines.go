package vet

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

// Goroutines reports a go statement in a handler.
var Goroutines = &analysis.Analyzer{
	Name: "goroutines",
	Doc:  "report a go statement in a handler",
	Run:  runGoroutines,
}

func runGoroutines(pass *analysis.Pass) (any, error) {
	inHandlers(pass, func(n ast.Node) bool {
		if stmt, ok := n.(*ast.GoStmt); ok {
			report(pass, "goroutines", stmt, "go statement in a handler: run the work in the handler, or return operator.RequeueAfter to check on it later")
		}

		return true
	})

	return nil, nil
}
