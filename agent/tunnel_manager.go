package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// errAccessRefused is the bastion's refusal of the resource itself.
var errAccessRefused = errors.New("accès refusé")

type tunnelRuntime struct {
	binding     TunnelBinding
	ctx         context.Context
	cancel      context.CancelFunc
	workers     sync.WaitGroup
	connMu      sync.Mutex
	connections map[io.Closer]struct{}
	done        chan struct{}
	stats       tunnelStats
}

type tunnelStats struct {
	state       atomic.Value // string: starting/healthy/degraded/down/stopped
	activeConns atomic.Int64
	totalConns  atomic.Int64
	txBytes     atomic.Int64
	rxBytes     atomic.Int64
	lastError   atomic.Value // string
}

type tunnelSnapshot struct {
	ResourceID  int
	Resource    string
	LocalPort   int
	State       string
	ActiveConns int64
	TotalConns  int64
	TxBytes     int64
	RxBytes     int64
	LastError   string
}

type TunnelManager struct {
	serverURL   string
	token       string
	insecureTLS bool

	// retryAttempts is the number of backend connection attempts per accepted
	// connection (configurable via `settings connection.retry-attempts`).
	retryAttempts int

	mu      sync.Mutex
	tunnels map[int]*tunnelRuntime
	// credentials holds the resource-scoped tunnel credential per resource ID.
	// Memory only: it is never written to disk or the keychain.
	credentials map[int]string
	// credExchangeMu serializes credential exchanges (see ensureTunnelCredential).
	credExchangeMu sync.Mutex
}

// track closes connections accepted or dialed concurrently with shutdown.
func (rt *tunnelRuntime) track(conn io.Closer) bool {
	rt.connMu.Lock()
	defer rt.connMu.Unlock()
	if rt.ctx.Err() != nil {
		_ = conn.Close()
		return false
	}
	rt.connections[conn] = struct{}{}
	return true
}

func (rt *tunnelRuntime) release(conn io.Closer) {
	_ = conn.Close()
	rt.connMu.Lock()
	delete(rt.connections, conn)
	rt.connMu.Unlock()
}

func (rt *tunnelRuntime) shutdown() {
	rt.cancel()
	rt.connMu.Lock()
	defer rt.connMu.Unlock()
	for conn := range rt.connections {
		_ = conn.Close()
	}
}

func runTunnelListener(manager *TunnelManager, rt *tunnelRuntime, listener net.Listener) {
	defer rt.release(listener)
	resource := rt.binding.Resource
	localPort := rt.binding.LocalPort
	rt.stats.state.Store("healthy")
	logEvent("info", "tunnel.listen.ready", map[string]interface{}{"resourceId": resource.ID, "resource": resource.Name, "localPort": localPort})
	// Swap the bootstrap token for a scoped credential while the token is
	// certainly still valid: deep-link tokens can expire within minutes, long
	// before the tunnel is done serving connections. Done in the background so
	// an optional feature never delays accepting connections; issueTicket also
	// exchanges lazily, and both paths share a single-flight guard.
	go manager.ensureTunnelCredential(rt.ctx, resource.ID)
	targetLabel := "résolue par le backend"
	if strings.TrimSpace(resource.Target) != "" && resource.Port > 0 {
		targetLabel = fmt.Sprintf("%s:%d", resource.Target, resource.Port)
	}
	logEvent("info", "tunnel.target", map[string]interface{}{"resourceId": resource.ID, "target": targetLabel, "localPort": localPort})
	var connID int
	for {
		tcpConn, err := listener.Accept()
		if err != nil {
			if rt.ctx.Err() == nil {
				rt.stats.lastError.Store(err.Error())
				logEvent("error", "tunnel.accept.failed", map[string]interface{}{"resourceId": resource.ID, "localPort": localPort, "error": err.Error()})
			}
			return
		}
		if !rt.track(tcpConn) {
			return
		}
		connID++
		rt.stats.activeConns.Add(1)
		rt.stats.totalConns.Add(1)
		rt.workers.Add(1)
		go func(conn net.Conn, id int) {
			defer rt.workers.Done()
			defer rt.release(conn)
			handleTunnelConnection(conn, manager, rt, resource.ID, id)
		}(tcpConn, connID)
	}
}

func newTunnelManager(serverURL, token string, insecureTLS bool) *TunnelManager {
	return &TunnelManager{
		serverURL:     serverURL,
		token:         token,
		insecureTLS:   insecureTLS,
		retryAttempts: defaultConfig().ConnectionRetryAttempts,
		tunnels:       make(map[int]*tunnelRuntime),
		credentials:   make(map[int]string),
	}
}

func (m *TunnelManager) currentToken() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.token
}

