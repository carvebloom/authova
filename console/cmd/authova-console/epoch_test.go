package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestConsoleFailoverEpoch(t *testing.T) {
	b := &bff{key: make([]byte, 32), epochFile: filepath.Join(t.TempDir(), "epoch")}
	if _, err := b.crypt(nil, true); err == nil {
		t.Fatal("missing epoch")
	}
	write := func(raw []byte) {
		if err := os.WriteFile(b.epochFile, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(bytes.Repeat([]byte("z"), 80))
	if _, err := b.crypt(nil, true); err == nil {
		t.Fatal("malformed epoch")
	}
	write(bytes.Repeat([]byte("a"), 80))
	raw, err := b.crypt([]byte("session"), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.crypt(raw, false); err != nil {
		t.Fatal(err)
	}
	write(bytes.Repeat([]byte("b"), 80))
	if _, err = b.crypt(raw, false); !errors.Is(err, errSessionMissing) {
		t.Fatal("stale session accepted")
	}
}
