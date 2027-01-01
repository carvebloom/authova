package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

// Catch common regressions at source. Dynamic SQL and repository helper
// fan-out still need plan and statement-count tests on the real driver.
func checkQueries(fs *token.FileSet, file *ast.File) error {
	var violation error
	ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
		if violation != nil {
			return false
		}
		if lit, ok := node.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			text, _ := strconv.Unquote(lit.Value)
			sql := strings.Join(strings.Fields(strings.ToUpper(text)), " ")
			if strings.HasPrefix(sql, "SELECT ") && (strings.HasPrefix(sql, "SELECT * FROM ") || strings.Contains(sql, " OFFSET ")) {
				violation = fmt.Errorf("%s: project explicit columns and use cursor pagination", fs.Position(node.Pos()))
			}
		}
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch sel.Sel.Name {
		case "Offset":
			violation = fmt.Errorf("%s: use cursor pagination", fs.Position(node.Pos()))
		case "All":
			if unboundedDirectory(sel.X) {
				violation = fmt.Errorf("%s: bound directory query before materializing", fs.Position(node.Pos()))
			}
			fallthrough
		case "QueryContext", "QueryRowContext", "one", "rows", "Only", "First", "Exist":
			// Online transaction methods only. Offline schema verification and
			// migration deliberately examine the compiled history one step at a time.
			method := transactionMethod(stack)
			if method == "" {
				return true
			}
			for _, parent := range stack {
				if loop, ok := parent.(*ast.RangeStmt); ok && call.Pos() >= loop.Body.Pos() {
					// The timeline merges at most three independent index ranges.
					if key, ok := loop.X.(*ast.Ident); ok && key.Name == "filters" && method == "UserEvents" && sel.Sel.Name == "rows" {
						continue
					}
					violation = fmt.Errorf("%s: query inside range, batch reads before iteration", fs.Position(node.Pos()))
					break
				}
			}
		}
		return true
	})
	return violation
}

func unboundedDirectory(expr ast.Expr) bool {
	for {
		call, ok := expr.(*ast.CallExpr)
		if !ok {
			return false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		switch sel.Sel.Name {
		case "Limit":
			return false
		case "Where":
			for _, arg := range call.Args {
				if pred, ok := arg.(*ast.CallExpr); ok {
					if name, ok := pred.Fun.(*ast.SelectorExpr); ok && (name.Sel.Name == "IDIn" || name.Sel.Name == "IDEQ") {
						return false
					}
				}
			}
		case "Query":
			if entity, ok := sel.X.(*ast.SelectorExpr); ok {
				switch entity.Sel.Name {
				case "User", "Session", "AuditEvent", "AccessToken", "RefreshToken", "OrganizationMember":
					return true
				}
			}
		}
		expr = sel.X
	}
}

func transactionMethod(stack []ast.Node) string {
	for _, n := range stack {
		if decl, ok := n.(*ast.FuncDecl); ok && decl.Recv != nil {
			expr := decl.Recv.List[0].Type
			if star, ok := expr.(*ast.StarExpr); ok {
				expr = star.X
			}
			id, ok := expr.(*ast.Ident)
			if ok && id.Name == "tx" {
				return decl.Name.Name
			}
		}
	}
	return ""
}
