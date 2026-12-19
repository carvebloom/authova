// Command quality enforces structural budgets in the business layers and web adapters.
package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func complexity(body *ast.BlockStmt) int {
	score := 1
	ast.Inspect(body, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt:
			score++
		case *ast.CaseClause:
			if v.List != nil {
				score++
			}
		case *ast.CommClause:
			if v.Comm != nil {
				score++
			}
		case *ast.BinaryExpr:
			if v.Op == token.LAND || v.Op == token.LOR {
				score++
			}
		}
		return true
	})
	return score
}

const maxLines, maxScore = 180, 40

func isWideTx(expr ast.Expr, alias string) bool {
	switch t := expr.(type) {
	case *ast.Ident:
		return alias == "." && (t.Name == "AppTx" || t.Name == "PlatformTx")
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		return ok && id.Name == alias && (t.Sel.Name == "AppTx" || t.Sel.Name == "PlatformTx")
	case *ast.StarExpr:
		return isWideTx(t.X, alias)
	case *ast.ParenExpr:
		return isWideTx(t.X, alias)
	}
	return false
}

func check(path string, bodies map[string]string) error {
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, path, nil, 0)
	if err != nil {
		return err
	}
	// The store owns the transaction boundary. Helpers must declare only
	// the capabilities they use, even when the port is imported under an alias.
	portsAlias := ""
	for _, spec := range file.Imports {
		name, _ := strconv.Unquote(spec.Path.Value)
		if name == "github.com/carvebloom/authova/internal/ports" {
			portsAlias = "ports"
			if spec.Name != nil {
				portsAlias = spec.Name.Name
			}
		}
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		label := path + "." + fn.Name.Name
		if strings.HasPrefix(path, "internal/application/") && portsAlias != "" {
			for _, param := range fn.Type.Params.List {
				if isWideTx(param.Type, portsAlias) {
					return fmt.Errorf("%s must use a narrow transaction interface", label)
				}
			}
		}
		lines := fs.Position(fn.End()).Line - fs.Position(fn.Pos()).Line + 1
		score := complexity(fn.Body)
		if lines > maxLines || score > maxScore {
			return fmt.Errorf("%s exceeds budget (%d lines, %d decisions+1)", label, lines, score)
		}
		if lines < 25 {
			continue
		}
		var body bytes.Buffer
		if err := format.Node(&body, token.NewFileSet(), fn.Body); err != nil {
			return err
		}
		key := body.String()
		if other := bodies[key]; other != "" {
			return fmt.Errorf("%s duplicates %s", label, other)
		}
		bodies[key] = label
	}
	return nil
}

// Internal imports must follow the dependency direction even in subpackages.
var layers = map[string]string{
	"cmd/authova-bench":             "application config diagnostic domain endpoint ports secure storage/sqlstore",
	"cmd/authova-load":              "application config diagnostic domain ports secure storage/sqlstore",
	"cmd/demo-rp":                   "",
	"cmd/demo-sms":                  "runtimehttp",
	"cmd/entgen":                    "",
	"cmd/migration-hash":            "",
	"cmd/proto-openapi":             "",
	"cmd/schema-plan":               "diagnostic migrations schemaplan",
	"cmd/authova":                   "application config delivery diagnostic domain observability protocol resource runtimehttp secure securityevents storage/sqlstore transport",
	"console/cmd/authova-console":   "endpoint runtimehttp",
	"console/internal/coreapi":      "",
	"console/internal/diagnostic":   "",
	"console/internal/valkeyconfig": "",
	"internal/application":          "domain endpoint ports federation resource secure",
	"internal/config":               "endpoint secure valkeyconfig",
	"internal/delivery":             "diagnostic domain observability ports",
	"internal/diagnostic":           "domain",
	"internal/domain":               "",
	"internal/endpoint":             "",
	"internal/ent/schema":           "",
	"internal/federation":           "domain",
	"internal/migrations":           "",
	"internal/observability":        "diagnostic domain",
	"internal/ports":                "domain",
	"internal/protocol":             "application domain ports diagnostic secure",
	"internal/protojsoncompat":      "",
	"internal/resource":             "domain",
	"internal/runtimehttp":          "diagnostic",
	"internal/schemaplan":           "ent",
	"internal/secure":               "domain",
	"internal/securityevents":       "",
	"internal/storage/sqlstore":     "diagnostic domain ent migrations observability ports resource secure",
	"internal/transport":            "application domain ports diagnostic federation observability protocol protojsoncompat resource secure securityevents valkeyconfig",
	"internal/valkeyconfig":         "",
	"sdk/login":                     "",
}