func (m *TunnelManager) refreshTokenFromSources() bool {
	tok, err := boundTokenFromSources(m.serverURL)
	if err != nil || tok == "" {
		return false
	}
	m.mu.Lock()
	m.token = tok
	m.mu.Unlock()
	return true
}

func (m *TunnelManager) tunnelCredential(resourceID int) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.credentials[resourceID]
}

func (m *TunnelManager) setTunnelCredential(resourceID int, credential string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if credential == "" {
		delete(m.credentials, resourceID)
		return
	}
	m.credentials[resourceID] = credential
}

// ensureTunnelCredential swaps the current session token for a resource-scoped
// credential, so the tunnel keeps minting tickets after the (often very
// short-lived) bootstrap token expires. Failure is never fatal: a Community
// backend has no such route, and the caller simply falls back to the token.
func (m *TunnelManager) ensureTunnelCredential(ctx context.Context, resourceID int) (string, error) {
	if existing := m.tunnelCredential(resourceID); existing != "" {
		return existing, nil
	}
	// Single-flight: the background exchange and the first connection race, and
	// one credential per resource is enough.
	m.credExchangeMu.Lock()
	defer m.credExchangeMu.Unlock()
	if existing := m.tunnelCredential(resourceID); existing != "" {
		return existing, nil
	}
	token := m.currentToken()
	if token == "" {
		return "", nil
	}
	result, err := apiExchangeTunnelCredentialContext(ctx, m.serverURL, token, resourceID, m.insecureTLS)
	if err != nil {
		// A cancelled context is an ordinary shutdown, not a problem to report.
		if ctx.Err() == nil {
			logEvent("warn", "tunnel.credential.unavailable", map[string]interface{}{"resourceId": resourceID, "error": err.Error()})
		}
		return "", err
	}
	m.setTunnelCredential(resourceID, result.Credential)
	logEvent("info", "tunnel.credential.obtained", map[string]interface{}{"resourceId": resourceID, "expiresAt": result.ExpiresAt, "ttlSeconds": result.TTLSeconds})
	return result.Credential, nil
}

// issueTicket mints a tunnel ticket, preferring the scoped credential and
// falling back to the session token (refreshed from the keychain on 401).
func (m *TunnelManager) issueTicket(ctx context.Context, resourceID int) (tunnelTicket, error) {
	credential, credentialErr := m.ensureTunnelCredential(ctx, resourceID)
	if credential != "" {
		ticket, err := apiIssueTunnelTicketWithCredentialContext(ctx, m.serverURL, credential, resourceID, m.insecureTLS)
		if err == nil {
			return ticket, nil
		}
		// Revoked, expired or rebound (different source IP): drop it and retry
		// through the token path rather than failing the connection outright.
		if strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), "HTTP 403") {
			m.setTunnelCredential(resourceID, "")
			logEvent("warn", "tunnel.credential.rejected", map[string]interface{}{"resourceId": resourceID, "error": err.Error()})
		} else {
			return tunnelTicket{}, err
		}
	}

	token := m.currentToken()
	ticket, err := apiIssueTunnelTicketContext(ctx, m.serverURL, token, resourceID, m.insecureTLS)
	if err != nil && strings.Contains(err.Error(), "HTTP 401") && m.refreshTokenFromSources() {
		ticket, err = apiIssueTunnelTicketContext(ctx, m.serverURL, m.currentToken(), resourceID, m.insecureTLS)
	}
	// The ticket alone does not tell: a token without a session is refused too,
	// and the next attempt may get the credential that this one lost.
	if isForbidden(credentialErr) && isForbidden(err) {
		return tunnelTicket{}, fmt.Errorf("%w : %w", errAccessRefused, err)
	}
	return ticket, err
}

func isForbidden(err error) bool {
	return err != nil && strings.Contains(err.Error(), "HTTP 403")
}

