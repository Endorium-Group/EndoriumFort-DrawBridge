package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// wsReadLimit bounds one message from the bastion. Tunnel chunks are 16 KiB;
// the database proxy relays up to its 16 MiB inbox at once, hence twice that.
const wsReadLimit = 32 << 20

func wsDialer(insecureTLS bool) *websocket.Dialer {
	return &websocket.Dialer{
		// The API calls already honour HTTP(S)_PROXY (http.DefaultTransport):
		// the tunnel must too, or it fails behind a corporate proxy.
		Proxy:            http.ProxyFromEnvironment,
		HandshakeTimeout: 10 * time.Second,
		ReadBufferSize:   16384,
		WriteBufferSize:  16384,
		TLSClientConfig:  pinnedTLSConfig(insecureTLS),
	}
}

func handleTunnelConnection(tcpConn net.Conn, manager *TunnelManager, rt *tunnelRuntime, resourceID, id int) {
	defer tcpConn.Close()
	defer rt.stats.activeConns.Add(-1)

	logEvent("info", "tunnel.connection.accepted", map[string]interface{}{"connId": id, "resourceId": resourceID, "remote": tcpConn.RemoteAddr().String(), "localPort": rt.binding.LocalPort})

	var wsConn *websocket.Conn
	var err error
	attempts := manager.retryAttempts
	if attempts < 1 {
		attempts = 1
	}
	for attempt := 1; attempt <= attempts; attempt++ {
		if rt.ctx.Err() != nil {
			return
		}
		ticket, ticketErr := manager.issueTicket(rt.ctx, resourceID)
		if ticketErr != nil {
			err = ticketErr
			rt.stats.state.Store("degraded")
			rt.stats.lastError.Store(ticketErr.Error())
			if errors.Is(ticketErr, errAccessRefused) || strings.Contains(ticketErr.Error(), "HTTP 429") {
				break
			}
		} else {
			wsURL := buildWSURL(manager.serverURL, resourceID, ticket.Ticket)
			timestamp := strconv.FormatInt(time.Now().Unix(), 10)
			nonce, nonceErr := cryptoRandomHex(16)
			if nonceErr != nil {
				err = nonceErr
				rt.stats.lastError.Store(nonceErr.Error())
				break
			}
			signature := buildTunnelSignature(ticket.Proof, ticket.Ticket, resourceID, ticket.SourceIP, agentUserAgent(), ticket.Challenge, ticket.SigningKeyID, ticket.ServerAttestation, timestamp, nonce)
			headers := http.Header{}
			headers.Set("User-Agent", agentUserAgent())
			setAgentIdentityHeaders(headers)
			headers.Set("X-EndoriumFort-Tunnel-Proof", ticket.Proof)
			headers.Set("X-EndoriumFort-Tunnel-Challenge", ticket.Challenge)
			headers.Set("X-EndoriumFort-Tunnel-Key-Id", ticket.SigningKeyID)
			headers.Set("X-EndoriumFort-Tunnel-Attestation", ticket.ServerAttestation)
			headers.Set("X-EndoriumFort-Tunnel-Timestamp", timestamp)
			headers.Set("X-EndoriumFort-Tunnel-Nonce", nonce)
			headers.Set("X-EndoriumFort-Tunnel-Signature", signature)
			dialer := wsDialer(manager.insecureTLS)
			// Track the underlying socket before the handshake: DialContext alone
			// does not close an established socket when its context is canceled.
			var rawConn net.Conn
			dialer.NetDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				conn, dialErr := (&net.Dialer{}).DialContext(ctx, network, addr)
				if dialErr != nil {
					return nil, dialErr
				}
				if !rt.track(conn) {
					return nil, context.Canceled
				}
				rawConn = conn
				return conn, nil
			}
			var resp *http.Response
			wsConn, resp, err = dialer.DialContext(rt.ctx, wsURL, headers)
			if rawConn != nil {
				if err != nil {
					rt.release(rawConn)
				} else {
					defer rt.release(rawConn)
				}
			}
			if err == nil {
				wsConn.SetReadLimit(wsReadLimit)
				rt.stats.state.Store("healthy")
				rt.stats.lastError.Store("")
				break
			}
			if errors.Is(err, websocket.ErrBadHandshake) {
				reason, _ := readAPIResponse(resp.Body, apiErrorLimit)
				err = fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(reason)))
			}
			rt.stats.state.Store("degraded")
			rt.stats.lastError.Store(err.Error())
			if isForbidden(err) {
				break
			}
		}

		if attempt < attempts {
			backoff := (250 * time.Millisecond) << (attempt - 1)
			jitter := time.Duration(time.Now().UnixNano()%150) * time.Millisecond
			timer := time.NewTimer(backoff + jitter)
			select {
			case <-rt.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
	if rt.ctx.Err() != nil {
		if wsConn != nil {
			_ = wsConn.Close()
		}
		return
	}
	if wsConn == nil {
		logEvent("error", "tunnel.connection.failed", map[string]interface{}{"connId": id, "resourceId": resourceID, "error": err.Error()})
		return
	}
	defer wsConn.Close()

	logEvent("info", "tunnel.connection.established", map[string]interface{}{"connId": id, "resourceId": resourceID, "localPort": rt.binding.LocalPort})

	// Either direction ending must unblock the other, even with an idle peer.
	closePair := func() { _ = tcpConn.Close(); _ = wsConn.Close() }
	var wg sync.WaitGroup
	wg.Add(2)

	// TCP → WebSocket
	go func() {
		defer wg.Done()
		defer closePair()
		buf := make([]byte, 16384)
		for {
			n, err := tcpConn.Read(buf)
			if n > 0 {
				rt.stats.txBytes.Add(int64(n))
				if writeErr := wsConn.WriteMessage(websocket.BinaryMessage, buf[:n]); writeErr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	// WebSocket → TCP
	go func() {
		defer wg.Done()
		defer closePair()
		for {
			_, message, err := wsConn.ReadMessage()
			if err != nil {
				return
			}
			rt.stats.rxBytes.Add(int64(len(message)))
			if _, writeErr := tcpConn.Write(message); writeErr != nil {
				return
			}
		}
	}()

	wg.Wait()
	logEvent("info", "tunnel.connection.closed", map[string]interface{}{"connId": id, "resourceId": resourceID, "localPort": rt.binding.LocalPort})
}

func buildWSURL(server string, resourceID int, ticket string) string {
	u, err := url.Parse(server)
	if err != nil {
		log.Fatalf("URL serveur invalide: %v", err)
	}

	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	default:
		u.Scheme = "ws"
	}

	// Keep the server's path prefix (https://host/bastion → /bastion/ws/tunnel).
	u.Path = strings.TrimRight(u.Path, "/") + "/ws/tunnel"
	u.RawPath = ""
	q := u.Query()
	q.Set("resource_id", fmt.Sprintf("%d", resourceID))
	q.Set("ticket", ticket)
	u.RawQuery = q.Encode()

	return u.String()
}
