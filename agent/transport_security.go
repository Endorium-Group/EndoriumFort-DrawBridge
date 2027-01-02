package main

import (
	"fmt"
	"net/url"
	"os"
	"strings"
)

func warnIfInsecure(serverURL string) {
	if strings.HasPrefix(serverURL, "http://") {
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "⚠️  ATTENTION: Connexion non chiffrée (HTTP)")
		fmt.Fprintln(os.Stderr, "   Les credentials et tokens transitent en clair.")
		fmt.Fprintln(os.Stderr, "   Utilisez HTTPS en production.")
		fmt.Fprintln(os.Stderr, "")
	}
}

func warnTLSBypass() {
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "⚠️  ATTENTION: Vérification TLS désactivée (--insecure)")
	fmt.Fprintln(os.Stderr, "   Utiliser uniquement en environnement de test/lab.")
	fmt.Fprintln(os.Stderr, "")
}

func envBool(name string) bool {
	return parseBoolString(os.Getenv(name))
}

func parseBoolString(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func enforceTransportSecurity(serverURL string, insecureTLS bool, allowInsecureHTTP bool) error {
	server, err := normalizeServerURL(serverURL)
	if err != nil {
		return err
	}
	u, err := url.Parse(server)
	if err != nil {
		return fmt.Errorf("URL serveur invalide : %q", server)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme == "http" && !allowInsecureHTTP {
		return fmt.Errorf("transport HTTP refusé: utilisez HTTPS (ou EF_ALLOW_INSECURE_HTTP=1 / --allow-http en lab)")
	}
	if insecureTLS && scheme != "https" {
		return fmt.Errorf("--insecure requiert un endpoint HTTPS (pas HTTP)")
	}
	return nil
}

func zeroBytes(data []byte) {
	clear(data)
}
