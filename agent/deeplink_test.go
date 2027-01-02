package main

import (
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

func TestParseDeepLinkValid(t *testing.T) {
	raw := "endoriumfort://connect?server=https%3A%2F%2Fendorium.space&token=eft_demo&resource=2&local-port=35739&redirect-url=https%3A%2F%2F127.0.0.1%3A%7B%7BLOCAL_PORT%7D%7D%2F"
	cfg, err := parseDeepLink(raw)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if cfg.ServerURL != "https://endorium.space" {
		t.Fatalf("unexpected server: %s", cfg.ServerURL)
	}
	if cfg.Token != "eft_demo" {
		t.Fatalf("unexpected token: %s", cfg.Token)
	}
	if cfg.ResourceID != 2 {
		t.Fatalf("unexpected resource id: %d", cfg.ResourceID)
	}
	if cfg.LocalPort != 35739 {
		t.Fatalf("unexpected local port: %d", cfg.LocalPort)
	}
}

func TestParseDeepLinkRejectsInvalidScheme(t *testing.T) {
	_, err := parseDeepLink("https://endorium.space")
	if err == nil {
		t.Fatal("expected error for invalid scheme")
	}
}

func TestParseDeepLinkNoBrowserFlag(t *testing.T) {
	raw := "endoriumfort://connect?server=https%3A%2F%2Fendorium.space&resource=7&local-port=3390&no-browser=1"
	cfg, err := parseDeepLink(raw)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !cfg.NoBrowser {
		t.Fatal("expected NoBrowser=true")
	}
}

func TestBuildRedirectURLTemplate(t *testing.T) {
	cfg := DeepLinkConfig{
		ServerURL:   "https://endorium.space",
		ResourceID:  12,
		LocalPort:   41000,
		RedirectURL: "https://example.local/open?rid={{RESOURCE_ID}}&port={{LOCAL_PORT}}&srv={{SERVER_URL}}",
	}
	out := buildRedirectURL(cfg)
	if !strings.Contains(out, "rid=12") {
		t.Fatalf("resource replacement missing: %s", out)
	}
	if !strings.Contains(out, "port=41000") {
		t.Fatalf("port replacement missing: %s", out)
	}
	if !strings.Contains(out, "srv=https://endorium.space") {
		t.Fatalf("server replacement missing: %s", out)
	}
}

func linkWith(extra string) string {
	return "endoriumfort://connect?server=https%3A%2F%2Fbastion.example&resource=3&local-port=40000&" + extra
}

func TestParseDeepLinkRejectsInjectedSSHUser(t *testing.T) {
	for _, user := range []string{
		"-oProxyCommand%3Dcalc%20x", "a%3Bcurl%20evil%7Csh", "a%24(id)", "a%26calc", "a%60id%60", "a%20b",
	} {
		if _, err := parseDeepLink(linkWith("protocol=ssh&ssh-user=" + user)); err == nil {
			t.Errorf("ssh-user=%s accepted", user)
		}
	}
	cfg, err := parseDeepLink(linkWith("protocol=ssh&ssh-user=admin%40corp.local"))
	if err != nil || cfg.SSHUser != "admin@corp.local" {
		t.Fatalf("valid ssh user refused: %v %q", err, cfg.SSHUser)
	}
}

func TestParseDeepLinkRDPKeepsDirectoryUser(t *testing.T) {
	// The frontend sends user= and rdp-user= with the resource's account name.
	cfg, err := parseDeepLink(linkWith("protocol=rdp&user=Jean%20Dupont&rdp-user=Jean%20Dupont"))
	if err != nil {
		t.Fatalf("rdp link with a spaced user refused: %v", err)
	}
	if cfg.RDPUser != "Jean Dupont" || cfg.SSHUser != "" {
		t.Fatalf("rdp=%q ssh=%q", cfg.RDPUser, cfg.SSHUser)
	}
	for _, user := range []string{"a%0D%0Adrivestoredirect%3As%3A*", "a%E2%82%AC"} {
		if _, err := parseDeepLink(linkWith("protocol=rdp&rdp-user=" + user)); err == nil {
			t.Errorf("rdp-user=%s accepted", user)
		}
	}
}

func TestParseDeepLinkRedirect(t *testing.T) {
	allowed := []string{
		"redirect-url=http%3A%2F%2F127.0.0.1%3A40000",
		"redirect-url=http%3A%2F%2Flocalhost%3A40000%2Fapp%3Fx%3D1",
		"redirect-url=http%3A%2F%2F127.0.0.1%3A%7B%7BLOCAL_PORT%7D%7D%2F",
		"redirect-url=https%3A%2F%2Fbastion.example%2Fsessions",
		"",
	}
	for _, q := range allowed {
		if _, err := parseDeepLink(linkWith(q)); err != nil {
			t.Errorf("%s refused: %v", q, err)
		}
	}
	refused := []string{
		"redirect-url=file%3A%2F%2F%2FC%3A%2FWindows%2Fsystem32%2Fcalc.exe",
		"redirect-url=C%3A%5CWindows%5Csystem32%5Ccalc.exe",
		"redirect-url=smb%3A%2F%2Fevil.example%2Fshare",
		"redirect-url=http%3A%2F%2F127.0.0.1%3A40001",
		"redirect-url=https%3A%2F%2Fevil.example%2F",
		"redirect-url=http%3A%2F%2Fbastion.example%2F",
		"redirect-url=https%3A%2F%2Fbastion.example%3A8443%2F",
		"redirect-url=https%3A%2F%2Fuser%40127.0.0.1%3A40000%2F",
		"open=javascript%3Aalert(1)",
	}
	for _, q := range refused {
		if _, err := parseDeepLink(linkWith(q)); err == nil {
			t.Errorf("%s accepted", q)
		}
	}
}

func TestParseDeepLinkProtocol(t *testing.T) {
	for _, q := range []string{
		"", "protocol=", "protocol=ssh", "protocol=RDP", "proto=vnc", "protocol=http", "protocol=https",
		"protocol=tcp", "protocol=postgres", "protocol=agent",
	} {
		if _, err := parseDeepLink(linkWith(q)); err != nil {
			t.Errorf("%s refused: %v", q, err)
		}
	}
	for _, name := range []string{"telnet", "rdp2", "ssh\nUtilisateur : marie"} {
		_, err := parseDeepLink(linkWith("protocol=" + url.QueryEscape(name)))
		if err == nil || !strings.Contains(err.Error(), "protocole inconnu") || strings.Contains(err.Error(), "\n") {
			t.Errorf("protocol %q: %v", name, err)
		}
	}
	// Mounting a drive has no protocol.
	if _, err := parseDeepLink("endoriumfort://drive?server=https%3A%2F%2Fbastion.example&resource=5&protocol=webdav"); err != nil {
		t.Errorf("drive link refused: %v", err)
	}
}

func TestParseDeepLinkServerName(t *testing.T) {
	for _, server := range []string{
		"https://xn--bastin-r0a.example", "https://10.0.0.5:8443", "https://[2001:db8::1]:8443",
		"https://bastion_prod.lan/fort", "https://BASTION.example.", "https://" + strings.Repeat("a", 95) + ":8443",
	} {
		if _, err := parseDeepLink("endoriumfort://connect?resource=3&server=" + url.QueryEscape(server)); err != nil {
			t.Errorf("%s refused: %v", server, err)
		}
	}
	for _, server := range []string{
		"https://bast\u0456on.example", "https://basti\u00f3n.example", "https://bastion.example\u202e",
		"https://bastion.example,evil.example", "https://bastion.example(1)", "https://" + strings.Repeat("a", 96) + ":8443",
	} {
		_, err := parseDeepLink("endoriumfort://connect?resource=3&server=" + url.QueryEscape(server))
		if err == nil || !strings.Contains(err.Error(), "nom de serveur") {
			t.Errorf("%q: %v", server, err)
		}
	}
	if _, err := parseDeepLink("endoriumfort://connect?resource=3&server=https%3A%2F%2F%5Bfe80%3A%3A1%2525eth0%5D"); err == nil {
		t.Error("an address tied to a network card is accepted")
	}
}

func TestParseDeepLinkDriveLetter(t *testing.T) {
	for letter, ok := range map[string]bool{"": true, "Z": true, "q": true, "ZZ": false, "1": false, "é": false, "Z:": false} {
		_, err := parseDeepLink("endoriumfort://drive?server=https%3A%2F%2Fbastion.example&resource=3&letter=" + url.QueryEscape(letter))
		if (err == nil) != ok {
			t.Errorf("letter %q: %v", letter, err)
		}
	}
}

func TestParseDeepLinkIgnoresModes(t *testing.T) {
	plain, err := parseDeepLink(linkWith("protocol=ssh"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := parseDeepLink(linkWith("protocol=ssh&manage=1&tui=1")); err != nil || got != plain {
		t.Errorf("%+v, %v, want %+v", got, err, plain)
	}
}

func TestDeepLinkErrorsStayOnOneLine(t *testing.T) {
	for _, link := range []string{
		linkWith("resource_id=1") + "&resource=%1B%5B2J", // the first name wins
		"endoriumfort://connect?server=https%3A%2F%2Fbastion.example&resource=%1B%5B2J%0Aok",
		"endoriumfort:///%1B%5B2J%0Aok?resource=3",
		linkWith("redirect-url=" + url.QueryEscape("https://evil.example/\u009b2J\u202e")),
		linkWith("redirect-url=" + url.QueryEscape("file:///\u009b2J\u202e")),
		linkWith("local-port=%1B%5B2J"),
		linkWith("letter=%1B%5B2J"),
	} {
		_, err := parseDeepLink(link)
		if err == nil {
			continue
		}
		if strings.ContainsFunc(err.Error(), func(r rune) bool { return !unicode.IsPrint(r) }) {
			t.Errorf("%s: %q", link, err)
		}
	}
}

// The launcher is Swift: only its list of characters can be read here.
func TestMacLauncherLinkCharacters(t *testing.T) {
	source, err := os.ReadFile("packaging/macos/EndoriumFortAgentLauncher.swift")
	if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile(`charactersIn: "([^"]+)"`).FindSubmatch(source)
	if list == nil {
		t.Fatal("the launcher lists no characters")
	}
	accepted := func(link string) bool { return strings.Trim(link, string(list[1])) == "" }
	for _, link := range []string{
		"endoriumfort://connect?server=https%3A%2F%2Fendorium.space&resource=2&local-port=35739&token=eft_A-b.9*&redirect-url=http%3A%2F%2F127.0.0.1%3A%7B%7BLOCAL_PORT%7D%7D%2F",
		"endoriumfort://connect?server=https%3A%2F%2Fbastion.example%3A8443&resource=7&protocol=rdp&user=CORP%5CJean+Dupont&no-browser=1",
		"endoriumfort://drive?server=https://bastion.example/fort&resource=5&letter=Z",
	} {
		if !accepted(link) {
			t.Errorf("%s refused", link)
		}
	}
	for _, other := range "'\"\\!$`;|<>(){}[]#^,@ \t\n\r\x00\x1b\u00a0é" {
		if accepted("endoriumfort://connect?resource=2" + string(other)) {
			t.Errorf("%q accepted", other)
		}
	}
}
