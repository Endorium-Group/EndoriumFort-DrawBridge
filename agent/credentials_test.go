package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStoredTokenIsBoundToServer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credential")
	if err := writeStoredToken(path, "https://BASTION.example:443/base/", "fake-token"); err != nil {
		t.Fatal(err)
	}
	for _, server := range []string{"https://bastion.example/base", "https://bastion.example:443/base/"} {
		token, err := readStoredToken(path, server)
		if err != nil || token != "fake-token" {
			t.Fatalf("equivalent server %q: token=%q err=%v", server, token, err)
		}
	}
	for _, server := range []string{
		"https://other.example/base", "https://sub.bastion.example/base",
		"https://bastion.example:8443/base", "http://bastion.example/base",
		"https://bastion.example/other", "https://bastion.example/base%2F",
	} {
		if token, err := readStoredToken(path, server); err == nil || token != "" {
			t.Errorf("credential escaped its scope for %q", server)
		}
	}
	if err := writeStoredToken(path, "https://second.example", "second-token"); err != nil {
		t.Fatal(err)
	}
	if token, err := readStoredToken(path, "https://second.example"); err != nil || token != "second-token" {
		t.Fatalf("credential replacement failed: %q, %v", token, err)
	}
	if token, err := readStoredToken(path, "https://bastion.example/base"); err == nil || token != "" {
		t.Fatal("replacement retained the previous server binding")
	}
}

func TestStoredTokenRejectsLegacyAndUnboundRecords(t *testing.T) {
	for _, data := range []string{"legacy-plaintext-token", `{"token":"fake-token"}`, `{"server":"https://bastion.example"}`, `{"server":"bad","token":"fake-token"}`} {
		path := filepath.Join(t.TempDir(), "credential")
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if token, err := readStoredToken(path, "https://bastion.example"); err == nil || token != "" {
			t.Errorf("accepted unbound/invalid record %q", data)
		}
	}
}

func TestInvalidCredentialDoesNotReplaceExistingRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credential")
	if err := writeStoredToken(path, "https://bastion.example", "original-token"); err != nil {
		t.Fatal(err)
	}
	if err := writeStoredToken(path, "https://other.example", " "); err == nil {
		t.Fatal("accepted empty token")
	}
	if token, err := readStoredToken(path, "https://bastion.example"); err != nil || token != "original-token" {
		t.Fatalf("invalid save changed the existing credential: %q, %v", token, err)
	}
}

func TestNormalizeServerURL(t *testing.T) {
	for raw, expected := range map[string]string{
		"https://EXAMPLE.com:443/": "https://example.com",
		"http://example.com:80/":   "http://example.com",
		"https://[::1]:8443/base/": "https://[::1]:8443/base",
		"https://[::1]:443/":       "https://[::1]",
	} {
		if got, err := normalizeServerURL(raw); err != nil || got != expected {
			t.Errorf("normalize %q = %q, %v; want %q", raw, got, err, expected)
		}
	}
	for _, raw := range []string{"", "example.com", "ftp://example.com", "https:///path", "https://user:pass@example.com", "https://example.com?query=1", "https://example.com#fragment", "https://example.com:99999"} {
		if _, err := normalizeServerURL(raw); err == nil {
			t.Errorf("accepted invalid server %q", raw)
		}
	}
}

func TestDeepLinkRejectsTransportOverrides(t *testing.T) {
	t.Setenv("EF_ALLOW_INSECURE_HTTP", "1")
	t.Setenv("EF_INSECURE_TLS", "1")
	for _, query := range []string{"insecure=1", "insecure_tls=true", "allow-http=1", "allow_http=yes"} {
		_, err := parseDeepLink("endoriumfort://connect?server=https%3A%2F%2Fbastion.example&resource=1&local-port=12345&" + query)
		if err == nil {
			t.Errorf("accepted link transport override %s", query)
		}
	}
	if _, err := parseDeepLink("endoriumfort://connect?server=http%3A%2F%2Fbastion.example&resource=1&local-port=12345"); err == nil {
		t.Fatal("environment lab settings weakened link transport security")
	}
	if err := enforceTransportSecurity("http://localhost:8080", false, true); err != nil {
		t.Fatalf("explicit CLI lab mode stopped working: %v", err)
	}
}

func TestDeepLinkEnvironmentTokenBinding(t *testing.T) {
	t.Setenv("EF_TOKEN", "environment-token")
	cfg := DeepLinkConfig{ServerURL: "https://bastion.example"}
	for _, binding := range []string{"", "https://other.example", "http://bastion.example", "https://bastion.example:8443"} {
		t.Setenv("EF_TOKEN_SERVER", binding)
		if token, err := resolveDeepLinkToken(cfg); err == nil || token != "" {
			t.Errorf("accepted environment token with binding %q", binding)
		}
	}
	t.Setenv("EF_TOKEN_SERVER", "https://BASTION.example:443/")
	if token, err := resolveDeepLinkToken(cfg); err != nil || token != "environment-token" {
		t.Fatalf("bound environment token rejected: %q, %v", token, err)
	}
	cfg.ServerURL = "https://other.example"
	cfg.Token = "explicit-link-token"
	if token, err := resolveDeepLinkToken(cfg); err != nil || token != cfg.Token {
		t.Fatalf("explicit token incorrectly replaced with ambient credentials: %q, %v", token, err)
	}
}

