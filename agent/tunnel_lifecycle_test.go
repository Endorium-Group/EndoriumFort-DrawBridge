package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func awaitTunnelEvent(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("tunnel operation did not finish")
	}
}

func startTestTunnel(t *testing.T, manager *TunnelManager) (TunnelBinding, *tunnelRuntime) {
	t.Helper()
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	probe.Close()
	binding := TunnelBinding{Resource: Resource{ID: 1, Name: "test"}, LocalPort: port}
	if err := manager.Start(binding); err != nil {
		t.Fatal(err)
	}
	manager.mu.Lock()
	rt := manager.tunnels[port]
	manager.mu.Unlock()
	return binding, rt
}

func TestTunnelShutdownDuringConnectionStages(t *testing.T) {
	for _, stage := range []string{"ticket-headers", "ticket-body", "handshake", "established", "tcp-eof", "retry"} {
		t.Run(stage, func(t *testing.T) {
			reached := make(chan struct{})
			peerClosed := make(chan struct{})
			release := make(chan struct{})
			var reachedOnce sync.Once
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// This test drives the ticket -> handshake stages, so decline the
				// credential exchange and let the agent use the bearer token.
				// Answering it explicitly also keeps it out of the stage
				// branches below, which assume only ticket and WebSocket calls.
				if r.URL.Path == "/api/tunnel/credential" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if r.URL.Path == "/api/tunnel/ticket" {
					io.Copy(io.Discard, r.Body)
					r.Body.Close()
					if stage == "ticket-headers" || stage == "ticket-body" {
						if stage == "ticket-body" {
							w.WriteHeader(200)
							w.(http.Flusher).Flush()
						}
						reachedOnce.Do(func() { close(reached) })
						select {
						case <-r.Context().Done():
							close(peerClosed)
						case <-release:
						}
						return
					}
					if stage == "retry" {
						w.WriteHeader(503)
						reachedOnce.Do(func() { close(reached) })
						return
					}
					fmt.Fprint(w, `{"ticket":"ticket","proof":"proof","challenge":"challenge","signingKeyId":"key","serverAttestation":"attestation","sourceIp":"127.0.0.1"}`)
					return
				}
				if stage == "handshake" {
					reachedOnce.Do(func() { close(reached) })
					select {
					case <-r.Context().Done():
						close(peerClosed)
					case <-release:
					}
					return
				}
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer ws.Close()
				// Ensure failed tests cannot leave a hijacked connection behind.
				ws.SetReadDeadline(time.Now().Add(5 * time.Second))
				reachedOnce.Do(func() { close(reached) })
				for {
					kind, data, err := ws.ReadMessage()
					if err != nil {
						close(peerClosed)
						return
					}
					if err := ws.WriteMessage(kind, data); err != nil {
						close(peerClosed)
						return
					}
				}
			}))
			defer server.Close()
			defer close(release)
			manager := newTunnelManager(server.URL, "fake-token", false)
			defer manager.StopAll()
			binding, rt := startTestTunnel(t, manager)
			client, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", binding.LocalPort))
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			awaitTunnelEvent(t, reached)
			if stage == "established" || stage == "tcp-eof" {
				client.SetDeadline(time.Now().Add(2 * time.Second))
				if _, err := client.Write([]byte("ping")); err != nil {
					t.Fatal(err)
				}
				response := make([]byte, 4)
				if _, err := io.ReadFull(client, response); err != nil {
					t.Fatal(err)
				}
				if string(response) != "ping" {
					t.Fatal("tunnel data corrupted")
				}
				client.SetDeadline(time.Time{})
			}
			if stage == "tcp-eof" {
				client.Close()
				awaitTunnelEvent(t, peerClosed)
			}
			stopped := make(chan struct{})
			go func() { manager.StopAll(); close(stopped) }()
			awaitTunnelEvent(t, stopped)
			if rt.stats.activeConns.Load() != 0 {
				t.Fatal("StopAll returned with active workers")
			}
			select {
			case <-rt.done:
			default:
				t.Fatal("runtime not finished")
			}
			if stage != "retry" && stage != "tcp-eof" {
				awaitTunnelEvent(t, peerClosed)
			}
			client.SetReadDeadline(time.Now().Add(time.Second))
			if _, err := client.Read(make([]byte, 1)); err == nil {
				t.Fatal("TCP connection still open")
			}
			// StopAll guarantees the port can be reused immediately.
			if err := manager.Start(binding); err != nil {
				t.Fatalf("restart failed: %v", err)
			}
			manager.StopAll()
		})
	}
}

func TestConcurrentTunnelStops(t *testing.T) {
	manager := newTunnelManager("http://127.0.0.1:1", "fake-token", false)
	defer manager.StopAll()
	binding, rt := startTestTunnel(t, manager)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := 0; i < 20; i++ {
		workers.Add(1)
		go func(all bool) {
			defer workers.Done()
			<-start
			if all {
				manager.StopAll()
			} else {
				_ = manager.Stop(binding.LocalPort)
			}
		}(i%2 == 0)
	}
	close(start)
	done := make(chan struct{})
	go func() { workers.Wait(); close(done) }()
	awaitTunnelEvent(t, done)
	awaitTunnelEvent(t, rt.done)
	if len(manager.StatsSnapshot()) != 0 {
		t.Fatal("stopped runtime still registered")
	}
}

func TestTunnelStartReportsOccupiedPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	manager := newTunnelManager("http://127.0.0.1:1", "fake-token", false)
	defer manager.StopAll()
	if err := manager.Start(TunnelBinding{LocalPort: listener.Addr().(*net.TCPAddr).Port}); err == nil {
		t.Fatal("Start accepted occupied port")
	}
	if len(manager.StatsSnapshot()) != 0 {
		t.Fatal("failed listener remained registered")
	}
}
