// Command quality enforces structural budgets in the application and protocol layers.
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
	"internal/protocol/token_storage.go.requestToken":                        {131, 50},
}

func check(path string, bodies map[string]string) error {
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, path, nil, 0)
	if err != nil {
		return err
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		label := path + "." + fn.Name.Name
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

func run() error {
	bodies := map[string]string{}
	for _, dir := range []string{"internal/application", "internal/protocol"} {
		files, err := filepath.Glob(dir + "/*.go")
		if err != nil || len(files) == 0 {
			return fmt.Errorf("missing source: %s", dir)
		}
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			if err := check(path, bodies); err != nil {
				return err
			}
		}
	}
	fmt.Println("Application and protocol function budgets verified.")
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
