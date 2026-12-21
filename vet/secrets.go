package vet

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"
)

// Secrets reports a Secret value passed straight to an error, an event or a condition message.
var Secrets = &analysis.Analyzer{
	Name: "secrets",
	Doc:  "report a value read from a corev1.Secret as a direct argument of fmt.Errorf, errors.New, an event or a condition message",
	Run:  runSecrets,
}

const metaPath = "k8s.io/apimachinery/pkg/apis/meta/v1"

const secretFix = "name the key, never print the value"

func runSecrets(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		ast.Inspect(file, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.CallExpr:
				checkSecretCall(pass, node)
			case *ast.KeyValueExpr:
				checkSecretMessage(pass, node)
			case *ast.AssignStmt:
				checkSecretAssign(pass, node)
			}

			return true
		})
	}

	return nil, nil
}

func checkSecretCall(pass *analysis.Pass, call *ast.CallExpr) {
	fn := calledFunc(pass, call)
	if fn == nil || !isSink(fn) {
		return
	}
	for _, arg := range call.Args {
		if isSecretValue(pass, arg) {
			report(pass, "secrets", arg, "%s of a Secret passed to %s: %s", exprString(arg), exprString(call.Fun), secretFix)
		}
	}
}

func isSink(fn *types.Func) bool {
	switch {
	case inPackage(fn, "fmt") && fn.Name() == "Errorf":
		return true
	case inPackage(fn, "errors") && fn.Name() == "New":
		return true
	case inPackage(fn, frameworkPath) && fn.Name() == "Event":
		name := receiverName(fn)

		return name == "Request" || name == "Result"
	}

	return false
}

func checkSecretMessage(pass *analysis.Pass, kv *ast.KeyValueExpr) {
	key, ok := kv.Key.(*ast.Ident)
	if !ok || key.Name != "Message" {
		return
	}
	field, ok := pass.TypesInfo.Uses[key].(*types.Var)
	if !ok || !field.IsField() || field.Pkg() == nil || field.Pkg().Path() != metaPath || !isSecretValue(pass, kv.Value) {
		return
	}
	report(pass, "secrets", kv.Value, "%s of a Secret in a condition message: %s", exprString(kv.Value), secretFix)
}

func checkSecretAssign(pass *analysis.Pass, assign *ast.AssignStmt) {
	if len(assign.Lhs) != len(assign.Rhs) {
		return
	}
	for i, lhs := range assign.Lhs {
		sel, ok := lhs.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Message" || !isNamed(pass.TypesInfo.TypeOf(sel.X), metaPath, "Condition") {
			continue
		}
		if isSecretValue(pass, assign.Rhs[i]) {
			report(pass, "secrets", assign.Rhs[i], "%s of a Secret in a condition message: %s", exprString(assign.Rhs[i]), secretFix)
		}
	}
}

func isSecretValue(pass *analysis.Pass, e ast.Expr) bool {
	switch x := ast.Unparen(e).(type) {
	case *ast.CallExpr:
		if len(x.Args) == 1 && pass.TypesInfo.Types[x.Fun].IsType() {
			return isSecretValue(pass, x.Args[0])
		}
	case *ast.IndexExpr:
		return isSecretData(pass, x.X)
	case *ast.SelectorExpr:
		return isSecretData(pass, x)
	}

	return false
}

func isSecretData(pass *analysis.Pass, e ast.Expr) bool {
	sel, ok := ast.Unparen(e).(*ast.SelectorExpr)
	if !ok || (sel.Sel.Name != "Data" && sel.Sel.Name != "StringData") {
		return false
	}

	return isNamed(pass.TypesInfo.TypeOf(sel.X), "k8s.io/api/core/v1", "Secret")
}
