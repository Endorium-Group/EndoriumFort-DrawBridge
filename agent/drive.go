package main

// Native drive mount of a "fileshare" resource (Enterprise WebDAV).
//
// The agent opens a session on the bastion like the web console does, asks
// the bastion for a WebDAV ticket (EE route /api/fileshare-dav/...), trades it
// at the file share service for a short bearer token, and serves the drive on
// a loopback port: native WebDAV clients (Windows WebClient, macOS, GVfs)
// cannot send a bearer token, so the local proxy adds it. The token is renewed
// before it expires; when the bastion session ends (terminated by an admin,
// past its maximum duration) renewal fails and the drive is unmounted.
//
// The local proxy only answers requests aimed at its own loopback address
// (Host check, against DNS rebinding), never from a web page (any Origin
// header is refused), and only for the drive's WebDAV path. No file server
// credential ever reaches this machine: the service holds them.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	headerFilesCSRF = "X-EF-Files"
	// Renew this long before the token expires.
	driveRenewMargin = 90 * time.Second
)

// Shortest wait between two renewals (a var so tests can shorten it).
var driveMinRenew = 15 * time.Second

// errDriveEnded means the bastion no longer allows the drive (session ended,
// access withdrawn): stop and unmount rather than retry.
var errDriveEnded = errors.New("drive session ended on the bastion")

type driveClient struct {
	server   string // bastion origin, also serving /files/ (its nginx)
	token    string // bastion API token
	insecure bool
	resource Resource

	sessionID int

	mu       sync.RWMutex
	davToken string
	davPath  string // "/files/dav/r/<id>/"
	expires  time.Time
}

type davTicketResponse struct {
	Ticket string `json:"ticket"`
}

type davSessionResponse struct {
	Token      string `json:"token"`
	DavPath    string `json:"davPath"`
	TTLSeconds int    `json:"ttlSeconds"`
}

// open starts the bastion session and the first WebDAV token.
func (c *driveClient) open(ctx context.Context) error {
	if strings.ToLower(c.resource.Protocol) != "fileshare" {
		return fmt.Errorf("la ressource %d n'est pas un lecteur (protocole %s)", c.resource.ID, c.resource.Protocol)
	}
	body, _ := json.Marshal(map[string]any{
		"resourceId": c.resource.ID,
		"protocol":   "fileshare",
		"target":     c.resource.Target,
		"port":       c.resource.Port,
		"user":       "drive",
	})
	var created struct {
		ID int `json:"id"`
	}
	if err := requestAPIJSON(ctx, http.MethodPost, c.server+"/api/sessions", c.token, body, c.insecure, apiResponseLimit, &created); err != nil {
		return fmt.Errorf("ouverture de la session refusée : %w", err)
	}
	if created.ID <= 0 {
		return errors.New("le bastion n'a pas renvoyé de session")
	}
	c.sessionID = created.ID
	return c.renew(ctx)
}

