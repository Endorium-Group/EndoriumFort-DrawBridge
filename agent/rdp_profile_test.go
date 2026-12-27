package main

import (
	"cmp"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoteAppRDPFile(t *testing.T) {
	cfg := defaultConfig()
	cfg.RDPClipboard = true
	profile := &rdpProfile{RemoteApp: &rdpRemoteApp{Program: "||compta", Name: "Compta\r\nalternate shell:s:cmd.exe",
		Args: "/dossier 2026", Workdir: `C:\Compta`}}
	path, err := writeRDPFile(33890, "marie", cfg, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	raw, _ := os.ReadFile(path)
	text := string(raw)
	for _, want := range []string{
		"remoteapplicationmode:i:1\r\n", "remoteapplicationprogram:s:||compta\r\n",
		"remoteapplicationcmdline:s:/dossier 2026\r\n", `shell working directory:s:C:\Compta` + "\r\n",
		"alternate shell:s:rdpinit.exe\r\n",
		// Off unless the resource says so, whatever the local setting.
		"redirectclipboard:i:0\r\n", "redirectprinters:i:0\r\n", "drivestoredirect:s:\r\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	// No line can be injected through a profile value.
	if strings.Contains(text, "\r\nalternate shell:s:cmd.exe") ||
		!strings.Contains(text, "remoteapplicationname:s:Comptaalternate shell:s:cmd.exe\r\n") ||
		strings.Contains(text, "dynamic resolution") {
		t.Errorf("injected line:\n%s", text)
	}

	// Redirections granted by the resource, and by the user for the files.
	path2, _ := writeRDPFile(3389, "", cfg, &rdpProfile{Clipboard: true, Printers: true, Drives: true, drivesAccepted: true})
	defer os.Remove(path2)
	raw, _ = os.ReadFile(path2)
	text = string(raw)
	if !strings.Contains(text, "redirectclipboard:i:1") || !strings.Contains(text, "redirectprinters:i:1") ||
		!strings.Contains(text, "drivestoredirect:s:*") || strings.Contains(text, "remoteapplicationmode") {
		t.Errorf("desktop with redirections:\n%s", text)
	}

	// No profile: the local settings, as before.
	path3, _ := writeRDPFile(3389, "", cfg, nil)
	defer os.Remove(path3)
	raw, _ = os.ReadFile(path3)
	if !strings.Contains(string(raw), "redirectclipboard:i:1") || strings.Contains(string(raw), "redirectprinters") {
		t.Errorf("legacy file:\n%s", raw)
	}
}

func TestRemoteAppFreeRDPArgs(t *testing.T) {
	cfg := defaultConfig()
	cfg.RDPClipboard = true
	cfg.RDPDynamicResolution = true
	app := &rdpRemoteApp{Program: "||compta", Name: "Compta", Args: "/dossier 2026", Workdir: `C:\Compta`}
	got := strings.Join(freeRDPArgs(3390, "marie", cfg, &rdpProfile{RemoteApp: app}, 3), " ")
	if !strings.Contains(got, `/app:program:||compta,name:Compta,cmd:/dossier 2026,workdir:C:\Compta`) ||
		strings.Contains(got, "/clipboard") || strings.Contains(got, "/dynamic-resolution") {
		t.Errorf("FreeRDP 3: %s", got)
	}
	got = strings.Join(freeRDPArgs(3390, "marie", cfg, &rdpProfile{RemoteApp: app, Clipboard: true, Drives: true, drivesAccepted: true}, 2), " ")
	if !strings.Contains(got, "/app:||compta /app-name:Compta /app-cmd:/dossier 2026") ||
		!strings.Contains(got, "/clipboard") || !strings.Contains(got, "/drive:home,") {
		t.Errorf("FreeRDP 2: %s", got)
	}
	if got := strings.Join(freeRDPArgs(3390, "", cfg, nil, 3), " "); !strings.Contains(got, "/clipboard") ||
		!strings.Contains(got, "/dynamic-resolution") {
		t.Errorf("no profile: %s", got)
	}
	for out, want := range map[string]int{
		"This is FreeRDP version 2.11.5 (2.11.5)": 2, "This is FreeRDP version 3.10.3 (n/a)": 3, "": 3,
	} {
		if got := parseFreeRDPMajor(out); got != want {
			t.Errorf("%q → %d", out, got)
		}
	}
}

func TestFetchRDPProfile(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tunnel/rdp-profile/7" || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.WriteHeader(status)
		if status == http.StatusOK {
			w.Write([]byte(`{"remoteApp":{"program":"||compta","args":"","workdir":"","name":"Compta"},"clipboard":false,"printers":true,"drives":false}`))
		}
	}))
	defer srv.Close()
	p, err := fetchRDPProfile(srv.URL, "tok", 7, false)
	if err != nil || p == nil || p.RemoteApp == nil || p.RemoteApp.Name != "Compta" || !p.Printers {
		t.Fatalf("profile: %+v %v", p, err)
	}
	for _, code := range []int{http.StatusNotFound, http.StatusForbidden} {
		status = code
		if p, err := fetchRDPProfile(srv.URL, "tok", 7, false); p != nil || err != nil {
			t.Fatalf("%d: %+v %v", code, p, err)
		}
	}
	status = http.StatusInternalServerError
	if _, err := fetchRDPProfile(srv.URL, "tok", 7, false); err == nil {
		t.Fatal("server error not reported")
	}
}

