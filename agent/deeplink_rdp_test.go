//go:build !windows

package main

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// openDesktopLink runs a link to a resource that asks for the files of this
// computer, with answer to the question on them. It returns the questions and
// the arguments of the client.
func openDesktopLink(t *testing.T, tunnels *credentialTestServer, answer bool) (asked []confirmation, client string) {
	t.Helper()
	tunnelAPI := tunnels.handler()
	bastion := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/health":
			_, _ = w.Write([]byte(`{"version":"test"}`))
		case "/api/resources":
			_, _ = w.Write([]byte(`{"items":[{"id":2,"name":"Paie"},{"id":3,"name":"Compta"}]}`))
		case "/api/tunnel/rdp-profile/3":
			_, _ = w.Write([]byte(`{"drives":true}`))
		default:
			tunnelAPI.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(bastion.Close)
	previous := http.DefaultClient
	http.DefaultClient = bastion.Client()
	t.Cleanup(func() { http.DefaultClient = previous })
	t.Cleanup(func() { signal.Reset(os.Interrupt) })

	config := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("EF_CONFIG", config)
	settings := fmt.Sprintf(`{"deeplink_trusted_servers":[%q],"connection_retry_attempts":1,"autoclose_grace_seconds":0}`, bastion.URL)
	if err := os.WriteFile(config, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	port, err := allocateEphemeralPort()
	if err != nil {
		t.Fatal(err)
	}
	stubPrompts(t, true, true, false, false)
	ttyConfirm = func(c confirmation) bool {
		asked = append(asked, c)
		if len(asked) == 1 {
			return true
		}
		if conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			_ = conn.Close()
			t.Error("the tunnel is open while the question waits")
		}
		if tunnels.credentialCalls.Load() != 1 {
			t.Error("the answer has to come before the token of the link expires")
		}
		return answer
	}
	arguments := standInProgram(t, "xfreerdp", 0)

	runDeepLink(DeepLinkConfig{ServerURL: bastion.URL, Token: "eft_link", ResourceID: 3, LocalPort: port, Protocol: "rdp"})

	for range 50 {
		if raw, err := os.ReadFile(arguments); err == nil {
			return asked, string(raw)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("no client started")
	return nil, ""
}

func TestLinkAsksBeforeSharingFiles(t *testing.T) {
	for _, answer := range []bool{true, false} {
		t.Run(fmt.Sprint(answer), func(t *testing.T) {
			tunnels := &credentialTestServer{}
			asked, client := openDesktopLink(t, tunnels, answer)

			if len(asked) != 2 {
				t.Fatalf("%d questions, want the link then the files: %+v", len(asked), asked)
			}
			link, files := asked[0], asked[1]
			if link.question != "Ouvrir cette connexion ?" || link.yes != "Ouvrir" || link.no != "Refuser" {
				t.Errorf("question on the link: %+v", link)
			}
			if files.question != "Partager ces fichiers ?" || files.yes != "Partager" || files.no != "Ouvrir sans partager" {
				t.Errorf("question on the files: %+v", files)
			}
			if !strings.Contains(files.text, "127.0.0.1:") || !strings.Contains(files.text, "Compta") || !strings.Contains(files.text, homeDir()) {
				t.Errorf("bastion, resource or folder missing in\n%s", files.text)
			}
			if got := strings.Contains(client, "/drive:home,"+homeDir()+"\n"); got != answer {
				t.Errorf("answer %v, client started with\n%s", answer, client)
			}
			if tunnels.ticketWithCred.Load() == 0 || tunnels.ticketWithToken.Load() != 0 {
				t.Errorf("tickets: %d with the credential, %d with the token of the link", tunnels.ticketWithCred.Load(), tunnels.ticketWithToken.Load())
			}
		})
	}
}
