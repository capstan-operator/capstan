package vet

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

// Reads reports a client built in a handler, and GetAPIReader.
var Reads = &analysis.Analyzer{
	Name: "reads",
	Doc:  "report client.New, kubernetes.NewForConfig and GetAPIReader in a handler",
	Run:  runReads,
}

const readFix = "read with r.Get or r.List instead"

func runReads(pass *analysis.Pass) (any, error) {
	inHandlers(pass, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		fn := calledFunc(pass, call)
		if fn == nil {
			return true
		}
		switch {
		case inPackage(fn, controllerPath) && receiverName(fn) == "" && (fn.Name() == "New" || fn.Name() == "NewWithWatch"):
			report(pass, "reads", call, "client.%s in a handler: %s", fn.Name(), readFix)
		case inPackage(fn, "k8s.io/client-go/kubernetes") && fn.Name() == "NewForConfig":
			report(pass, "reads", call, "kubernetes.NewForConfig in a handler: %s", readFix)
		case fn.Name() == "GetAPIReader" && receiverName(fn) != "":
			report(pass, "reads", call, "%s in a handler: %s", exprString(call.Fun), readFix)
		}

		return true
	})

	return nil, nil
}
