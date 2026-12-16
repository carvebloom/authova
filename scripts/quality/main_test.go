package main

import (
	"go/parser"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBudgets(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ name, source, problem string }{
		{"small", "func f() {if true{return}}", ""},
		{"complex", "func f(){" + strings.Repeat("if true {return}\n", 40) + "}", "exceeds budget"},
		{"long", "func f(){" + strings.Repeat("println(1)\n", 180) + "}", "exceeds budget"},
		{"clone", "func f(){" + strings.Repeat("println(1)\n", 25) + "}\nfunc g(){" + strings.Repeat("println(1)\n", 25) + "}", "duplicates"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(dir, tc.name+".go")
			if err := os.WriteFile(file, []byte("package fixture\n"+tc.source), 0600); err != nil {
				t.Fatal(err)
			}
			err := check(file, map[string]string{})
			if tc.problem == "" && err != nil || tc.problem != "" && (err == nil || !strings.Contains(err.Error(), tc.problem)) {
				t.Fatalf("unexpected check result %v", err)
			}
		})
	}
}

func TestDependencyRules(t *testing.T) {
	const prefix = "github.com/carvebloom/authova/internal/"
	for _, tc := range []struct {
		layer, dep string
		want       bool
	}{
		{"internal/domain", prefix + "application/sub", false},
		{"internal/application", prefix + "ports", true},
		{"internal/application", "database/sql", false},
		{"internal/protocol", prefix + "storage/sqlstore", false},
		{"internal/storage/sqlstore", prefix + "ent/user", true},
		{"internal/storage/sqlstore", prefix + "application", false},
		{"internal/transport", prefix + "protocol", true},
		{"console/cmd/authova-console", prefix + "domain", false},
	} {
		if allowed(tc.layer, tc.dep) != tc.want {
			t.Errorf("%s -> %s", tc.layer, tc.dep)
		}
	}
}

func TestWideTransaction(t *testing.T) {
	for source, want := range map[string]bool{"tx.AppTx": true, "(tx.AppTx)": true, "func(tx.AppTx)error": false, "userReader": false, "other.AppTx": false} {
		expr, err := parser.ParseExpr(source)
		if err != nil || isAppTx(expr, "tx") != want {
			t.Errorf("unexpected result for %s", source)
		}
	}
}
