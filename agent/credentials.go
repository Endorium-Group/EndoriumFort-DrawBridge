package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type storedCredential struct {
	Server string `json:"server"`
	Token  string `json:"token"`
}

// Include the base path in the credential scope. Only equivalent host spelling,
// default ports and trailing slashes are normalized; other endpoints stay distinct.
func normalizeServerURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("URL serveur invalide")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.Opaque != "" {
		return "", fmt.Errorf("URL serveur invalide : adresse HTTP(S) absolue requise")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("URL serveur invalide : identifiants, query et fragment interdits")
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("port serveur invalide")
		}
		port = strconv.Itoa(n)
		if (u.Scheme == "https" && n == 443) || (u.Scheme == "http" && n == 80) {
			port = ""
		}
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return u.Scheme + "://" + host + strings.TrimRight(u.EscapedPath(), "/"), nil
}

func tokenFilePath() string {
	home, _ := os.UserHomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".endoriumfort_token")
}

func readStoredToken(path, serverURL string) (string, error) {
	server, err := normalizeServerURL(serverURL)
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", fmt.Errorf("home directory introuvable")
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if err := validateCredentialFile(st); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	data, err = unprotectCredential(data)
	if err != nil {
		return "", err
	}
	defer zeroBytes(data)
	var credential storedCredential
	if json.Unmarshal(data, &credential) != nil || credential.Server == "" || strings.TrimSpace(credential.Token) == "" {
		return "", fmt.Errorf("token ancien ou invalide, sans association serveur : reconnectez-vous avec login --server")
	}
	storedServer, err := normalizeServerURL(credential.Server)
	if err != nil || storedServer != server {
		return "", fmt.Errorf("token enregistré pour un autre serveur : reconnectez-vous avec login --server")
	}
	return strings.TrimSpace(credential.Token), nil
}

// saveTokenSecure stores the token in the native keychain when available,
// falling back to the DPAPI/permission-protected file. It returns a short
// human description of where the token landed.
func saveTokenSecure(serverURL, token string) (string, error) {
	server, err := normalizeServerURL(serverURL)
	if err != nil {
		return "", err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", fmt.Errorf("token vide")
	}
	if keychainKind() != "" {
		if err := keychainSave(server, token); err == nil {
			// Drop any stale file token so lookups are unambiguous.
			if p := tokenFilePath(); p != "" {
				if _, readErr := readStoredToken(p, serverURL); readErr == nil {
					_ = os.Remove(p)
				}
			}
			return "trousseau système", nil
		} else {
			logEvent("warn", "credential.keychain.save.failed", map[string]interface{}{"error": err.Error()})
		}
	}
	if err := writeStoredToken(tokenFilePath(), server, token); err != nil {
		return "", err
	}
	return tokenFilePath(), nil
}

// loadStoredToken reads the token for a server from the keychain, then the file.
func loadStoredToken(serverURL string) (string, error) {
	server, err := normalizeServerURL(serverURL)
	if err != nil {
		return "", err
	}
	if keychainKind() != "" {
		if tok, kcErr := keychainLoad(server); kcErr == nil && strings.TrimSpace(tok) != "" {
			return strings.TrimSpace(tok), nil
		}
	}
	return readStoredToken(tokenFilePath(), serverURL)
}

// deleteStoredToken removes a server's token from the keychain and the file.
func deleteStoredToken(serverURL string) error {
	server, err := normalizeServerURL(serverURL)
	if err != nil {
		return err
	}
	var firstErr error
	if keychainKind() != "" {
		if err := keychainDelete(server); err != nil {
			firstErr = err
		}
	}
	// Only remove the file when it belongs to this server.
	if p := tokenFilePath(); p != "" {
		if _, readErr := readStoredToken(p, serverURL); readErr == nil {
			if err := os.Remove(p); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// Store the token and its scope together, replacing the previous record atomically.
func writeStoredToken(path, serverURL, token string) error {
	server, err := normalizeServerURL(serverURL)
	if err != nil {
		return err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return fmt.Errorf("token vide")
	}
	if path == "" {
		return fmt.Errorf("home directory introuvable")
	}
	data, err := json.Marshal(storedCredential{Server: server, Token: token})
	if err != nil {
		return err
	}
	defer zeroBytes(data)
	data, err = protectCredential(data)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".endoriumfort-token-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err = file.Write(data); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// Browser links and automatic retries may only use credentials with an explicit
// server binding. Never infer the scope of an environment token from the link.
func boundTokenFromSources(serverURL string) (string, error) {
	if token := strings.TrimSpace(os.Getenv("EF_TOKEN")); token != "" {
		binding := strings.TrimSpace(os.Getenv("EF_TOKEN_SERVER"))
		if binding == "" {
			return "", fmt.Errorf("EF_TOKEN_SERVER requis pour utiliser EF_TOKEN depuis un lien ou un renouvellement automatique")
		}
		server, err := normalizeServerURL(serverURL)
		if err != nil {
			return "", err
		}
		boundServer, err := normalizeServerURL(binding)
		if err != nil || boundServer != server {
			return "", fmt.Errorf("EF_TOKEN est associé à un autre serveur")
		}
		return token, nil
	}
	return loadStoredToken(serverURL)
}

func resolveCLIToken(serverURL, explicitToken string) (string, error) {
	if token := strings.TrimSpace(explicitToken); token != "" {
		return token, nil
	}
	// In a direct CLI command the operator explicitly chooses the destination.
	// Preserve unbound EF_TOKEN usage there, but honor a binding when configured.
	if token := strings.TrimSpace(os.Getenv("EF_TOKEN")); token != "" && strings.TrimSpace(os.Getenv("EF_TOKEN_SERVER")) == "" {
		return token, nil
	}
	return boundTokenFromSources(serverURL)
}

func validateDeepLinkSecurity(cfg DeepLinkConfig) error {
	if cfg.InsecureTLS || cfg.AllowHTTP {
		return fmt.Errorf("un lien ne peut pas désactiver TLS : utilisez les commandes CLI pour le mode laboratoire")
	}
	return enforceTransportSecurity(cfg.ServerURL, false, false)
}

func resolveDeepLinkToken(cfg DeepLinkConfig) (string, error) {
	if err := validateDeepLinkSecurity(cfg); err != nil {
		return "", err
	}
	if token := strings.TrimSpace(cfg.Token); token != "" {
		return token, nil
	}
	return boundTokenFromSources(cfg.ServerURL)
}