func (m *TunnelManager) Start(binding TunnelBinding) error {
	if binding.LocalPort < 1 || binding.LocalPort > 65535 {
		return fmt.Errorf("port local invalide: %d", binding.LocalPort)
	}

	m.mu.Lock()
	if _, exists := m.tunnels[binding.LocalPort]; exists {
		m.mu.Unlock()
		return fmt.Errorf("port local déjà utilisé: %d", binding.LocalPort)
	}
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", binding.LocalPort))
	if err != nil {
		m.mu.Unlock()
		return fmt.Errorf("écoute du tunnel : %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	rt := &tunnelRuntime{
		binding: binding, ctx: ctx, cancel: cancel,
		done: make(chan struct{}), connections: make(map[io.Closer]struct{}),
	}
	rt.track(listener)
	rt.stats.state.Store("starting")
	rt.stats.lastError.Store("")
	m.tunnels[binding.LocalPort] = rt
	m.mu.Unlock()

	go func() {
		runTunnelListener(m, rt, listener)
		rt.shutdown()
		// Accept has exited, so no further workers can be added.
		rt.workers.Wait()
		rt.stats.state.Store("stopped")
		m.mu.Lock()
		delete(m.tunnels, binding.LocalPort)
		close(rt.done)
		m.mu.Unlock()
	}()

	return nil
}

func (m *TunnelManager) Stop(localPort int) error {
	m.mu.Lock()
	rt, exists := m.tunnels[localPort]
	m.mu.Unlock()
	if !exists {
		return fmt.Errorf("aucun tunnel sur le port %d", localPort)
	}
	rt.shutdown()
	<-rt.done
	return nil
}

func (m *TunnelManager) StopAll() {
	m.mu.Lock()
	runtimes := make([]*tunnelRuntime, 0, len(m.tunnels))
	for _, rt := range m.tunnels {
		runtimes = append(runtimes, rt)
	}
	m.mu.Unlock()

	for _, rt := range runtimes {
		rt.shutdown()
	}
	for _, rt := range runtimes {
		<-rt.done
	}
}

func (m *TunnelManager) StatsSnapshot() []tunnelSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]tunnelSnapshot, 0, len(m.tunnels))
	for _, rt := range m.tunnels {
		state, _ := rt.stats.state.Load().(string)
		lastErr, _ := rt.stats.lastError.Load().(string)
		out = append(out, tunnelSnapshot{
			ResourceID:  rt.binding.Resource.ID,
			Resource:    rt.binding.Resource.Name,
			LocalPort:   rt.binding.LocalPort,
			State:       state,
			ActiveConns: rt.stats.activeConns.Load(),
			TotalConns:  rt.stats.totalConns.Load(),
			TxBytes:     rt.stats.txBytes.Load(),
			RxBytes:     rt.stats.rxBytes.Load(),
			LastError:   lastErr,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LocalPort < out[j].LocalPort })
	return out
}

func startTunnels(serverURL, token string, bindings []TunnelBinding, insecureTLS bool, manage bool, tui bool, autoClose bool) {
	if len(bindings) == 0 {
		log.Fatal("Aucun tunnel à démarrer")
	}

	cfg := loadRuntimeConfig()

	manager := newTunnelManager(serverURL, token, insecureTLS)
	manager.retryAttempts = cfg.ConnectionRetryAttempts
	for _, binding := range bindings {
		if err := manager.Start(binding); err != nil {
			log.Printf("Échec démarrage tunnel resource=%d port=%d: %v", binding.Resource.ID, binding.LocalPort, err)
		}
	}

	// Keep signal handlers registered until cleanup completes. The management
	// loop cancels a child context so quit/EOF does not unregister them early.
	var signalCtx context.Context
	var stopSignals context.CancelFunc
	if autoClose {
		// In a deep-link log window Ctrl+C (SIGINT) must not tear down the tunnel;
		// only closing the window ends the session. Window close arrives as SIGHUP
		// on Unix and as SIGTERM on Windows (console close), so honor those and let
		// the auto-close monitor handle a lost connection.
		signal.Ignore(os.Interrupt)
		logEvent("info", "tunnel.autoclose.enabled", map[string]interface{}{"sigint": "ignored"})
		signalCtx, stopSignals = signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGHUP)
	} else {
		signalCtx, stopSignals = signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	}
	defer stopSignals()
	ctx, requestStop := context.WithCancel(signalCtx)
	defer requestStop()

	if manage {
		go runManageLoop(manager, os.Stdin, requestStop)
	}
	if tui {
		go runTUI(manager, ctx.Done())
	}
	if autoClose && cfg.AutoCloseEnabled {
		go runAutoClose(ctx, manager, serverURL, insecureTLS, cfg, requestStop)
	}

	<-ctx.Done()
	log.Println("Arrêt des tunnels...")
	manager.StopAll()
}

// autoCloseAction is the decision produced by autoCloser.step for one tick.
type autoCloseAction struct {
	stop   bool   // end the tunnels (and let the process/terminal exit)
	reason string // close reason, set when stop is true
	notice string // non-fatal event to log this tick (e.g. "reconnect_waiting")
}