func allowed(layer, dep string) bool {
	const module = "github.com/carvebloom/authova/"
	const prefix = module + "internal/"
	if (layer == "internal/domain" || layer == "internal/ports" || layer == "internal/application") && (dep == "database/sql" || strings.HasPrefix(dep, "entgo.io/") || strings.HasPrefix(dep, "github.com/go-sql-driver/")) {
		return false
	}
	if dep == module+layer || strings.HasPrefix(dep, module+layer+"/") {
		return true
	}
	if !strings.HasPrefix(dep, prefix) {
		if !strings.HasPrefix(dep, module) {
			return true
		}
		// Only wire adapters consume generated public API types.
		switch strings.TrimPrefix(dep, module) {
		case "console/internal/coreapi", "console/internal/diagnostic", "console/internal/valkeyconfig":
			return layer == "console/cmd/authova-console"
		case "api/authova/wire":
			return layer == "internal/transport" || layer == "internal/protojsoncompat" || layer == "cmd/proto-openapi"
		case "api/authova/v1":
			return layer == "internal/transport"
		}
		return false
	}
	path := strings.TrimPrefix(dep, prefix)
	for _, allowedPath := range strings.Fields(layers[layer]) {
		if path == allowedPath || (layer != "console/cmd/authova-console" && strings.HasPrefix(path, allowedPath+"/")) {
			return true
		}
	}
	return false
}

func checkLayer(dir string, bodies map[string]string) error {
	count := 0
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly|parser.ParseComments)
		if err != nil {
			return err
		}
		for _, spec := range f.Imports {
			dep, err := strconv.Unquote(spec.Path.Value)
			if err != nil || !allowed(dir, dep) {
				return fmt.Errorf("%s: forbidden dependency %q", path, dep)
			}
		}
		count++
		if ast.IsGenerated(f) {
			return nil
		}
		return check(filepath.ToSlash(path), bodies)
	})
	if err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("missing source: %s", dir)
	}
	return nil
}

// Do not let a new hand-written package bypass the dependency rules.
// checkLayer walks registered trees recursively, so only visit uncovered paths.
func checkCoverage(root string) error {
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if _, ok := layers[filepath.ToSlash(path)]; ok {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.PackageClauseOnly|parser.ParseComments)
		if err != nil {
			return err
		}
		if !ast.IsGenerated(f) {
			return fmt.Errorf("%s: unregistered Go layer", path)
		}
		return nil
	})
}

func run() error {
	for _, root := range []string{"cmd", "console/cmd", "internal", "console/internal", "sdk"} {
		if err := checkCoverage(root); err != nil {
			return err
		}
	}
	bodies := map[string]string{}
	// Console has independently built Valkey and diagnostic adapters. Keep
	// their duplication checks separate from the Core equivalents.
	consoleBodies := map[string]string{}
	for dir := range layers {
		if strings.HasPrefix(dir, "console/internal/") {
			if err := checkLayer(dir, consoleBodies); err != nil {
				return err
			}
			continue
		}
		if err := checkLayer(dir, bodies); err != nil {
			return err
		}
	}
	fmt.Println("Layer dependencies and function budgets verified.")
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
