package main

import (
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
