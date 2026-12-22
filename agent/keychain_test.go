package main

import (
	"strconv"
	"testing"
	"time"
)

// TestKeychainRoundTrip exercises the native secret store when one is available
// (macOS security / Linux secret-tool). It uses a unique throwaway account and
// cleans it up, so it does not disturb real credentials.
func TestKeychainRoundTrip(t *testing.T) {
	if keychainKind() == "" {
		t.Skip("aucun trousseau natif (security/secret-tool) disponible")
	}
	account := "test-" + strconv.FormatInt(time.Now().UnixNano(), 10) + "@endoriumfort.invalid"
	const secret = "eft_keychain_roundtrip_secret"

	if err := keychainSave(account, secret); err != nil {
		t.Fatalf("keychainSave: %v", err)
	}
	t.Cleanup(func() { _ = keychainDelete(account) })

	got, err := keychainLoad(account)
	if err != nil {
		t.Fatalf("keychainLoad: %v", err)
	}
	if got != secret {
		t.Fatalf("keychainLoad = %q, want %q", got, secret)
	}

	if err := keychainDelete(account); err != nil {
		t.Fatalf("keychainDelete: %v", err)
	}
	if _, err := keychainLoad(account); err == nil {
		t.Fatal("expected a miss after delete")
	}
}
