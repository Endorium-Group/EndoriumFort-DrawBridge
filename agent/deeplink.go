package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"
)

type DeepLinkConfig struct {
	ServerURL   string
	Token       string
	ResourceID  int
	LocalPort   int
	Protocol    string
	SSHUser     string
	RDPUser     string
	RedirectURL string
	NoBrowser   bool
	InsecureTLS bool
	AllowHTTP   bool
	JSONLogs    bool
	// "connect" (tunnel) or "drive" (mount a fileshare resource, drive.go).
	Action      string
	DriveLetter string
}

// Older consoles send "agent".
var linkProtocols = []string{"ssh", "rdp", "vnc", "http", "https", "tcp", "postgres", "agent"}

func isDeepLinkArg(arg string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(arg)), "endoriumfort://")
}

func queryFirst(query url.Values, keys ...string) string {
	for _, key := range keys {
		if v := strings.TrimSpace(query.Get(key)); v != "" {
			return v
		}
	}
	return ""
}

func queryFirstInt(query url.Values, keys ...string) (int, error) {
	v := queryFirst(query, keys...)
	if v == "" {
		return 0, nil
	}
	out, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("valeur numérique invalide : %q", v)
	}
	return out, nil
}

func allocateEphemeralPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return 0, fmt.Errorf("type d'adresse inattendu")
	}
	return addr.Port, nil
}

func parseDeepLink(rawURL string) (DeepLinkConfig, error) {
	var cfg DeepLinkConfig
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return cfg, fmt.Errorf("URL deep-link invalide: %v", err)
	}
	if strings.ToLower(strings.TrimSpace(u.Scheme)) != "endoriumfort" {
		return cfg, fmt.Errorf("schéma deep-link invalide: %s", u.Scheme)
	}

	action := strings.ToLower(strings.TrimSpace(u.Host))
	if action == "" {
		action = strings.ToLower(strings.Trim(strings.TrimSpace(u.Path), "/"))
	}
	if action != "connect" && action != "drive" {
		return cfg, fmt.Errorf("action deep-link non supportée: %q (attendu: connect ou drive)", action)
	}
	cfg.Action = action

	query := u.Query()
	cfg.ServerURL = strings.TrimRight(queryFirst(query, "server", "backend", "server_url"), "/")
	cfg.Token = strings.TrimSpace(queryFirst(query, "token"))
	cfg.RedirectURL = strings.TrimSpace(queryFirst(query, "redirect", "redirect_url", "redirect-url", "open", "open_url"))
	cfg.Protocol = strings.ToLower(strings.TrimSpace(queryFirst(query, "protocol", "proto")))
	if cfg.Action == "connect" && cfg.Protocol != "" && !containsString(linkProtocols, cfg.Protocol) {
		return cfg, fmt.Errorf("protocole inconnu dans le lien : %q (connus : %s)", cfg.Protocol, strings.Join(linkProtocols, ", "))
	}
	cfg.SSHUser = strings.TrimSpace(queryFirst(query, "ssh-user", "ssh_user", "user"))
	cfg.RDPUser = strings.TrimSpace(queryFirst(query, "rdp-user", "rdp_user"))

	cfg.ResourceID, err = queryFirstInt(query, "resource", "resource_id", "resourceId")
	if err != nil {
		return cfg, err
	}
	cfg.LocalPort, err = queryFirstInt(query, "local-port", "local_port", "localPort", "port")
	if err != nil {
		return cfg, err
	}
	cfg.InsecureTLS = parseBoolString(queryFirst(query, "insecure", "insecure_tls"))
	cfg.AllowHTTP = parseBoolString(queryFirst(query, "allow-http", "allow_http"))
	cfg.JSONLogs = parseBoolString(queryFirst(query, "log-json", "log_json"))
	cfg.NoBrowser = parseBoolString(queryFirst(query, "no-browser", "no_browser", "nobrowser"))
	cfg.DriveLetter = strings.TrimSpace(queryFirst(query, "letter", "drive-letter"))
	if cfg.DriveLetter != "" && !driveLetterRE.MatchString(cfg.DriveLetter) {
		return cfg, fmt.Errorf("lettre de lecteur invalide dans le lien : %q", cfg.DriveLetter)
	}

	if cfg.ServerURL == "" {
		return cfg, fmt.Errorf("paramètre requis manquant: server")
	}
	if err := validateDeepLinkSecurity(cfg); err != nil {
		return cfg, err
	}
	cfg.ServerURL, err = normalizeServerURL(cfg.ServerURL)
	if err != nil {
		return cfg, err
	}
	if host := serverHost(cfg.ServerURL); len(host) > longestHost || !linkHostRE.MatchString(host) {
		return cfg, fmt.Errorf("nom de serveur refusé dans le lien : %q", host)
	}
	if cfg.ResourceID <= 0 {
		return cfg, fmt.Errorf("paramètre requis manquant ou invalide: resource")
	}
	if cfg.LocalPort <= 0 {
		port, allocErr := allocateEphemeralPort()
		if allocErr != nil {
			return cfg, fmt.Errorf("impossible d'allouer un port local: %v", allocErr)
		}
		cfg.LocalPort = port
	}
	if cfg.LocalPort > 65535 {
		return cfg, fmt.Errorf("local-port invalide: %d", cfg.LocalPort)
	}
	// User names reach a native client's command line (launch_guard.go). The
	// generic "user" of an RDP link may hold a directory name with spaces,
	// which ssh never sees there, so it is only dropped.
	if !validSSHLogin(cfg.SSHUser) {
		if isSSHProtocol(cfg.Protocol) {
			return cfg, fmt.Errorf("utilisateur SSH invalide dans le lien")
		}
		cfg.SSHUser = ""
	}
	if !validLinkLogin(cfg.RDPUser) {
		return cfg, fmt.Errorf("utilisateur RDP invalide dans le lien")
	}
	if _, err := safeRedirectURL(cfg); err != nil {
		return cfg, err
	}

	return cfg, nil
}

