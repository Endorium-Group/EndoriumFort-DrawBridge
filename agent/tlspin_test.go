package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"testing"
	"time"
)

func testCert(t *testing.T) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestParsePins(t *testing.T) {
	got := parsePins(" a, b ,,c ")
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Errorf("parsePins = %v", got)
	}
	if len(parsePins("   ")) != 0 {
		t.Error("blank should yield no pins")
	}
}

func TestValidateTLSPins(t *testing.T) {
	valid := base64.StdEncoding.EncodeToString(make([]byte, 32))
	if err := validateTLSPins(valid); err != nil {
		t.Errorf("valid pin rejected: %v", err)
	}
	if err := validateTLSPins(valid + "," + valid); err != nil {
		t.Errorf("valid pin list rejected: %v", err)
	}
	if err := validateTLSPins(base64.StdEncoding.EncodeToString(make([]byte, 16))); err == nil {
		t.Error("wrong-length pin should be rejected")
	}
	if err := validateTLSPins("not-base64!!"); err == nil {
		t.Error("non-base64 pin should be rejected")
	}
	if err := validateTLSPins(""); err == nil {
		t.Error("empty should be an error at this level")
	}
}

func TestCheckPins(t *testing.T) {
	cert := testCert(t)
	pin := spkiPin(cert)
	certs := []*x509.Certificate{cert}

	// No pins configured: always allowed.
	if err := checkPins(nil, certs); err != nil {
		t.Errorf("no pins should pass: %v", err)
	}
	// Matching pin passes.
	if err := checkPins([]string{pin}, certs); err != nil {
		t.Errorf("matching pin should pass: %v", err)
	}
	// Matching among several passes.
	other := base64.StdEncoding.EncodeToString(make([]byte, 32))
	if err := checkPins([]string{other, pin}, certs); err != nil {
		t.Errorf("matching among several should pass: %v", err)
	}
	// Wrong pin fails.
	if err := checkPins([]string{other}, certs); err == nil {
		t.Error("wrong pin should fail")
	}
	// Pin set but no cert fails.
	if err := checkPins([]string{pin}, nil); err == nil {
		t.Error("no cert with pin set should fail")
	}
}

func TestTLSPinHostPort(t *testing.T) {
	cases := map[string]string{
		"bastion.example":         "bastion.example:443",
		"https://bastion.example": "bastion.example:443",
		"https://bastion:8443":    "bastion:8443",
	}
	for in, want := range cases {
		got, err := tlsPinHostPort(in)
		if err != nil || got != want {
			t.Errorf("tlsPinHostPort(%q) = (%q,%v), want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "http://insecure"} {
		if _, err := tlsPinHostPort(bad); err == nil {
			t.Errorf("tlsPinHostPort(%q) should error", bad)
		}
	}
}
