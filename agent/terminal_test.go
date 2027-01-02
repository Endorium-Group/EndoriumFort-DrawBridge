package main

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestIsSSHProtocol(t *testing.T) {
	cases := map[string]bool{
		"ssh":  true,
		"SSH":  true,
		" Ssh": true,
		"rdp":  false,
		"http": false,
		"":     false,
	}
	for in, want := range cases {
		if got := isSSHProtocol(in); got != want {
			t.Errorf("isSSHProtocol(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestSSHCommandArgs(t *testing.T) {
	if got := sshCommandArgs(8888, "root", ""); !reflect.DeepEqual(got, []string{"ssh", "-p", "8888", "--", "root@127.0.0.1"}) {
		t.Errorf("with user: got %v", got)
	}
	if got := sshCommandArgs(2222, "  ", ""); !reflect.DeepEqual(got, []string{"ssh", "-p", "2222", "--", "127.0.0.1"}) {
		t.Errorf("blank user: got %v", got)
	}
	if got := sshCommandArgs(2200, "admin", "endoriumfort-bastion-r3"); !reflect.DeepEqual(got, []string{"ssh", "-o", "HostKeyAlias=endoriumfort-bastion-r3", "-o", "StrictHostKeyChecking=accept-new", "-p", "2200", "--", "admin@127.0.0.1"}) {
		t.Errorf("with alias: got %v", got)
	}
}

func TestIsRDPProtocol(t *testing.T) {
	for in, want := range map[string]bool{"rdp": true, "RDP": true, " Rdp": true, "ssh": false, "": false} {
		if got := isRDPProtocol(in); got != want {
			t.Errorf("isRDPProtocol(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestWriteRDPFile(t *testing.T) {
	cfg := defaultConfig() // cert-policy=ignore, clipboard=true, dynres=true
	path, err := writeRDPFile(33890, "administrator", cfg, nil)
	if err != nil {
		t.Fatalf("writeRDPFile: %v", err)
	}
	defer os.Remove(path)
	if !strings.HasSuffix(path, ".rdp") {
		t.Errorf("expected .rdp suffix, got %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	content := string(data)
	for _, want := range []string{
		"full address:s:127.0.0.1:33890",
		"username:s:administrator",
		"prompt for credentials:i:1",
		"authentication level:i:0", // ignore
		"redirectclipboard:i:1",
		"dynamic resolution:i:1",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("rdp file missing %q; got:\n%s", want, content)
		}
	}

	// strict cert policy keeps the warning, clipboard off drops redirection.
	cfg.RDPCertPolicy = "strict"
	cfg.RDPClipboard = false
	cfg.RDPDynamicResolution = false
	path2, err := writeRDPFile(3389, "  ", cfg, nil)
	if err != nil {
		t.Fatalf("writeRDPFile strict: %v", err)
	}
	defer os.Remove(path2)
	content2 := string(mustRead(t, path2))
	if strings.Contains(content2, "username:s:") {
		t.Errorf("expected no username line for blank user; got:\n%s", content2)
	}
	if !strings.Contains(content2, "authentication level:i:2") {
		t.Errorf("strict should use auth level 2; got:\n%s", content2)
	}
	if !strings.Contains(content2, "redirectclipboard:i:0") {
		t.Errorf("clipboard off should be 0; got:\n%s", content2)
	}
	if strings.Contains(content2, "dynamic resolution") {
		t.Errorf("dynamic resolution should be absent; got:\n%s", content2)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

func TestFreeRDPArgs(t *testing.T) {
	cfg := defaultConfig() // ignore + clipboard + dynres
	got := freeRDPArgs(3390, "root", cfg, nil, 3)
	want := []string{"/v:127.0.0.1:3390", "/u:root", "/cert:ignore", "/clipboard", "/dynamic-resolution"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("default args: got %v want %v", got, want)
	}

	cfg.RDPCertPolicy = "strict"
	cfg.RDPClipboard = false
	cfg.RDPDynamicResolution = false
	got = freeRDPArgs(3390, "", cfg, nil, 3)
	if !reflect.DeepEqual(got, []string{"/v:127.0.0.1:3390"}) {
		t.Errorf("strict/no-options args: got %v", got)
	}

	cfg = defaultConfig()
	cfg.RDPCertPolicy = "tofu"
	got = freeRDPArgs(3390, "u", cfg, nil, 3)
	if !containsArg(got, "/cert:tofu") {
		t.Errorf("tofu policy missing /cert:tofu: %v", got)
	}
}

func containsArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func TestSSHHostKeyAlias(t *testing.T) {
	if got := sshHostKeyAlias("https://bastion.example:8443", 3); got != "endoriumfort-bastion.example-r3" {
		t.Errorf("host alias: got %q", got)
	}
	if got := sshHostKeyAlias("", 7); got != "endoriumfort-r7" {
		t.Errorf("empty server: got %q", got)
	}
}

func TestRemminaAddress(t *testing.T) {
	for user, want := range map[string]string{
		"":                   "rdp://127.0.0.1:3390",
		"marie":              "rdp://marie@127.0.0.1:3390",
		` CORP\Jean Dupont `: `rdp://CORP\Jean Dupont@127.0.0.1:3390`,
		"jérôme_k-2.ext":     "rdp://jérôme_k-2.ext@127.0.0.1:3390",
		"अनिता":              "rdp://अनिता@127.0.0.1:3390",
		"O'Brien (x) & y$":   "rdp://O'Brien (x) & y$@127.0.0.1:3390",
		// Remmina would read these as another host, a password or a title.
		"marie@corp.example":       "rdp://127.0.0.1:3390",
		"marie@host.example:3389/": "rdp://127.0.0.1:3390",
		"marie:secret":             "rdp://127.0.0.1:3390",
		"host.example%":            "rdp://127.0.0.1:3390",
		"host.example?a=b":         "rdp://127.0.0.1:3390",
		"host.example/":            "rdp://127.0.0.1:3390",
	} {
		if got := remminaAddress(3390, user); got != want {
			t.Errorf("%q: %s, want %s", user, got, want)
		}
	}
}
