package main

import (
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Local surfaces of the agent (END-180).

func TestWriteRDPFileUserCannotAddLines(t *testing.T) {
	path, err := writeRDPFile(3389, "alice\r\ndrivestoredirect:s:*\r\nalternate shell:s:cmd.exe", Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\r\n") {
		if strings.HasPrefix(line, "drivestoredirect:") || strings.HasPrefix(line, "alternate shell:") {
			t.Fatalf("injected line %q in\n%s", line, raw)
		}
	}
	if !strings.Contains(string(raw), "username:s:alicedrivestoredirect:s:*alternate shell:s:cmd.exe\r\n") {
		t.Fatalf("user name not kept on one line:\n%s", raw)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("mode: %v %v", info, err)
		}
	}
}

func TestFreeRDPArgsCleanUser(t *testing.T) {
	args := freeRDPArgs(3389, "bob\n/drive:all,/", Config{}, nil, 3)
	for _, a := range args {
		if strings.ContainsAny(a, "\r\n") || a == "/drive:all,/" {
			t.Fatalf("argument %q", a)
		}
	}
}

func TestSweepRDPFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := filepath.Join(dir, "endoriumfort-old.rdp")
	fresh := filepath.Join(dir, "endoriumfort-fresh.rdp")
	other := filepath.Join(dir, "someone-else.rdp")
	for _, p := range []string{old, fresh, other} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := now.Add(-2 * rdpFileMaxAge)
	for _, p := range []string{old, other} {
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
	}
	sweepRDPFiles(dir, now)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("an old .rdp file was kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("a fresh .rdp file (still being read) was removed")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("a file that is not the agent's was removed")
	}
}

func TestRedactURL(t *testing.T) {
	in := "endoriumfort://connect?server=https%3A%2F%2Fb.example&token=eft_SECRET&resource-id=4&ticket=T1&Code=AB"
	got := redactURL(in)
	for _, secret := range []string{"eft_SECRET", "T1", "Code=AB"} {
		if strings.Contains(got, secret) {
			t.Fatalf("%q kept in %q", secret, got)
		}
	}
	if !strings.Contains(got, "resource-id=4") || !strings.Contains(got, "server=") {
		t.Fatalf("useful fields lost: %q", got)
	}
	if got := redactURL("https://user:pw@host/x"); strings.Contains(got, "pw") {
		t.Fatalf("password kept: %q", got)
	}
	if got := redactURL("http://[::1%zz"); strings.Contains(got, "zz") {
		t.Fatalf("unparsable URL logged: %q", got)
	}
}

func TestBuildWSURLKeepsServerPrefix(t *testing.T) {
	cases := map[string]string{
		"https://bastion.example.com":            "wss://bastion.example.com/ws/tunnel",
		"https://bastion.example.com/":           "wss://bastion.example.com/ws/tunnel",
		"https://example.com/bastion":            "wss://example.com/bastion/ws/tunnel",
		"https://example.com/bastion/":           "wss://example.com/bastion/ws/tunnel",
		"http://10.0.0.1:8080/ef":                "ws://10.0.0.1:8080/ef/ws/tunnel",
		"https://example.com/a%20b/endoriumfort": "wss://example.com/a%20b/endoriumfort/ws/tunnel",
	}
	for server, want := range cases {
		got, err := url.Parse(buildWSURL(server, 7, "tk"))
		if err != nil {
			t.Fatal(err)
		}
		q := got.Query()
		got.RawQuery = ""
		if got.String() != want || q.Get("resource_id") != "7" || q.Get("ticket") != "tk" {
			t.Errorf("%s: %s ?%s, want %s", server, got, q.Encode(), want)
		}
	}
}

func TestWSDialerUsesProxy(t *testing.T) {
	// http.ProxyFromEnvironment reads the environment once per process, so
	// the test checks the hook is set rather than a value of HTTPS_PROXY.
	if wsDialer(false).Proxy == nil {
		t.Fatal("tunnel WebSocket ignores HTTP(S)_PROXY")
	}
}

func TestSecurityAddLine(t *testing.T) {
	line, err := securityAddLine("https://b.example", "eft_abc-123.XYZ")
	if err != nil || !strings.Contains(line, `-w "eft_abc-123.XYZ"`) || strings.Contains(line, " -A ") || !strings.HasSuffix(line, "\n") {
		t.Fatalf("%q %v", line, err)
	}
	for _, bad := range []string{`a"b`, `a\b`, "a\nb", ""} {
		if _, err := securityAddLine("acct", bad); err == nil {
			t.Errorf("secret %q accepted", bad)
		}
		if _, err := securityAddLine(bad, "secret"); err == nil {
			t.Errorf("account %q accepted", bad)
		}
	}
}

func TestLogFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix permission bits")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := defaultLogDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent.log"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := logOutputForTest(t)
	setupFileLogging()
	defer out()
	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "agent.log"): 0o600} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s: %v %v, want %o", path, info, err, want)
		}
	}
}

// logOutputForTest restores the standard logger's output after a test that
// calls setupFileLogging.
func logOutputForTest(t *testing.T) func() {
	t.Helper()
	prev := log.Writer()
	return func() { log.SetOutput(prev) }
}
