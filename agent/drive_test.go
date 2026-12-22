package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeBastion plays the bastion API and the file share service, as one origin.
type fakeBastion struct {
	mu          sync.Mutex
	tokens      int
	sessionGone bool
	terminated  bool
	seenAuth    []string // Authorization on WebDAV requests
	seenCookie  []string
	seenDest    []string
	renewBearer []string // Authorization sent when trading a ticket
}

func (f *fakeBastion) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer api-token" {
			http.Error(w, "unauthorized", 401)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["protocol"] != "fileshare" || body["resourceId"].(float64) != 5 {
			http.Error(w, "bad session", 400)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"id": 7})
	})
	mux.HandleFunc("POST /api/fileshare-dav/sessions/7/ticket", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		gone := f.sessionGone
		f.mu.Unlock()
		if gone {
			http.Error(w, "Session is no longer active", 409)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ticket": "signed-ticket"})
	})
	mux.HandleFunc("POST /api/sessions/7/terminate", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.terminated = true
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
	})
	mux.HandleFunc("POST /files/api/r/5/session", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.Header.Get("X-EF-Files") != "1" || body["mode"] != "token" || body["ticket"] != "signed-ticket" {
			http.Error(w, "bad ticket exchange", 401)
			return
		}
		f.mu.Lock()
		f.tokens++
		n := f.tokens
		f.renewBearer = append(f.renewBearer, r.Header.Get("Authorization"))
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{
			"token": "dav-" + string(rune('0'+n)), "davPath": "/files/dav/r/5/", "ttlSeconds": 900,
		})
	})
	mux.HandleFunc("/files/dav/r/5/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.seenAuth = append(f.seenAuth, r.Header.Get("Authorization"))
		f.seenCookie = append(f.seenCookie, r.Header.Get("Cookie"))
		f.seenDest = append(f.seenDest, r.Header.Get("Destination"))
		f.mu.Unlock()
		w.Header().Set("Set-Cookie", "leak=1")
		io.WriteString(w, r.Method+" "+r.URL.Path)
	})
	return mux
}

func newDriveFixture(t *testing.T) (*fakeBastion, *httptest.Server, *driveClient) {
	t.Helper()
	fake := &fakeBastion{}
	srv := httptest.NewServer(fake.handler(t))
	t.Cleanup(srv.Close)
	c := &driveClient{server: srv.URL, token: "api-token",
		resource: Resource{ID: 5, Name: "Compta", Protocol: "fileshare", Target: "drive", Port: 443}}
	if err := c.open(context.Background()); err != nil {
		t.Fatalf("open: %v", err)
	}
	return fake, srv, c
}

