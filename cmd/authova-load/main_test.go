package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateFixtureIsExclusive(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "fixture")
	if err := writeFixture(file, []byte("original")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("private mode required")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, link} {
		if writeFixture(path, []byte("replacement")) == nil {
			t.Fatal("reused existing path")
		}
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "original" {
		t.Fatal("existing fixture changed")
	}
}
