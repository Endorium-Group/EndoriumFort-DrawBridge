//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoredTokenUnixPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	const server = "https://bastion.example"
	if err := writeStoredToken(path, server, "secret"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("unexpected mode: %v", info.Mode())
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readStoredToken(path, server); err == nil {
		t.Fatal("accepted world-readable token")
	}
	if _, err := readStoredToken(filepath.Dir(path), server); err == nil {
		t.Fatal("accepted directory")
	}
}
