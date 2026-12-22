package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsCredentialEncryption(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	const server = "https://private-bastion.example"
	const token = "eft_secret_windows_dpapi_test"
	if err := writeStoredToken(path, server, token); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte(credentialDPAPIPrefix)) {
		t.Fatal("missing DPAPI format marker")
	}
	for _, secret := range []string{token, server} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatal("credential written in plaintext")
		}
	}
	got, err := readStoredToken(path, server)
	if err != nil || got != token {
		t.Fatalf("roundtrip failed: %v", err)
	}
	// Exercise the incompatible Unix mode bits that used to reject Windows files.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 == 0 {
		t.Fatal("expected Windows synthetic permissions")
	}
	data[len(data)-1] ^= 0xff
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readStoredToken(path, server); err == nil {
		t.Fatal("accepted corrupted credential")
	}
}

func TestWindowsCredentialRejectsUnprotectedAndMalformedData(t *testing.T) {
	for _, data := range []string{"", `{"server":"https://bastion.example","token":"secret"}`, credentialDPAPIPrefix, credentialDPAPIPrefix + "invalid"} {
		if _, err := unprotectCredential([]byte(data)); err == nil {
			t.Fatal("accepted unprotected or malformed data")
		}
	}
}
