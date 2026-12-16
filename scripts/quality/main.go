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

// Existing outliers may shrink, but cannot grow. New functions use the default.
type budget struct{ lines, score int }

var legacy = map[string]budget{
	"internal/application/identity_recovery.go.quarantineRecoveredApp":       {222, 61},
	"internal/application/passkey_login.go.FinishPasskeyLogin":               {143, 43},
	"internal/application/passkey_registration.go.FinishPasskeyRegistration": {167, 50},
	"internal/application/queries.go.ReadQuery":                              {113, 45},
	"internal/protocol/provider.go.ServeApp":                                 {110, 43},
	"internal/transport/account.go.account":                                  {165, 46},
	"internal/transport/federation.go.federationCallback":                    {207, 71},
	"internal/storage/sqlstore/codec_v1.go.decodePayload":                    {148, 48},
	"internal/storage/sqlstore/migrate.go.migrate":                           {120, 41},
	"internal/storage/sqlstore/rewrap.go.RewrapPage":                         {153, 48},
}

func isAppTx(expr ast.Expr, alias string) bool {
	switch t := expr.(type) {
	case *ast.Ident:
		return alias == "." && t.Name == "AppTx"
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		return ok && id.Name == alias && t.Sel.Name == "AppTx"
	case *ast.ParenExpr:
		return isAppTx(t.X, alias)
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
				if isAppTx(param.Type, portsAlias) {
					return fmt.Errorf("%s must use a narrow transaction interface", label)
				}
			}
		}
		lines := fs.Position(fn.End()).Line - fs.Position(fn.Pos()).Line + 1
		score := complexity(fn.Body)
		limit, ok := legacy[label]
		if !ok {
			limit = budget{180, 40}
		}
		if lines > limit.lines || score > limit.score {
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
	"internal/domain":             "",
	"internal/ports":              "domain",
	"internal/application":        "domain ports federation resource secure",
	"internal/protocol":           "application domain ports diagnostic secure",
	"internal/transport":          "application domain ports diagnostic federation observability protocol protojsoncompat resource secure securityevents valkeyconfig",
	"internal/storage/sqlstore":   "diagnostic domain ent migrations observability ports resource secure",
	"console/cmd/authova-console": "runtimehttp",
}

func allowed(layer, dep string) bool {
	const prefix = "github.com/carvebloom/authova/internal/"
	if (layer == "internal/domain" || layer == "internal/ports" || layer == "internal/application") && (dep == "database/sql" || strings.HasPrefix(dep, "entgo.io/") || strings.HasPrefix(dep, "github.com/go-sql-driver/")) {
		return false
	}
	if !strings.HasPrefix(dep, prefix) {
		return true
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(dep, prefix), "/")
	return layer == "internal/"+name || strings.HasPrefix(layer, "internal/"+name+"/") || strings.Contains(" "+layers[layer]+" ", " "+name+" ")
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
		if ast.IsGenerated(f) {
			return nil
		}
		count++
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
func run() error {
	bodies := map[string]string{}
	for dir := range layers {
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
