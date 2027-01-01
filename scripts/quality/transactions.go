package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

func checkTransactions(fs *token.FileSet, path string, file *ast.File) error {
	transport := strings.HasPrefix(path, "internal/transport/")
	if !transport && !strings.HasPrefix(path, "internal/application/") {
		return nil
	}
	aliases := make(map[string]bool)
	for _, spec := range file.Imports {
		name, _ := strconv.Unquote(spec.Path.Value)
		if name != "github.com/carvebloom/authova/internal/ports" {
			continue
		}
		alias := "ports"
		if spec.Name != nil {
			alias = spec.Name.Name
		}
		if alias == "." {
			return fmt.Errorf("%s: use a named ports import", fs.Position(spec.Pos()))
		}
		aliases[alias] = true
	}
	var violation error
	ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
		if violation != nil {
			return false
		}
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		fromPorts := ok && aliases[pkg.Name]
		if transport {
			if fromPorts && (sel.Sel.Name == "PlatformTx" || sel.Sel.Name == "Store") {
				violation = fmt.Errorf("%s: platform storage belongs to application", fs.Position(sel.Pos()))
				return false
			}
			// Transport may inspect routing/health/metrics. It must not open a
			// transaction or retain a reference to the full store.
			if sel.Sel.Name == "Store" && !readOnlyStoreUse(sel, stack) {
				violation = fmt.Errorf("%s: transport must not own the store or its transactions", fs.Position(sel.Pos()))
			}
			return true
		}
		if fromPorts && sel.Sel.Name == "Store" && path != "internal/application/service.go" {
			violation = fmt.Errorf("%s: consume a narrow store capability outside the service composition root", fs.Position(sel.Pos()))
			return false
		}
		if fromPorts && (sel.Sel.Name == "AppTx" || sel.Sel.Name == "PlatformTx") && !callbackParameter(stack) {
			violation = fmt.Errorf("%s: use a narrow transaction interface outside callbacks", fs.Position(sel.Pos()))
		}
		return true
	})
	return violation
}

func readOnlyStoreUse(sel *ast.SelectorExpr, stack []ast.Node) bool {
	parent := stack[len(stack)-1]
	if call, ok := parent.(*ast.CallExpr); ok && call.Fun == sel {
		// e.g. atomic.Bool.Store
		return true
	}
	method, ok := parent.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch method.Sel.Name {
	case "RouteApp", "Health", "Stats":
		if len(stack) < 2 {
			return false
		}
		call, ok := stack[len(stack)-2].(*ast.CallExpr)
		return ok && call.Fun == method
	}
	return false
}

// Only a direct parameter of a callback signature or literal may use the
// aggregate transaction. Named helpers, fields, aliases and results may not.
func callbackParameter(stack []ast.Node) bool {
	if len(stack) < 4 {
		return false
	}
	n := len(stack)
	fn, ok := stack[n-3].(*ast.FuncType)
	if !ok || fn.Params != stack[n-2] {
		return false
	}
	_, named := stack[n-4].(*ast.FuncDecl)
	return !named
}
