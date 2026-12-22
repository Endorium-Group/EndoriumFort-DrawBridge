package main

import (
	"net/http"
	"net/http/httptest"
	"os"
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

	// Redirections granted by the resource.
	path2, _ := writeRDPFile(3389, "", cfg, &rdpProfile{Clipboard: true, Printers: true, Drives: true})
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
	got = strings.Join(freeRDPArgs(3390, "marie", cfg, &rdpProfile{RemoteApp: app, Clipboard: true, Drives: true}, 2), " ")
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