func waitTunnelReady(localPort int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	addr := fmt.Sprintf("127.0.0.1:%d", localPort)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 350*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return true
		}
		time.Sleep(250 * time.Millisecond)
	}
	return false
}

func buildRedirectURL(cfg DeepLinkConfig) string {
	redirect := strings.TrimSpace(cfg.RedirectURL)
	if redirect == "" {
		return fmt.Sprintf("http://127.0.0.1:%d", cfg.LocalPort)
	}
	redirect = strings.ReplaceAll(redirect, "{{LOCAL_PORT}}", strconv.Itoa(cfg.LocalPort))
	redirect = strings.ReplaceAll(redirect, "{{RESOURCE_ID}}", strconv.Itoa(cfg.ResourceID))
	redirect = strings.ReplaceAll(redirect, "{{SERVER_URL}}", strings.TrimRight(cfg.ServerURL, "/"))
	return redirect
}

// safeRedirectURL returns the page to open once the tunnel is up. A link
// may only send the browser to the tunnel itself (http(s) on 127.0.0.1 or
// localhost, at the local port) or to its own bastion over HTTPS: never to a
// file, a share or another scheme, which the OS opener would happily launch.
func safeRedirectURL(cfg DeepLinkConfig) (string, error) {
	raw := buildRedirectURL(cfg)
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("redirection invalide")
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.User != nil || u.Opaque != "" {
		return "", fmt.Errorf("redirection refusée : %q", raw)
	}
	host := strings.ToLower(u.Hostname())
	if (host == "127.0.0.1" || host == "localhost") && u.Port() == strconv.Itoa(cfg.LocalPort) {
		return u.String(), nil
	}
	if srv, err := url.Parse(cfg.ServerURL); err == nil && scheme == "https" &&
		host != "" && strings.EqualFold(host, srv.Hostname()) && u.Port() == srv.Port() {
		return u.String(), nil
	}
	return "", fmt.Errorf("redirection refusée : %q", raw)
}

// opensPage: the other links open a terminal, an RDP client or a drive.
func (cfg DeepLinkConfig) opensPage() bool {
	return cfg.Action != "drive" && !cfg.NoBrowser && !isSSHProtocol(cfg.Protocol) && !isRDPProtocol(cfg.Protocol)
}

