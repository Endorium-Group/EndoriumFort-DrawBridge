package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

const testTicketBody = `{"ticket":"t","proof":"p","challenge":"c","signingKeyId":"k","serverAttestation":"a","sourceIp":"127.0.0.1"}`

// credentialTestServer serves the credential + ticket routes and records how
// each ticket request authenticated itself.
type credentialTestServer struct {
	credentialCalls atomic.Int64
	ticketWithCred  atomic.Int64
	ticketWithToken atomic.Int64

	credentialStatus int  // status for /api/tunnel/credential
	rejectCredential bool // ticket route answers 401 to credential auth
}

func (s *credentialTestServer) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tunnel/credential":
			s.credentialCalls.Add(1)
			if s.credentialStatus != 0 && s.credentialStatus != http.StatusOK {
				w.WriteHeader(s.credentialStatus)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"credential": "eftc_test", "resourceId": 1,
				"expiresAt": "2099-01-01T00:00:00Z", "ttlSeconds": 43200,
			})
		case "/api/tunnel/ticket":
			if cred := r.Header.Get(headerTunnelCredential); cred != "" {
				s.ticketWithCred.Add(1)
				if s.rejectCredential {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if r.Header.Get("Authorization") != "" {
					http.Error(w, "credential request must not carry a bearer token", http.StatusBadRequest)
					return
				}
			} else {
				s.ticketWithToken.Add(1)
			}
			_, _ = w.Write([]byte(testTicketBody))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

// The agent must exchange its bootstrap token once, then authenticate every
// later ticket with the scoped credential — that is what keeps a long tunnel
// alive after the short-lived deep-link token expires.
func TestIssueTicketUsesCredentialAfterSingleExchange(t *testing.T) {
	srv := &credentialTestServer{}
	backend := httptest.NewServer(srv.handler())
	defer backend.Close()

	m := newTunnelManager(backend.URL, "bootstrap-token", false)
	for i := 0; i < 3; i++ {
		if _, err := m.issueTicket(context.Background(), 1); err != nil {
			t.Fatalf("issueTicket #%d: %v", i+1, err)
		}
	}

	if got := srv.credentialCalls.Load(); got != 1 {
		t.Fatalf("credential exchanged %d times, want exactly 1", got)
	}
	if got := srv.ticketWithCred.Load(); got != 3 {
		t.Fatalf("%d tickets used the credential, want 3", got)
	}
	if got := srv.ticketWithToken.Load(); got != 0 {
		t.Fatalf("%d tickets fell back to the token, want 0", got)
	}
	if m.tunnelCredential(1) != "eftc_test" {
		t.Fatalf("credential not cached, got %q", m.tunnelCredential(1))
	}
}

// A Community backend has no credential route; the agent must keep working on
// the bearer token instead of failing the connection.
func TestIssueTicketFallsBackWhenCredentialRouteAbsent(t *testing.T) {
	srv := &credentialTestServer{credentialStatus: http.StatusNotFound}
	backend := httptest.NewServer(srv.handler())
	defer backend.Close()

	m := newTunnelManager(backend.URL, "bootstrap-token", false)
	if _, err := m.issueTicket(context.Background(), 1); err != nil {
		t.Fatalf("issueTicket: %v", err)
	}
	if got := srv.ticketWithToken.Load(); got != 1 {
		t.Fatalf("%d tickets used the token, want 1", got)
	}
	if m.tunnelCredential(1) != "" {
		t.Fatalf("no credential should be cached, got %q", m.tunnelCredential(1))
	}
}

// A revoked or rebound credential must be dropped and the request retried on
// the token path, not surfaced as a connection failure.
func TestIssueTicketDropsRejectedCredential(t *testing.T) {
	srv := &credentialTestServer{rejectCredential: true}
	backend := httptest.NewServer(srv.handler())
	defer backend.Close()

	m := newTunnelManager(backend.URL, "bootstrap-token", false)
	if _, err := m.issueTicket(context.Background(), 1); err != nil {
		t.Fatalf("issueTicket: %v", err)
	}
	if got := srv.ticketWithCred.Load(); got != 1 {
		t.Fatalf("%d credential attempts, want 1", got)
	}
	if got := srv.ticketWithToken.Load(); got != 1 {
		t.Fatalf("%d token fallbacks, want 1", got)
	}
	if m.tunnelCredential(1) != "" {
		t.Fatalf("rejected credential should be cleared, got %q", m.tunnelCredential(1))
	}
}