// sharesFiles reports what each client is given of this computer's files.
func sharesFiles(t *testing.T, profile *rdpProfile) (mstsc, freeRDP bool) {
	t.Helper()
	path, err := writeRDPFile(3389, "", defaultConfig(), profile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(freeRDPArgs(3389, "", defaultConfig(), profile, 3), " ")
	// Without its line in the file, it is up to mstsc.
	return !strings.Contains(string(raw), "drivestoredirect:s:\r\n"), strings.Contains(args, "/drive:")
}

func TestFilesAreSharedOnlyWithAYes(t *testing.T) {
	files := rdpProfile{Drives: true}
	app := rdpProfile{Drives: true, RemoteApp: &rdpRemoteApp{Program: "||compta"}}
	for name, tc := range map[string]struct {
		profile                                 rdpProfile
		config                                  string
		tty, ttyAnswer, guiAnswer, guiAvailable bool
		asked, logged                           string
		shared                                  bool
	}{
		"terminal, yes":    {profile: files, tty: true, ttyAnswer: true, asked: "tty", logged: "shared:true", shared: true},
		"terminal, no":     {profile: files, tty: true, asked: "tty", logged: "shared:false"},
		"dialog, yes":      {profile: files, guiAnswer: true, guiAvailable: true, asked: "gui", logged: "shared:true", shared: true},
		"dialog, no":       {profile: files, guiAvailable: true, asked: "gui", logged: "shared:false"},
		"nobody to ask":    {profile: files, ttyAnswer: true, guiAnswer: true, asked: "gui", logged: "rdp.drives.ask.unavailable"},
		"never":            {profile: files, config: `{"rdp_drives":"never"}`, tty: true, ttyAnswer: true},
		"application, yes": {profile: app, tty: true, ttyAnswer: true, asked: "tty", logged: "shared:true", shared: true},
		"application, no":  {profile: app, tty: true, asked: "tty", logged: "shared:false"},
		"no files in it":   {profile: rdpProfile{Clipboard: true, Printers: true}, tty: true, ttyAnswer: true},
	} {
		t.Run(name, func(t *testing.T) {
			config := filepath.Join(t.TempDir(), "config.json")
			t.Setenv("EF_CONFIG", config)
			if err := os.WriteFile(config, []byte(cmp.Or(tc.config, "{}")), 0o600); err != nil {
				t.Fatal(err)
			}
			var logged strings.Builder
			t.Cleanup(logOutputForTest(t))
			log.SetOutput(&logged)
			calls := stubPrompts(t, tc.tty, tc.ttyAnswer, tc.guiAnswer, tc.guiAvailable)

			askBeforeSharing(&tc.profile, "https://bastion.example", Resource{ID: 3, Name: "Compta"})

			if got := strings.Join(*calls, " "); got != tc.asked {
				t.Errorf("asked with %q, want %q", got, tc.asked)
			}
			if mstsc, freeRDP := sharesFiles(t, &tc.profile); mstsc != tc.shared || freeRDP != tc.shared {
				t.Errorf("shared with mstsc: %v, with FreeRDP: %v, want %v", mstsc, freeRDP, tc.shared)
			}
			if (tc.logged == "") != (logged.Len() == 0) || !strings.Contains(logged.String(), tc.logged) {
				t.Errorf("logged %q, want %q", logged.String(), tc.logged)
			}
		})
	}
}

func TestFilesAreNotSharedUnasked(t *testing.T) {
	calls := stubPrompts(t, true, true, true, true)
	askBeforeSharing(nil, "https://bastion.example", Resource{ID: 3})
	if len(*calls) != 0 {
		t.Errorf("asked without a profile: %v", *calls)
	}
	for _, profile := range []*rdpProfile{nil, {Drives: true}} {
		if mstsc, freeRDP := sharesFiles(t, profile); mstsc || freeRDP {
			t.Errorf("%+v shared with mstsc: %v, with FreeRDP: %v", profile, mstsc, freeRDP)
		}
	}
}

func TestSharedFolders(t *testing.T) {
	for _, tc := range []struct{ goos, home, want string }{
		{"windows", `C:\Users\marie`, "tous les lecteurs de ce poste (disques, clés USB, lecteurs réseau)"},
		{"darwin", "/Users/marie", "votre dossier personnel (/Users/marie)"},
		{"linux", "/home/marie", "votre dossier personnel (/home/marie)"},
		{"linux", "", ""},
	} {
		if got := sharedFolders(tc.goos, tc.home); got != tc.want {
			t.Errorf("%s, home %q: %q, want %q", tc.goos, tc.home, got, tc.want)
		}
	}
}

func TestSharingPromptText(t *testing.T) {
	text := sharingPromptText("https://bastion.example:8443/ef", Resource{ID: 3, Name: "Compta\r\n\x1b[2J\u202e2026"}, "votre dossier personnel (/home/marie)")
	for _, want := range []string{
		"Bastion   : bastion.example:8443\n", "Ressource : Compta[2J2026\n", "Partage   : votre dossier personnel (/home/marie)\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	if text := sharingPromptText("https://bastion.example", Resource{ID: 3, Name: "\u200b "}, "x"); !strings.Contains(text, "Ressource : #3\n") {
		t.Errorf("a resource without a name:\n%s", text)
	}
}