// shown cuts rest so that a line of the question fits in 80 columns, where a
// character from U+1100 on can take two. It leaves whole as it is, and the "/"
// that ends a host.
func shown(whole, rest string) string {
	room := max(57-len(whole), 1)
	for i, r := range rest {
		room--
		if r >= '\u1100' {
			room--
		}
		if room < 0 {
			return whole + rest[:i] + "…"
		}
	}
	return whole + rest
}

// shownPage is the page without its query.
func shownPage(cfg DeepLinkConfig) string {
	target, err := safeRedirectURL(cfg)
	if err != nil {
		return ""
	}
	u, err := url.Parse(target)
	if err != nil {
		return ""
	}
	path := u.EscapedPath()
	if u.RawQuery != "" || u.Fragment != "" {
		path += "…"
	}
	return shown(u.Scheme+"://"+u.Host, path)
}

// clientLogin is the account name given to the client that the link opens.
func (cfg DeepLinkConfig) clientLogin() string {
	switch {
	case cfg.Action == "drive":
		return ""
	case isSSHProtocol(cfg.Protocol):
		return cfg.SSHUser
	case isRDPProtocol(cfg.Protocol):
		return cfg.RDPUser
	}
	return ""
}

func openInDefaultBrowser(targetURL string) error {
	if strings.TrimSpace(targetURL) == "" {
		return nil
	}

	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	case "darwin":
		cmd = exec.Command("open", targetURL)
	default:
		if _, err := exec.LookPath("xdg-open"); err == nil {
			cmd = exec.Command("xdg-open", targetURL)
		} else if _, err := exec.LookPath("gio"); err == nil {
			cmd = exec.Command("gio", "open", targetURL)
		} else {
			return fmt.Errorf("aucun opener trouvé (xdg-open/gio)")
		}
	}
	return cmd.Start()
}

func isAffirmative(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "o", "oui", "y", "yes":
		return true
	default:
		return false
	}
}

// confirmation is a yes/no question, "no" by default.
type confirmation struct {
	text     string
	question string
	yes, no  string // button labels
}

// Prompt hooks, replaced in tests.
var (
	stdinIsTerminal = func() bool { return term.IsTerminal(int(syscall.Stdin)) }
	ttyConfirm      = func(c confirmation) bool {
		fmt.Println()
		fmt.Println(c.text)
		fmt.Println()
		return isAffirmative(promptWithDefault(bufio.NewReader(os.Stdin), c.question+" (o/N)", "N"))
	}
	// guiConfirm shows a native yes/no dialog (deeplink_prompt_*.go).
	// available is false when no dialog can be shown on this desktop.
	guiConfirm = nativeConfirmDialog
)

func (c confirmation) ask() (ok, available bool) {
	if stdinIsTerminal() {
		return ttyConfirm(c), true
	}
	return guiConfirm("EndoriumFort Agent", c)
}

func serverHost(serverURL string) string {
	if u, err := url.Parse(serverURL); err == nil && u.Host != "" {
		return u.Host
	}
	return strings.TrimSpace(serverURL)
}

