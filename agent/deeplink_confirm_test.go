package main

import (
	"os"
	"strings"
	"testing"
)

func TestIsAffirmative(t *testing.T) {
	for _, s := range []string{"o", "O", "oui", "y", "YES", " yes "} {
		if !isAffirmative(s) {
			t.Errorf("isAffirmative(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "n", "non", "no", "nope", "x"} {
		if isAffirmative(s) {
			t.Errorf("isAffirmative(%q) = true, want false", s)
		}
	}
}

// stubPrompts replaces the prompt hooks and records which one was used.
func stubPrompts(t *testing.T, tty bool, ttyAnswer bool, guiAnswer, guiAvailable bool) *[]string {
	t.Helper()
	calls := &[]string{}
	oldTTY, oldAsk, oldGUI := stdinIsTerminal, ttyConfirm, guiConfirm
	t.Cleanup(func() { stdinIsTerminal, ttyConfirm, guiConfirm = oldTTY, oldAsk, oldGUI })
	stdinIsTerminal = func() bool { return tty }
	ttyConfirm = func(confirmation) bool { *calls = append(*calls, "tty"); return ttyAnswer }
	guiConfirm = func(string, confirmation) (bool, bool) {
		*calls = append(*calls, "gui")
		return guiAnswer, guiAvailable
	}
	return calls
}

func TestTerminalQuestionIsNoByDefault(t *testing.T) {
	stdin := os.Stdin
	t.Cleanup(func() { os.Stdin = stdin })
	for typed, want := range map[string]bool{"": false, "\n": false, "n\n": false, "oui\n": true} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.WriteString(typed); err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
		os.Stdin = r
		if got := ttyConfirm(confirmation{question: "Partager ces fichiers ?"}); got != want {
			t.Errorf("%q typed: %v, want %v", typed, got, want)
		}
		_ = r.Close()
	}
}

func TestConfirmDeepLinkDisabledSkipsForKnownServer(t *testing.T) {
	calls := stubPrompts(t, false, false, false, false)
	settings := defaultConfig()
	settings.DeepLinkConfirm = false
	if !confirmDeepLink(DeepLinkConfig{ResourceID: 3}, settings, true) {
		t.Fatal("disabled confirmation should allow a known server without prompting")
	}
	if len(*calls) != 0 {
		t.Fatalf("no prompt expected, got %v", *calls)
	}
}

func TestConfirmDeepLinkUnknownServerAlwaysAsks(t *testing.T) {
	calls := stubPrompts(t, true, false, false, false)
	settings := defaultConfig()
	settings.DeepLinkConfirm = false
	if confirmDeepLink(DeepLinkConfig{ResourceID: 3}, settings, false) {
		t.Fatal("a refused prompt must refuse")
	}
	if len(*calls) != 1 || (*calls)[0] != "tty" {
		t.Fatalf("unknown server must be confirmed even with deeplink.confirm=false, got %v", *calls)
	}
}

func TestConfirmDeepLinkWithoutTTYUsesDialog(t *testing.T) {
	calls := stubPrompts(t, false, false, true, true)
	if !confirmDeepLink(DeepLinkConfig{ResourceID: 3}, defaultConfig(), true) {
		t.Fatal("accepted dialog should allow")
	}
	if len(*calls) != 1 || (*calls)[0] != "gui" {
		t.Fatalf("expected the native dialog, got %v", *calls)
	}
}

func TestConfirmDeepLinkWithoutAnyPromptRefuses(t *testing.T) {
	stubPrompts(t, false, true, true, false)
	if confirmDeepLink(DeepLinkConfig{ResourceID: 3}, defaultConfig(), true) {
		t.Fatal("no terminal and no dialog must refuse (fail closed)")
	}
}

func TestDeepLinkPromptTextWarnsUnknownServer(t *testing.T) {
	cfg := DeepLinkConfig{ServerURL: "https://evil.example", ResourceID: 4, Protocol: "ssh", SSHUser: "root"}
	if txt := deepLinkPromptText(cfg, false); !strings.Contains(txt, "jamais été utilisé") || !strings.Contains(txt, "evil.example") {
		t.Fatalf("unknown-server warning missing: %s", txt)
	}
	if txt := deepLinkPromptText(cfg, true); strings.Contains(txt, "jamais été utilisé") {
		t.Fatalf("known server should not get the warning: %s", txt)
	}
}

func TestDeepLinkPromptTextSaysWhatOpens(t *testing.T) {
	const fromLink, saved = "celui qui a créé ce lien", "le vôtre, enregistré sur ce poste"
	for query, want := range map[string][]string{
		"connect?protocol=http&token=eft_x&redirect-url=http://127.0.0.1:40000/app": {
			"Compte    : " + fromLink, "Protocole : http", "Port local : 127.0.0.1:40000", "Page ouverte : http://127.0.0.1:40000/app\n",
		},
		"connect?token=eft_x": {"Protocole : (auto)", "Page ouverte : http://127.0.0.1:40000\n"},
		"connect?redirect-url=https://bastion.example/sessions%3Fa%3Db%26c%3D\u202e": {
			"Compte    : " + saved, "Page ouverte : https://bastion.example/sessions…\n",
		},
		"connect?redirect-url=https://bastion.example/%E2%80%AE%23/home": {"Page ouverte : https://bastion.example/%E2%80%AE…\n"},
		"connect?redirect-url=http://127.0.0.1:40000/" + strings.Repeat("a", 200) + "/fin": {
			"Page ouverte : http://127.0.0.1:40000/" + strings.Repeat("a", 34) + "…\n",
		},
		"connect?protocol=rdp&token=eft_x&rdp-user=marie" + strings.Repeat("+", 90) + "Serveur+:+bastion": {
			"Protocole : rdp", "Utilisateur : « marie Serveur : bastion »\n", "Port local : 127.0.0.1:40000", "-Page",
		},
		"connect?protocol=rdp&rdp-user=" + strings.Repeat("é", 58): {"Utilisateur : « " + strings.Repeat("é", 57) + "… »\n"},
		"connect?protocol=rdp&rdp-user=" + strings.Repeat("一", 30): {"Utilisateur : « " + strings.Repeat("一", 28) + "… »\n"},
		"connect?protocol=ssh&ssh-user=root&rdp-user=marie":        {"Protocole : ssh", "Utilisateur : « root »\n", "-Page"},
		// A name that no client gets.
		"connect?protocol=rdp&user=root&letter=Q":      {"-Utilisateur", "-Lecteur"},
		"connect?protocol=http&user=root&rdp-user=bob": {"-Utilisateur"},
		"drive?protocol=ssh&user=root&letter=q":        {"Lecteur   : Q:\n", "-Utilisateur"},

		"connect?server=https://bastion.example:8443/fort%2523":                     {"Serveur   : bastion.example:8443/fort%23\n"},
		"connect?server=https://s/" + strings.Repeat("-", 60):                       {"Serveur   : s/" + strings.Repeat("-", 55) + "…\n"},
		"connect?server=https://" + strings.Repeat("a", 100) + "/fort&protocol=ssh": {"Serveur   : " + strings.Repeat("a", 100) + "/…\n"},
		"connect?protocol=postgres&no-browser=1":                                    {"Port local : 127.0.0.1:40000", "-Page"},
		"drive?redirect-url=http%3A%2F%2F127.0.0.1%3A40000":                         {"Montage de lecteur demandé par", "Compte    : " + saved, "Port local", "-Protocole", "-Page", "-Lecteur"},
	} {
		cfg, err := parseDeepLink("endoriumfort://" + query + "&server=https%3A%2F%2Fbastion.example&resource=3&local-port=40000")
		if err != nil {
			t.Errorf("%s: %v", query, err)
			continue
		}
		if !strings.Contains(query, "server=") {
			want = append(want, "Serveur   : bastion.example\n")
		}
		text := deepLinkPromptText(cfg, true)
		for _, part := range append(want, "Ressource : #3\n") {
			absent := strings.HasPrefix(part, "-")
			if strings.Contains(text, strings.TrimPrefix(part, "-")) == absent {
				t.Errorf("%s: %q, absent %v\n%s", query, part, absent, text)
			}
		}
	}
}

func TestIsKnownServer(t *testing.T) {
	old := hasStoredCredential
	t.Cleanup(func() { hasStoredCredential = old })
	hasStoredCredential = func(s string) bool { return s == "https://logged.example" }

	settings := defaultConfig()
	settings.DeepLinkTrustedServers = []string{"https://trusted.example"}
	for server, want := range map[string]bool{
		"https://trusted.example/":     true,
		"https://TRUSTED.example:443":  true,
		"https://logged.example":       true,
		"https://evil.example":         false,
		"https://trusted.example:8443": false,
		"not a url":                    false,
	} {
		if got := isKnownServer(server, settings); got != want {
			t.Errorf("isKnownServer(%q) = %v, want %v", server, got, want)
		}
	}
}

func TestRememberTrustedServer(t *testing.T) {
	t.Setenv("EF_CONFIG", t.TempDir()+"/config.json")
	rememberTrustedServer("https://Bastion.example/")
	rememberTrustedServer("https://bastion.example")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.DeepLinkTrustedServers) != 1 || cfg.DeepLinkTrustedServers[0] != "https://bastion.example" {
		t.Fatalf("trusted servers = %v", cfg.DeepLinkTrustedServers)
	}
}
