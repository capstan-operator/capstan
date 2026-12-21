package vet

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"
)

const (
	frameworkPath  = "github.com/capstan-operator/capstan"
	controllerPath = "sigs.k8s.io/controller-runtime/pkg/client"
)

func report(pass *analysis.Pass, rule string, node ast.Node, format string, args ...any) {
	pass.Reportf(node.Pos(), "capstan/%s: %s", rule, fmt.Sprintf(format, args...))
}

func isNamed(t types.Type, path, name string) bool {
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()

	return obj.Name() == name && obj.Pkg() != nil && obj.Pkg().Path() == path
}

func isHandler(pass *analysis.Pass, ft *ast.FuncType) bool {
	if ft.Params == nil || len(ft.Params.List) == 0 {
		return false
	}
	t := pass.TypesInfo.TypeOf(ft.Params.List[0].Type)
	ptr, ok := t.(*types.Pointer)

	return ok && isNamed(ptr, frameworkPath, "Request")
}

func inHandlers(pass *analysis.Pass, visit func(ast.Node) bool) {
	for _, file := range pass.Files {
		ast.Inspect(file, func(n ast.Node) bool {
			var body *ast.BlockStmt
			var ft *ast.FuncType
			switch fn := n.(type) {
			case *ast.FuncDecl:
				body, ft = fn.Body, fn.Type
			case *ast.FuncLit:
				body, ft = fn.Body, fn.Type
			}
			if body == nil || !isHandler(pass, ft) {
				return true
			}
			ast.Inspect(body, visit)

			return false
		})
	}
}

func calledFunc(pass *analysis.Pass, call *ast.CallExpr) *types.Func {
	var id *ast.Ident
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		id = fun.Sel
	case *ast.Ident:
		id = fun
	default:
		return nil
	}
	fn, _ := pass.TypesInfo.Uses[id].(*types.Func)

	return fn
}

func receiverName(fn *types.Func) string {
	recv := fn.Type().(*types.Signature).Recv()
	if recv == nil {
		return ""
	}
	t := recv.Type()
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	if named, ok := types.Unalias(t).(*types.Named); ok {
		return named.Obj().Name()
	}

	return ""
}

func inPackage(fn *types.Func, path string) bool {
	return fn.Pkg() != nil && fn.Pkg().Path() == path
}