func TestDriveOpenAndRenew(t *testing.T) {
	fake, _, c := newDriveFixture(t)
	if c.sessionID != 7 || c.davToken != "dav-1" || c.davPath != "/files/dav/r/5/" {
		t.Fatalf("after open: %+v", c)
	}
	if err := c.renew(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c.davToken != "dav-2" {
		t.Fatalf("token not swapped: %s", c.davToken)
	}
	if fake.renewBearer[0] != "" || fake.renewBearer[1] != "Bearer dav-1" {
		t.Fatalf("renewal must name the token it replaces: %q", fake.renewBearer)
	}
	c.close(context.Background())
	if !fake.terminated {
		t.Fatal("close must end the bastion session")
	}
}

func TestDriveRefusesOtherProtocols(t *testing.T) {
	c := &driveClient{resource: Resource{ID: 3, Protocol: "ssh"}}
	if err := c.open(context.Background()); err == nil {
		t.Fatal("an SSH resource opened as a drive")
	}
}

func TestDriveProxy(t *testing.T) {
	fake, upstream, c := newDriveFixture(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	handler, err := c.proxy(addr)
	if err != nil {
		t.Fatal(err)
	}
	local := httptest.NewUnstartedServer(handler)
	local.Listener.Close()
	local.Listener = listener
	local.Start()
	defer local.Close()

	send := func(method, path string, headers map[string]string) (*http.Response, string) {
		req, _ := http.NewRequest(method, "http://"+addr+path, nil)
		for k, v := range headers {
			if k == "Host" {
				req.Host = v
				continue
			}
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp, string(body)
	}

	resp, body := send("PROPFIND", "/files/dav/r/5/Dossiers/", map[string]string{"Cookie": "ef_files=steal", "Authorization": "Bearer forged"})
	if resp.StatusCode != 200 || body != "PROPFIND /files/dav/r/5/Dossiers/" {
		t.Fatalf("proxied request: %d %q", resp.StatusCode, body)
	}
	if resp.Header.Get("Set-Cookie") != "" {
		t.Fatal("Set-Cookie must not reach the local client")
	}
	if fake.seenAuth[0] != "Bearer dav-1" || fake.seenCookie[0] != "" {
		t.Fatalf("upstream got Authorization %q Cookie %q", fake.seenAuth[0], fake.seenCookie[0])
	}

	send("MOVE", "/files/dav/r/5/a.txt", map[string]string{"Destination": "http://" + addr + "/files/dav/r/5/b.txt"})
	if want := upstream.URL + "/files/dav/r/5/b.txt"; fake.seenDest[1] != want {
		t.Fatalf("Destination %q, want %q", fake.seenDest[1], want)
	}

	if resp, _ := send("GET", "/files/dav/r/5/x", map[string]string{"Origin": "https://evil.example"}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("request from a web page: %d", resp.StatusCode)
	}
	if resp, _ := send("GET", "/files/dav/r/5/x", map[string]string{"Host": "evil.example"}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("DNS-rebinding host: %d", resp.StatusCode)
	}
	if resp, _ := send("GET", "/api/resources", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("path outside the drive: %d", resp.StatusCode)
	}
	if !strings.HasPrefix(c.localURL(addr), "http://127.0.0.1:") {
		t.Fatalf("local URL: %s", c.localURL(addr))
	}
}

func TestDriveKeepAliveStopsWhenSessionEnds(t *testing.T) {
	defer func(prev time.Duration) { driveMinRenew = prev }(driveMinRenew)
	driveMinRenew = 50 * time.Millisecond
	fake, _, c := newDriveFixture(t)
	fake.mu.Lock()
	fake.sessionGone = true
	fake.mu.Unlock()
	c.mu.Lock()
	c.expires = time.Now() // renew at the next tick
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := c.keepAlive(ctx, func(string, ...any) {})
	if !errors.Is(err, errDriveEnded) {
		t.Fatalf("keepAlive: %v, want errDriveEnded", err)
	}
}

func TestDriveMountPlans(t *testing.T) {
	url := "http://127.0.0.1:41000/files/dav/r/5/"
	win, err := driveMountPlan("windows", url, "Compta", "z", "")
	if err != nil || strings.Join(win.mount, " ") != "net use Z: "+url+" /persistent:no" {
		t.Fatalf("windows: %v %v", win.mount, err)
	}
	if auto, _ := driveMountPlan("windows", url, "Compta", "", ""); auto.mount[2] != "*" {
		t.Fatalf("windows auto letter: %v", auto.mount)
	}
	if _, err := driveMountPlan("windows", url, "Compta", "ZZ", ""); err == nil {
		t.Fatal("bad drive letter accepted")
	}
	mac, _ := driveMountPlan("darwin", url, "Compta / 2026", "", "/Users/marie")
	if mac.mkdir != "/Users/marie/EndoriumFort/Compta _ 2026" || mac.mount[0] != "mount_webdav" || mac.unmount[0] != "umount" {
		t.Fatalf("macOS: %+v", mac)
	}
	linux, _ := driveMountPlan("linux", url, "Compta", "", "")
	if strings.Join(linux.mount, " ") != "gio mount dav://127.0.0.1:41000/files/dav/r/5/" {
		t.Fatalf("linux: %v", linux.mount)
	}
	for _, name := range []string{"../..", "a/b\\c", ".hidden", ""} {
		if got := safeDriveName(name); strings.ContainsAny(got, "/\\") || strings.HasPrefix(got, ".") || got == "" {
			t.Fatalf("unsafe drive name %q -> %q", name, got)
		}
	}
}

func TestDeepLinkDriveAction(t *testing.T) {
	cfg, err := parseDeepLink("endoriumfort://drive?server=https%3A%2F%2Fbastion.example&resource=5&letter=Z")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Action != "drive" || cfg.ResourceID != 5 || cfg.DriveLetter != "Z" {
		t.Fatalf("drive deep link: %+v", cfg)
	}
	if _, err := parseDeepLink("endoriumfort://format?server=https%3A%2F%2Fbastion.example&resource=5"); err == nil {
		t.Fatal("unknown action accepted")
	}
}