// autoCloser decides, tick by tick, when a deep-link tunnel should close. It is
// pure with respect to its injected dependencies (clock and health probe) so the
// state machine can be unit-tested without real time or network:
//   - clean exit (backend reachable when the session ends): close after a grace;
//   - backend outage: keep the listener open for a reconnect window so a new
//     client can reconnect on the same local port, then close if nobody does;
//   - listener died: close immediately;
//   - never connected: close on the idle timeout, or sooner if the backend is
//     unreachable for several probes.
type autoCloser struct {
	grace           time.Duration
	idleTimeout     time.Duration
	reconnectWindow time.Duration
	healthInterval  time.Duration
	healthMaxFails  int

	now   func() time.Time
	probe func() bool // true when the backend is reachable

	start       time.Time
	started     bool
	zeroSince   time.Time // when the last active connection ended
	hadConn     bool
	dropped     bool // the current idle period began with a backend outage
	lastHealth  time.Time
	lastProbeOK bool
	healthFails int
}

func newAutoCloser(now func() time.Time, probe func() bool) *autoCloser {
	return &autoCloser{
		grace:           3 * time.Second,
		idleTimeout:     30 * time.Second,
		reconnectWindow: 60 * time.Second,
		healthInterval:  5 * time.Second,
		healthMaxFails:  3,
		now:             now,
		probe:           probe,
		lastProbeOK:     true,
	}
}

func (a *autoCloser) doProbe() {
	a.lastHealth = a.now()
	a.lastProbeOK = a.probe()
	if a.lastProbeOK {
		a.healthFails = 0
	} else {
		a.healthFails++
	}
}

// step advances the state machine by one tick given the current tunnel stats.
func (a *autoCloser) step(active, total int64, listenerAlive bool) autoCloseAction {
	now := a.now()
	if !a.started {
		a.start = now
		a.started = true
	}

	if !listenerAlive {
		return autoCloseAction{stop: true, reason: "listener_stopped"}
	}
	if total > 0 {
		a.hadConn = true
	}

	// An active connection resets all idle/reconnect tracking.
	if active > 0 {
		a.zeroSince = time.Time{}
		a.dropped = false
		a.healthFails = 0
		return autoCloseAction{}
	}

	// A session ended: classify clean exit vs backend outage once, then either
	// close quickly or hold the tunnel open for a reconnection.
	if a.hadConn {
		notice := ""
		if a.zeroSince.IsZero() {
			a.zeroSince = now
			a.doProbe()
			a.dropped = !a.lastProbeOK
			if a.dropped {
				notice = "reconnect_waiting"
			}
		}
		if a.dropped {
			// Keep probing so a reconnection works the moment the backend recovers;
			// close only if nobody reconnects within the window.
			if now.Sub(a.lastHealth) >= a.healthInterval {
				a.doProbe()
			}
			if now.Sub(a.zeroSince) >= a.reconnectWindow {
				return autoCloseAction{stop: true, reason: "reconnect_timeout"}
			}
			return autoCloseAction{notice: notice}
		}
		if now.Sub(a.zeroSince) >= a.grace {
			return autoCloseAction{stop: true, reason: "session_ended"}
		}
		return autoCloseAction{notice: notice}
	}

	// Never connected: give up after the idle timeout, or sooner if the backend
	// is unreachable (repeated probe failures).
	if now.Sub(a.start) >= a.idleTimeout {
		return autoCloseAction{stop: true, reason: "idle_timeout"}
	}
	if now.Sub(a.lastHealth) >= a.healthInterval {
		a.doProbe()
		if a.healthFails >= a.healthMaxFails {
			return autoCloseAction{stop: true, reason: "backend_lost"}
		}
	}
	return autoCloseAction{}
}

// runAutoClose drives an autoCloser on a one-second ticker with the real clock,
// tunnel stats and backend health probe, for deep-link launches.
func runAutoClose(ctx context.Context, manager *TunnelManager, serverURL string, insecureTLS bool, cfg Config, stop context.CancelFunc) {
	ac := newAutoCloser(time.Now, func() bool {
		hctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		_, err := apiHealth(hctx, serverURL, insecureTLS)
		return err == nil
	})
	ac.grace = time.Duration(cfg.AutoCloseGraceSeconds) * time.Second
	ac.idleTimeout = time.Duration(cfg.AutoCloseIdleTimeoutSeconds) * time.Second
	ac.reconnectWindow = time.Duration(cfg.AutoCloseReconnectWindowSeconds) * time.Second

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		snaps := manager.StatsSnapshot()
		var active, total int64
		for _, s := range snaps {
			active += s.ActiveConns
			total += s.TotalConns
		}

		action := ac.step(active, total, len(snaps) > 0)
		if action.notice == "reconnect_waiting" {
			logEvent("info", "deeplink.reconnect.waiting", map[string]interface{}{"windowSeconds": int(ac.reconnectWindow.Seconds())})
		}
		if action.stop {
			logEvent("info", "deeplink.autoclose", map[string]interface{}{"reason": action.reason})
			stop()
			return
		}
	}
}
