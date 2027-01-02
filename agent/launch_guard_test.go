package main

import (
	"strings"
	"testing"
)

func TestValidSSHLogin(t *testing.T) {
	for _, u := range []string{"", "root", "jean.dupont", "admin@corp.local", `CORP\admin`, "svc_backup-01"} {
		if !validSSHLogin(u) {
			t.Errorf("validSSHLogin(%q) = false, want true", u)
		}
	}
	for _, u := range []string{
		"-oProxyCommand=calc", "-oProxyCommand=id x", "a;id", "a$(id)", "a`id`", "a&calc", "a|b",
		"a b", "a'b", `a"b`, "a\nb", "a\r\nb", "é", strings.Repeat("a", 65),
	} {
		if validSSHLogin(u) {
			t.Errorf("validSSHLogin(%q) = true, want false", u)
		}
	}
}

func TestValidRDPLogin(t *testing.T) {
	for _, u := range []string{"", "Administrator", `CORP\Jean Dupont`, "jérôme@corp.local", "svc€", "Jean–Pierre"} {
		if !validRDPLogin(u) {
			t.Errorf("validRDPLogin(%q) = false, want true", u)
		}
	}
	for _, u := range []string{"a\r\ndrivestoredirect:s:*", "a\nb", "a\x00b", "a\u2028b", strings.Repeat("a", 257)} {
		if validRDPLogin(u) {
			t.Errorf("validRDPLogin(%q) = true, want false", u)
		}
	}
}

func TestValidLinkLogin(t *testing.T) {
	for _, u := range []string{"", "Administrator", `CORP\Jean Dupont`, "jérôme@corp.local", "Ἀθηνᾶ", "अनिता", "李雷・2", "O'Brien (ext) & fils$", "Caisse n°2", "o’brien", "Gal·la", "a" + strings.Repeat("\u0301", 6) + "b"} {
		if !validLinkLogin(u) {
			t.Errorf("validLinkLogin(%q) = false, want true", u)
		}
	}
	for _, u := range []string{
		"a\r\ndrivestoredirect:s:*", "a\nb", "a\x00b", "a\u2028b", strings.Repeat("a", 257),
		"a\u202eb", "a\u2066b", "a\u200bb", "a\u00adb", "a\u00a0b", "a\u009bb", "a\u3164b", "a\ufe0fb", "a\xffb",
		"a\u2800b", "a\U0001d159b", "a » b", "« a", "a⟫b", "a\u2e3bb", "a€", "a" + strings.Repeat("\u0301", 7) + "b",
	} {
		if validLinkLogin(u) {
			t.Errorf("validLinkLogin(%q) = true, want false", u)
		}
	}
}

func TestCheckLaunchArgs(t *testing.T) {
	if err := checkLaunchArgs(sshCommandArgs(2200, `CORP\admin`, sshHostKeyAlias("https://[::1]:8443", 3))); err != nil {
		t.Fatalf("built ssh args refused: %v", err)
	}
	for _, a := range []string{"a;b", "a b", "a&b", "a|b", "$(id)", "a'b", ""} {
		if checkLaunchArgs([]string{"ssh", a}) == nil {
			t.Errorf("checkLaunchArgs accepted %q", a)
		}
	}
}

func TestSSHHostKeyAliasSanitizesHost(t *testing.T) {
	// net/url accepts sub-delims such as ; & $ ( ) in a host name.
	got := sshHostKeyAlias("https://a;b&c$(d)", 2)
	if checkLaunchArgs([]string{"HostKeyAlias=" + got}) != nil {
		t.Fatalf("alias %q is not launch-safe", got)
	}
}

func TestOpenSSHTerminalRefusesUnsafeUser(t *testing.T) {
	if err := openSSHTerminal(2200, "-oProxyCommand=id x", "alias"); err == nil {
		t.Fatal("openSSHTerminal must refuse an option-like user")
	}
}

func TestOpenRDPClientRefusesLineBreak(t *testing.T) {
	if err := openRDPClient(3389, "a\r\nalternate shell:s:calc", nil); err == nil {
		t.Fatal("openRDPClient must refuse a user with a line break")
	}
}

func TestDarwinTerminalScriptQuotesWords(t *testing.T) {
	script := darwinTerminalScript([]string{"ssh", "-p", "2200", "--", "jérôme@127.0.0.1"})
	want := `do script "'ssh' '-p' '2200' '--' 'jérôme@127.0.0.1'"`
	if !strings.Contains(script, want) {
		t.Fatalf("script = %s\nwant it to contain %s", script, want)
	}
	if got := appleScriptString(`a"b\c`); got != `"a\"b\\c"` {
		t.Fatalf("appleScriptString = %s", got)
	}
	if got := shellQuote("it's"); got != `'it'\''s'` {
		t.Fatalf("shellQuote = %s", got)
	}
}