// deepLinkPromptText describes an incoming link: where it points, what it opens
// and as whom, and a stronger warning for a server this machine has never used.
func deepLinkPromptText(cfg DeepLinkConfig, known bool) string {
	proto := cfg.Protocol
	if proto == "" {
		proto = "(auto)"
	}
	host := serverHost(cfg.ServerURL)
	_, path, _ := strings.Cut(cfg.ServerURL, "://"+host)
	action := "Connexion demandée"
	if cfg.Action == "drive" {
		action = "Montage de lecteur demandé"
	}
	account := "le vôtre, enregistré sur ce poste"
	if cfg.Token != "" {
		account = "celui qui a créé ce lien"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  ⚠ %s par un lien externe\n", action)
	fmt.Fprintf(&b, "    Serveur   : %s\n", shown(host, path))
	fmt.Fprintf(&b, "    Compte    : %s\n", account)
	fmt.Fprintf(&b, "    Ressource : #%d\n", cfg.ResourceID)
	if cfg.Action != "drive" {
		fmt.Fprintf(&b, "    Protocole : %s\n", proto)
	}
	if cfg.DriveLetter != "" && cfg.Action == "drive" {
		fmt.Fprintf(&b, "    Lecteur   : %s:\n", strings.ToUpper(cfg.DriveLetter))
	}
	if words := strings.Fields(cfg.clientLogin()); len(words) > 0 {
		fmt.Fprintf(&b, "    Utilisateur : « %s »\n", shown("", strings.Join(words, " ")))
	}
	fmt.Fprintf(&b, "    Port local : 127.0.0.1:%d\n", cfg.LocalPort)
	if cfg.opensPage() {
		fmt.Fprintf(&b, "    Page ouverte : %s\n", shownPage(cfg))
	}
	if !known {
		b.WriteString("\n    Ce serveur n'a encore jamais été utilisé sur ce poste.\n")
		b.WriteString("    Vérifiez que c'est bien votre bastion : s'il est accepté, il sera mémorisé.\n")
	}
	b.WriteString("    N'acceptez que si vous êtes à l'origine de cette demande.")
	return b.String()
}

// confirmDeepLink asks the user to approve an incoming endoriumfort:// link
// before anything happens (a web page can trigger the handler). It asks on the
// terminal when there is one, else in a native dialog; with neither it refuses.
// deeplink.confirm=false skips the question only for a known server: a server
// never used on this machine is always confirmed (END-179).
func confirmDeepLink(cfg DeepLinkConfig, settings Config, known bool) bool {
	if known && !settings.DeepLinkConfirm {
		return true
	}
	ok, available := confirmation{
		text:     deepLinkPromptText(cfg, known),
		question: "Ouvrir cette connexion ?",
		yes:      "Ouvrir",
		no:       "Refuser",
	}.ask()
	if available {
		return ok
	}
	logEvent("warn", "deeplink.confirm.unavailable", map[string]interface{}{"resourceId": cfg.ResourceID})
	fmt.Fprintln(os.Stderr, "Lien refusé : impossible de demander confirmation (ni terminal ni boîte de dialogue).")
	return false
}

// hasStoredCredential reports whether `login` saved a token for server.
var hasStoredCredential = func(server string) bool {
	_, err := loadStoredToken(server)
	return err == nil
}

// isKnownServer: a server the user logged in to, or one accepted before
// from a link (deeplink.trusted-servers).
func isKnownServer(server string, settings Config) bool {
	norm, err := normalizeServerURL(server)
	if err != nil {
		return false
	}
	for _, s := range settings.DeepLinkTrustedServers {
		if s == norm {
			return true
		}
	}
	return hasStoredCredential(norm)
}

func rememberTrustedServer(server string) {
	norm, err := normalizeServerURL(server)
	if err != nil {
		return
	}
	cfg, err := loadConfig()
	if err != nil {
		logEvent("warn", "deeplink.trust.save.failed", map[string]interface{}{"error": err.Error()})
		return
	}
	if containsString(cfg.DeepLinkTrustedServers, norm) {
		return
	}
	cfg.DeepLinkTrustedServers = append(cfg.DeepLinkTrustedServers, norm)
	if err := saveConfig(cfg); err != nil {
		logEvent("warn", "deeplink.trust.save.failed", map[string]interface{}{"error": err.Error()})
		return
	}
	logEvent("info", "deeplink.trust.saved", map[string]interface{}{"server": norm})
}

func linkRDPProfile(manager *TunnelManager, cfg DeepLinkConfig) *rdpProfile {
	token := manager.currentToken()
	profile, err := fetchRDPProfile(cfg.ServerURL, token, cfg.ResourceID, cfg.InsecureTLS)
	if err != nil {
		logEvent("warn", "deeplink.rdp.profile.failed", map[string]interface{}{"resourceId": cfg.ResourceID, "error": err.Error()})
	}
	if profile == nil || !profile.Drives {
		return profile
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// The token of a link lasts a few minutes, an answer may take longer.
	_, _ = manager.ensureTunnelCredential(ctx, cfg.ResourceID)
	resource := Resource{ID: cfg.ResourceID}
	if list, err := apiListResourcesContext(ctx, manager.serverURL, token, cfg.InsecureTLS); err == nil {
		if i := slices.IndexFunc(list, func(r Resource) bool { return r.ID == cfg.ResourceID }); i >= 0 {
			resource = list[i]
		}
	}
	askBeforeSharing(profile, cfg.ServerURL, resource)
	return profile
}

func runDeepLink(cfg DeepLinkConfig) {
	// Refuse what needs no question first: a link without a usable token for
	// its server never reaches the prompt.
	token, err := resolveDeepLinkToken(cfg)
	if err != nil {
		log.Fatalf("deep-link refusé : %v", err)
	}
	settings := loadRuntimeConfig()
	known := isKnownServer(cfg.ServerURL, settings)
	if !confirmDeepLink(cfg, settings, known) {
		logEvent("info", "deeplink.declined", map[string]interface{}{"resourceId": cfg.ResourceID})
		fmt.Println("  Connexion refusée.")
		return
	}
	if !known {
		rememberTrustedServer(cfg.ServerURL)
	}
	useJSONLogs = cfg.JSONLogs

	if cfg.Action == "drive" {
		port := cfg.LocalPort
		if err := runDrive(driveOptions{
			server: strings.TrimRight(cfg.ServerURL, "/"), token: token, resourceID: cfg.ResourceID,
			localPort: port, letter: cfg.DriveLetter, insecure: cfg.InsecureTLS,
		}); err != nil {
			log.Fatalf("Lecteur : %v", err)
		}
		return
	}

	binding := TunnelBinding{
		Resource:  Resource{ID: cfg.ResourceID, Name: fmt.Sprintf("resource-%d", cfg.ResourceID)},
		LocalPort: cfg.LocalPort,
	}

	manager := newTunnelManager(strings.TrimRight(cfg.ServerURL, "/"), token, cfg.InsecureTLS)
	var profile *rdpProfile
	if isRDPProtocol(cfg.Protocol) {
		profile = linkRDPProfile(manager, cfg)
	}

	done := make(chan struct{})
	go func() {
		runTunnels(manager, []TunnelBinding{binding}, false, false, true)
		close(done)
	}()

	if waitTunnelReady(cfg.LocalPort, 10*time.Second) {
		switch {
		case isSSHProtocol(cfg.Protocol):
			alias := sshHostKeyAlias(cfg.ServerURL, cfg.ResourceID)
			if err := openSSHTerminal(cfg.LocalPort, cfg.SSHUser, alias); err != nil {
				logEvent("warn", "deeplink.ssh.open.failed", map[string]interface{}{"localPort": cfg.LocalPort, "resourceId": cfg.ResourceID, "error": err.Error()})
			} else {
				logEvent("info", "deeplink.ssh.opened", map[string]interface{}{"localPort": cfg.LocalPort, "resourceId": cfg.ResourceID})
			}
		case isRDPProtocol(cfg.Protocol):
			if err := openRDPClient(cfg.LocalPort, cfg.RDPUser, profile); err != nil {
				logEvent("warn", "deeplink.rdp.open.failed", map[string]interface{}{"localPort": cfg.LocalPort, "resourceId": cfg.ResourceID, "error": err.Error()})
			} else {
				logEvent("info", "deeplink.rdp.opened", map[string]interface{}{"localPort": cfg.LocalPort, "resourceId": cfg.ResourceID})
			}
		case !cfg.opensPage():
			logEvent("info", "deeplink.browser.skip", map[string]interface{}{"localPort": cfg.LocalPort, "resourceId": cfg.ResourceID})
		default:
			targetURL, rerr := safeRedirectURL(cfg)
			if rerr != nil {
				logEvent("warn", "deeplink.browser.refused", map[string]interface{}{"error": rerr.Error()})
				break
			}
			if err := openInDefaultBrowser(targetURL); err != nil {
				logEvent("warn", "deeplink.browser.open.failed", map[string]interface{}{"url": redactURL(targetURL), "error": err.Error()})
			} else {
				logEvent("info", "deeplink.browser.opened", map[string]interface{}{"url": redactURL(targetURL), "localPort": cfg.LocalPort, "resourceId": cfg.ResourceID})
			}
		}
	} else {
		logEvent("warn", "deeplink.tunnel.not_ready", map[string]interface{}{"localPort": cfg.LocalPort, "resourceId": cfg.ResourceID})
	}

	<-done
}
