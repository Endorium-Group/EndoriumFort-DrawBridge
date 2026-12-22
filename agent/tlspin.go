package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"log"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
)

// TLS certificate pinning binds the agent to a specific server public key,
// independent of the system trust store. The pin is the base64 SHA-256 of the
// certificate's SubjectPublicKeyInfo (SPKI) — the same value tools like
// `openssl` and browsers use — so it survives certificate renewal as long as the
// key is reused. Multiple pins (comma-separated) allow key rotation.

var (
	tlsPinsOnce  sync.Once
	tlsPinsCache []string
)

// parsePins splits a comma-separated pin list into trimmed, non-empty entries.
func parsePins(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// serverTLSPins returns the configured pins, loaded once per process.
func serverTLSPins() []string {
	tlsPinsOnce.Do(func() {
		cfg, _ := loadConfig()
		tlsPinsCache = parsePins(cfg.ServerTLSPin)
	})
	return tlsPinsCache
}

// spkiPin computes the base64 SHA-256 of a certificate's SPKI.
func spkiPin(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

// verifyPinnedConnection is a tls.Config.VerifyConnection callback. It is a
// no-op when no pin is configured, and otherwise requires the server leaf
// certificate's SPKI pin to match one of the configured pins. It runs even in
// insecure-TLS (lab) mode, so a pin still protects the connection.
func verifyPinnedConnection(cs tls.ConnectionState) error {
	return checkPins(serverTLSPins(), cs.PeerCertificates)
}

// checkPins is the pure pin-matching core: no-op when no pin is set, otherwise
// the leaf certificate's SPKI pin must match one of the configured pins.
func checkPins(pins []string, certs []*x509.Certificate) error {
	if len(pins) == 0 {
		return nil
	}
	if len(certs) == 0 {
		return fmt.Errorf("tls pinning : aucun certificat serveur présenté")
	}
	got := spkiPin(certs[0])
	for _, p := range pins {
		if subtle.ConstantTimeCompare([]byte(got), []byte(p)) == 1 {
			return nil
		}
	}
	return fmt.Errorf("tls pinning : empreinte serveur %s non autorisée", got)
}

// pinnedTLSConfig builds a client TLS config honoring the insecure flag and the
// configured pins.
func pinnedTLSConfig(insecure bool) *tls.Config {
	return &tls.Config{
		InsecureSkipVerify: insecure,
		VerifyConnection:   verifyPinnedConnection,
	}
}

// tlsPinHostPort derives a host:port to dial from a server URL/host, defaulting
// to port 443 (TLS). Pinning only applies to TLS servers.
func tlsPinHostPort(server string) (string, error) {
	server = strings.TrimSpace(server)
	if server == "" {
		return "", fmt.Errorf("serveur requis")
	}
	if !strings.Contains(server, "://") {
		server = "https://" + server
	}
	u, err := url.Parse(server)
	if err != nil {
		return "", fmt.Errorf("URL serveur invalide : %w", err)
	}
	if u.Scheme != "https" {
		return "", fmt.Errorf("le pinning ne s'applique qu'à https (schéma : %s)", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("hôte serveur manquant")
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(host, port), nil
}

// cmdPin connects to a server and prints its current SPKI pin so the user can
// configure certificate pinning. It intentionally does not verify the chain
// (it is reading the presented certificate, not trusting it).
func cmdPin(args []string) {
	if len(args) == 0 {
		log.Fatal("usage: endoriumfort-agent pin <server>")
	}
	addr, err := tlsPinHostPort(args[0])
	if err != nil {
		log.Fatalf("%v", err)
	}

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	conn, err := tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // reading the cert to compute its pin, not trusting it
	if err != nil {
		log.Fatalf("connexion TLS impossible (%s) : %v", addr, err)
	}
	defer conn.Close()

	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		log.Fatal("aucun certificat serveur présenté")
	}
	leaf := certs[0]
	pin := spkiPin(leaf)

	fmt.Printf("Serveur  : %s\n", addr)
	fmt.Printf("Sujet    : %s\n", leaf.Subject)
	fmt.Printf("Émetteur : %s\n", leaf.Issuer)
	fmt.Printf("Expire   : %s\n", leaf.NotAfter.Format(time.RFC3339))
	fmt.Printf("Pin SPKI (SHA-256) : %s\n\n", pin)
	fmt.Println("Pour l'épingler :")
	fmt.Printf("  endoriumfort-agent settings set server.tls-pin %s\n", pin)
}
