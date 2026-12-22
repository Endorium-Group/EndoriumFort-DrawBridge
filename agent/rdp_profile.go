package main

// Published RDP applications (RemoteApp) and per-resource redirections.
//
// Before it opens the RDP client on a tunnel, the agent asks the bastion for
// the resource's profile (GET /api/tunnel/rdp-profile/<id>, Enterprise): the
// application to open instead of the desktop, and which device redirections
// (clipboard, printers, drives) to ask for — all off unless the resource says
// otherwise. A resource never given a profile, an older bastion or one
// without the license answer 404/403: the agent then keeps its local settings.
//
// The client is only asked for these redirections: the RDP server's own
// policy (GPO, RemoteApp allow-list) remains what enforces them.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type rdpRemoteApp struct {
	Program string `json:"program"`
	Args    string `json:"args"`
	Workdir string `json:"workdir"`
	Name    string `json:"name"`
}

type rdpProfile struct {
	RemoteApp *rdpRemoteApp `json:"remoteApp"`
	Clipboard bool          `json:"clipboard"`
	Printers  bool          `json:"printers"`
	Drives    bool          `json:"drives"`
}

// fetchRDPProfile returns nil (and no error) when the bastion has no profile
// for the resource or does not offer them.
func fetchRDPProfile(serverURL, token string, resourceID int, insecureTLS bool) (*rdpProfile, error) {
	if resourceID <= 0 || strings.TrimSpace(token) == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	endpoint := strings.TrimRight(serverURL, "/") + "/api/tunnel/rdp-profile/" + url.PathEscape(fmt.Sprint(resourceID))
	var profile rdpProfile
	err := requestAPIJSON(ctx, "GET", endpoint, token, nil, insecureTLS, 64*1024, &profile)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "HTTP 404") || strings.Contains(msg, "HTTP 403") {
			return nil, nil
		}
		return nil, err
	}
	if profile.RemoteApp != nil && strings.TrimSpace(profile.RemoteApp.Program) == "" {
		profile.RemoteApp = nil
	}
	return &profile, nil
}

// clean keeps one line of printable text: profile values become .rdp lines and
// command-line arguments.
func clean(v string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(v))
}

// rdpRedirections: the profile's when there is one, else the local settings.
func rdpRedirections(cfg Config, profile *rdpProfile) (clipboard, printers, drives bool) {
	if profile == nil {
		return cfg.RDPClipboard, false, false
	}
	return profile.Clipboard, profile.Printers, profile.Drives
}

// remoteAppRDPLines: the .rdp lines that open one application instead of the
// desktop.
func remoteAppRDPLines(app *rdpRemoteApp) string {
	var b strings.Builder
	name := clean(app.Name)
	if name == "" {
		name = clean(app.Program)
	}
	b.WriteString("remoteapplicationmode:i:1\r\n")
	b.WriteString("remoteapplicationprogram:s:" + clean(app.Program) + "\r\n")
	b.WriteString("remoteapplicationname:s:" + name + "\r\n")
	if args := clean(app.Args); args != "" {
		b.WriteString("remoteapplicationcmdline:s:" + args + "\r\n")
	}
	if dir := clean(app.Workdir); dir != "" {
		b.WriteString("remoteapplicationexpandworkingdir:i:1\r\n")
		b.WriteString("shell working directory:s:" + dir + "\r\n")
	}
	// A path (rather than a ||alias of the server's allow-list) needs the
	// server to accept unlisted programs; the client must not refuse first.
	b.WriteString("disableremoteappcapscheck:i:1\r\n")
	b.WriteString("alternate shell:s:rdpinit.exe\r\n")
	return b.String()
}

// FreeRDP 2 and 3 spell /app differently; ask the client once.
var freeRDPMajor = struct {
	sync.Mutex
	seen map[string]int
}{seen: map[string]int{}}

func freeRDPVersion(path string) int {
	freeRDPMajor.Lock()
	defer freeRDPMajor.Unlock()
	if v, ok := freeRDPMajor.seen[path]; ok {
		return v
	}
	v := 3
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput(); err == nil || len(out) > 0 {
		v = parseFreeRDPMajor(string(out))
	}
	freeRDPMajor.seen[path] = v
	return v
}

// parseFreeRDPMajor reads "This is FreeRDP version 2.11.5 (...)" (3 when it
// cannot tell: current clients).
func parseFreeRDPMajor(out string) int {
	i := strings.Index(out, "version ")
	if i >= 0 && i+8 < len(out) && out[i+8] >= '1' && out[i+8] <= '9' {
		return int(out[i+8] - '0')
	}
	return 3
}

// remoteAppFreeRDPArgs: the FreeRDP options that open the application.
func remoteAppFreeRDPArgs(app *rdpRemoteApp, major int) []string {
	program, name := clean(app.Program), clean(app.Name)
	if name == "" {
		name = program
	}
	args, dir := clean(app.Args), clean(app.Workdir)
	if major >= 3 {
		opt := "/app:program:" + program + ",name:" + name
		if args != "" {
			opt += ",cmd:" + args
		}
		if dir != "" {
			opt += ",workdir:" + dir
		}
		return []string{opt}
	}
	out := []string{"/app:" + program, "/app-name:" + name}
	if args != "" {
		out = append(out, "/app-cmd:"+args)
	}
	return out
}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return ""
}