// renew gets a fresh WebDAV token, replacing the current one.
func (c *driveClient) renew(ctx context.Context) error {
	var ticket davTicketResponse
	endpoint := fmt.Sprintf("%s/api/fileshare-dav/sessions/%d/ticket", c.server, c.sessionID)
	if err := requestAPIJSON(ctx, http.MethodPost, endpoint, c.token, []byte("{}"), c.insecure, apiResponseLimit, &ticket); err != nil {
		if isSessionGone(err) {
			return fmt.Errorf("%w (%v)", errDriveEnded, err)
		}
		return fmt.Errorf("ticket WebDAV refusé : %w", err)
	}
	if ticket.Ticket == "" {
		return errors.New("le bastion n'a pas renvoyé de ticket WebDAV")
	}
	body, _ := json.Marshal(map[string]string{"ticket": ticket.Ticket, "mode": "token"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		fmt.Sprintf("%s/files/api/r/%d/session", c.server, c.resource.ID), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(headerFilesCSRF, "1")
	req.Header.Set("User-Agent", agentUserAgent())
	c.mu.RLock()
	if c.davToken != "" { // lets the service drop the token it replaces
		req.Header.Set("Authorization", "Bearer "+c.davToken)
	}
	c.mu.RUnlock()
	resp, err := httpClient(c.insecure).Do(req)
	if err != nil {
		return fmt.Errorf("service de fichiers injoignable : %w", err)
	}
	defer resp.Body.Close()
	data, err := readAPIResponse(resp.Body, apiResponseLimit)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("service de fichiers : HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var session davSessionResponse
	if err := json.Unmarshal(data, &session); err != nil || session.Token == "" {
		return errors.New("réponse invalide du service de fichiers")
	}
	path := session.DavPath
	if path == "" {
		path = fmt.Sprintf("/files/dav/r/%d/", c.resource.ID)
	}
	c.mu.Lock()
	c.davToken, c.davPath = session.Token, path
	c.expires = time.Now().Add(time.Duration(session.TTLSeconds) * time.Second)
	c.mu.Unlock()
	return nil
}

func isSessionGone(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "HTTP 404") || strings.Contains(msg, "HTTP 409")
}

// keepAlive renews the token until ctx ends; it returns errDriveEnded when
// the bastion stops allowing the drive.
func (c *driveClient) keepAlive(ctx context.Context, logf func(string, ...any)) error {
	failures := 0
	for {
		c.mu.RLock()
		wait := time.Until(c.expires) - driveRenewMargin
		c.mu.RUnlock()
		if failures > 0 {
			wait = driveMinRenew
		}
		if wait < driveMinRenew {
			wait = driveMinRenew
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		err := c.renew(ctx)
		switch {
		case err == nil:
			failures = 0
		case errors.Is(err, errDriveEnded):
			return err
		default:
			failures++
			logf("renouvellement du lecteur en échec (%d) : %v", failures, err)
			c.mu.RLock()
			expired := time.Now().After(c.expires)
			c.mu.RUnlock()
			if expired {
				return fmt.Errorf("%w: renouvellement impossible : %v", errDriveEnded, err)
			}
		}
	}
}

// close ends the bastion session (best effort).
func (c *driveClient) close(ctx context.Context) {
	if c.sessionID <= 0 {
		return
	}
	var ignored map[string]any
	_ = requestAPIJSON(ctx, http.MethodPost, fmt.Sprintf("%s/api/sessions/%d/terminate", c.server, c.sessionID),
		c.token, []byte("{}"), c.insecure, apiResponseLimit, &ignored)
}

// ── local proxy ──────────────────────────────────────────────────────────

// proxy forwards the drive's WebDAV requests to the file share service with
// the current token. listenAddr is the loopback address it is served on.
func (c *driveClient) proxy(listenAddr string) (http.Handler, error) {
	upstream, err := url.Parse(c.server)
	if err != nil {
		return nil, err
	}
	allowedHosts := map[string]bool{listenAddr: true}
	if _, port, err := net.SplitHostPort(listenAddr); err == nil {
		allowedHosts["localhost:"+port] = true
	}
	rp := &httputil.ReverseProxy{
		Transport: newAPITransport(c.insecure),
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstream)
			pr.Out.Host = upstream.Host
			pr.Out.Header.Del("Cookie")
			c.mu.RLock()
			pr.Out.Header.Set("Authorization", "Bearer "+c.davToken)
			c.mu.RUnlock()
			pr.Out.Header.Set("User-Agent", agentUserAgent())
			// MOVE/COPY name their target by URL: point it at the service.
			if dest := pr.In.Header.Get("Destination"); dest != "" {
				if u, err := url.Parse(dest); err == nil {
					u.Scheme, u.Host = upstream.Scheme, upstream.Host
					pr.Out.Header.Set("Destination", u.String())
				}
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Del("Set-Cookie")
			return nil
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" || !allowedHosts[r.Host] {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		c.mu.RLock()
		davPath := c.davPath
		c.mu.RUnlock()
		if !strings.HasPrefix(r.URL.Path, davPath) && r.URL.Path+"/" != davPath {
			http.NotFound(w, r)
			return
		}
		r.Header.Del("Authorization")
		rp.ServeHTTP(w, r)
	}), nil
}

// localURL is the drive's address on this machine.
func (c *driveClient) localURL(listenAddr string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return "http://" + listenAddr + c.davPath
}

func loopbackListener(port int) (net.Listener, error) {
	return net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
}