func TestRefreshCannotSubstituteForeignCredentials(t *testing.T) {
	t.Setenv("EF_TOKEN", "trusted-server-token")
	t.Setenv("EF_TOKEN_SERVER", "https://trusted.example")
	manager := newTunnelManager("https://untrusted.example", "explicit-link-token", false)
	if manager.refreshTokenFromSources() || manager.currentToken() != "explicit-link-token" {
		t.Fatal("automatic retry substituted credentials belonging to another server")
	}
	manager.serverURL = "https://trusted.example"
	if !manager.refreshTokenFromSources() || manager.currentToken() != "trusted-server-token" {
		t.Fatal("automatic retry failed to use correctly bound credentials")
	}
}

func TestDirectCLIPreservesExplicitEnvironmentUsage(t *testing.T) {
	t.Setenv("EF_TOKEN", "operator-token")
	t.Setenv("EF_TOKEN_SERVER", "")
	if token, err := resolveCLIToken("https://operator-chosen.example", ""); err != nil || token != "operator-token" {
		t.Fatalf("direct CLI rejected operator token: %q, %v", token, err)
	}
	t.Setenv("EF_TOKEN_SERVER", "https://trusted.example")
	if token, err := resolveCLIToken("https://other.example", ""); err == nil || token != "" {
		t.Fatal("CLI ignored configured environment token binding")
	}
}

func TestCredentialRequestsNeverFollowRedirects(t *testing.T) {
	var forwarded atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded.Add(1)
		fmt.Fprint(w, `{}`)
	}))
	defer destination.Close()
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A 307 would preserve login passwords as well as bearer headers.
		http.Redirect(w, r, destination.URL+"/capture", http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	previousClient := http.DefaultClient
	http.DefaultClient = source.Client()
	t.Cleanup(func() { http.DefaultClient = previousClient })
	for _, insecure := range []bool{false, true} {
		if _, _, err := apiLogin(source.URL, "fake-user", "fake-password", "", insecure); err == nil {
			t.Fatal("login accepted redirect")
		}
		if _, err := apiListResources(source.URL, "fake-token", insecure); err == nil {
			t.Fatal("resource request accepted redirect")
		}
		if _, err := apiIssueTunnelTicketContext(context.Background(), source.URL, "fake-token", 1, insecure); err == nil {
			t.Fatal("ticket request accepted redirect")
		}
	}
	if forwarded.Load() != 0 {
		t.Fatalf("forwarded %d credential-bearing requests", forwarded.Load())
	}
}

func TestDeepLinkRejectsForeignServerBeforeNetworking(t *testing.T) {
	if os.Getenv("EF_SECURITY_TEST_CHILD") == "1" {
		cfg, err := parseDeepLink(os.Getenv("EF_SECURITY_TEST_LINK"))
		if err != nil {
			t.Fatal(err)
		}
		runDeepLink(cfg)
		return
	}
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()
	t.Setenv("EF_TOKEN", "fake-sensitive-token")
	t.Setenv("EF_TOKEN_SERVER", "https://trusted.example")
	t.Setenv("EF_SECURITY_TEST_CHILD", "1")
	t.Setenv("EF_SECURITY_TEST_LINK", "endoriumfort://connect?server="+url.QueryEscape(server.URL)+"&resource=1&local-port=12345&no-browser=1")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDeepLinkRejectsForeignServerBeforeNetworking$")
	output, err := command.CombinedOutput()
	if ctx.Err() != nil || err == nil || !strings.Contains(string(output), "associé à un autre serveur") {
		t.Fatalf("link was not rejected before startup: err=%v output=%s", err, output)
	}
	if requests.Load() != 0 {
		t.Fatalf("untrusted server received %d requests", requests.Load())
	}
}

func TestTokenFileRoundtrip(t *testing.T) {
	homeEnv := "HOME"
	if runtime.GOOS == "windows" {
		homeEnv = "USERPROFILE"
	}
	t.Setenv(homeEnv, t.TempDir())
	const token = "eft_test_token"
	// Exercise the file backend directly so the round-trip is deterministic and
	// independent of any native keychain on the test host.
	path := tokenFilePath()
	if err := writeStoredToken(path, "https://bastion.example", token); err != nil {
		t.Fatalf("writeStoredToken failed: %v", err)
	}
	loaded, err := readStoredToken(path, "https://bastion.example")
	if err != nil {
		t.Fatalf("readStoredToken failed: %v", err)
	}
	if loaded != token {
		t.Fatalf("expected %q, got %q", token, loaded)
	}
}
