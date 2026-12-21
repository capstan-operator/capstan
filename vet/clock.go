package vet

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

// Clock reports a read of the wall clock in a handler.
var Clock = &analysis.Analyzer{
	Name: "clock",
	Doc:  "report time.Now, time.Since, time.Until, time.Sleep, time.After and time.Tick in a handler",
	Run:  runClock,
}

var clockFixes = map[string]string{
	"Now":   "use date.Now(r)",
	"Since": "use date.Now(r).Sub(t)",
	"Until": "use t.Sub(date.Now(r))",
	"Sleep": "return operator.RequeueAfter(d) instead",
	"After": "return operator.RequeueAfter(d) instead",
	"Tick":  "return operator.RequeueAfter(d) instead",
}

func runClock(pass *analysis.Pass) (any, error) {
	inHandlers(pass, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		fn := calledFunc(pass, call)
		if fn == nil || !inPackage(fn, "time") || receiverName(fn) != "" {
			return true
		}
		if fix, ok := clockFixes[fn.Name()]; ok {
			report(pass, "clock", call, "time.%s in a handler: %s", fn.Name(), fix)
		}

		return true
	})

	return nil, nil
}
