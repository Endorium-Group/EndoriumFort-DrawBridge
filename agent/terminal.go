package main

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func isSSHProtocol(proto string) bool {
	return strings.EqualFold(strings.TrimSpace(proto), "ssh")
}

// sshHostKeyAlias returns a stable host-key identity for a resource so ssh does
// not treat each ephemeral loopback port as a brand-new host. Keyed by server
// host + resource id, it maps to the same real target across sessions and ports.
func sshHostKeyAlias(serverURL string, resourceID int) string {
	host := strings.TrimSpace(serverURL)
	if u, err := url.Parse(serverURL); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	host = sanitizeAliasHost(host)
	if host == "" {
		return fmt.Sprintf("endoriumfort-r%d", resourceID)
	}
	return fmt.Sprintf("endoriumfort-%s-r%d", host, resourceID)
}

// sshCommandArgs builds the argv for the ssh client pointed at the local
// tunnel. A non-empty alias pins host-key verification to a stable name
// (HostKeyAlias) instead of the ephemeral [127.0.0.1]:port, avoiding repeated
// prompts and known_hosts churn while keeping key-change detection
// (accept-new). The user must pass validSSHLogin; openSSHTerminal checks it.
func sshCommandArgs(localPort int, user, alias string) []string {
	args := []string{"ssh"}
	if a := strings.TrimSpace(alias); a != "" {
		args = append(args, "-o", "HostKeyAlias="+a, "-o", "StrictHostKeyChecking=accept-new")
	}
	// "--" ends ssh's options: the target can never be read as one.
	args = append(args, "-p", strconv.Itoa(localPort), "--")
	target := "127.0.0.1"
	if u := strings.TrimSpace(user); u != "" {
		target = u + "@" + target
	}
	return append(args, target)
}

// openSSHTerminal spawns a native terminal window running the ssh client against
// the local tunnel. It returns as soon as the terminal has been launched; the
// interactive ssh session lives inside the new window.
func openSSHTerminal(localPort int, user, alias string) error {
	user = strings.TrimSpace(user)
	if !validSSHLogin(user) {
		return fmt.Errorf("utilisateur SSH refusé : %q", user)
	}
	args := sshCommandArgs(localPort, user, alias)
	if err := checkLaunchArgs(args); err != nil {
		return err
	}

	switch runtime.GOOS {
	case "darwin":
		return openSSHTerminalDarwin(args)
	case "windows":
		return openSSHTerminalWindows(args)
	default:
		return openSSHTerminalLinux(args)
	}
}

// openSSHTerminalDarwin drives Terminal.app through AppleScript so the ssh
// command runs in a fresh, focused window. The window closes once ssh exits —
// whether the user typed exit, the session dropped, or they aborted with Ctrl+C.
// `do script` runs a shell command line, so every word is shell-quoted.
func openSSHTerminalDarwin(args []string) error {
	return exec.Command("osascript", "-e", darwinTerminalScript(args)).Start()
}

func darwinTerminalScript(args []string) string {
	return fmt.Sprintf("tell application \"Terminal\"\n"+
		"activate\n"+
		"set theTab to do script %s\n"+
		"repeat while busy of theTab\n"+
		"delay 0.5\n"+
		"end repeat\n"+
		"try\n"+
		"close (first window whose tabs contains theTab)\n"+
		"end try\n"+
		"end tell", appleScriptString(shellLine(args)))
}

// openSSHTerminalWindows prefers Windows Terminal and falls back to ssh in a
// console window of its own. Both close when ssh exits. Nothing goes through
// cmd.exe: ssh is started directly (newConsoleCommand), and wt only receives
// arguments checkLaunchArgs accepted, so none holds its ';' separator.
func openSSHTerminalWindows(args []string) error {
	if path, err := exec.LookPath("wt.exe"); err == nil {
		return exec.Command(path, args...).Start()
	}
	sshPath, err := exec.LookPath(args[0])
	if err != nil {
		return fmt.Errorf("client ssh introuvable : %w", err)
	}
	return newConsoleCommand(sshPath, args[1:]...).Start()
}

func isRDPProtocol(proto string) bool {
	return strings.EqualFold(strings.TrimSpace(proto), "rdp")
}

func boolField(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// writeRDPFile writes a minimal .rdp connection file for the local tunnel and
// returns its path. It never stores a password: the RDP client prompts for
// credentials, consistent with the agent's credential policy. Certificate and
// redirection behavior follow the local config.
func writeRDPFile(localPort int, user string, cfg Config, profile *rdpProfile) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "full address:s:127.0.0.1:%d\r\n", localPort)
	// clean: a CR/LF in the user name would add lines to the file
	// (drivestoredirect:s:*, alternate shell…).
	if u := clean(user); u != "" {
		fmt.Fprintf(&b, "username:s:%s\r\n", u)
	}
	b.WriteString("screen mode id:i:2\r\n")
	b.WriteString("prompt for credentials:i:1\r\n")
	// authentication level 0 connects without a certificate warning (the tunnel
	// to 127.0.0.1 is loopback); other policies keep the warning (level 2).
	if cfg.RDPCertPolicy == "ignore" {
		b.WriteString("authentication level:i:0\r\n")
	} else {
		b.WriteString("authentication level:i:2\r\n")
	}
	clipboard, printers, drives := rdpRedirections(cfg, profile)
	b.WriteString("redirectclipboard:i:" + boolField(clipboard) + "\r\n")
	// Always there: mstsc decides on a missing line.
	if drives {
		b.WriteString("drivestoredirect:s:*\r\n")
	} else {
		b.WriteString("drivestoredirect:s:\r\n")
	}
	if profile != nil {
		b.WriteString("redirectprinters:i:" + boolField(printers) + "\r\n")
		b.WriteString("redirectcomports:i:0\r\nredirectsmartcards:i:0\r\n")
	}
	// A published application has no desktop to resize.
	if cfg.RDPDynamicResolution && (profile == nil || profile.RemoteApp == nil) {
		b.WriteString("dynamic resolution:i:1\r\n")
	}
	if profile != nil && profile.RemoteApp != nil {
		b.WriteString(remoteAppRDPLines(profile.RemoteApp))
	}

	sweepRDPFiles(os.TempDir(), time.Now())
	f, err := os.CreateTemp("", rdpFilePattern)
	if err != nil {
		return "", err
	}
	if _, err := f.WriteString(b.String()); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return f.Name(), nil
}

// openRDPClient launches the native RDP client against the local tunnel: the
// built-in mstsc on Windows, FreeRDP (Apache-2.0, commercially unencumbered) on
// macOS and Linux. profile may be nil.
func openRDPClient(localPort int, user string, profile *rdpProfile) error {
	if !validRDPLogin(user) {
		return fmt.Errorf("utilisateur RDP refusé : %q", user)
	}
	cfg := loadRuntimeConfig()
	if runtime.GOOS == "windows" {
		return openRDPClientMSTSC(localPort, user, cfg, profile)
	}
	return openRDPClientFreeRDP(localPort, user, cfg, profile)
}

// openRDPClientMSTSC hands a generated .rdp file to the built-in Windows client
// so the username is prefilled.
func openRDPClientMSTSC(localPort int, user string, cfg Config, profile *rdpProfile) error {
	file, err := writeRDPFile(localPort, user, cfg, profile)
	if err != nil {
		return err
	}
	if err := exec.Command("mstsc", file).Start(); err != nil {
		_ = os.Remove(file)
		return err
	}
	// mstsc reads the file when it starts: remove it once that is done. If
	// the agent stops first, the next launch sweeps it (sweepRDPFiles).
	go func() {
		time.Sleep(rdpFileGrace)
		_ = os.Remove(file)
	}()
	return nil
}

// freeRDPArgs builds the FreeRDP command line for the local tunnel, applying the
// certificate policy and redirection options from the config.
func freeRDPArgs(localPort int, user string, cfg Config, profile *rdpProfile, major int) []string {
	args := []string{fmt.Sprintf("/v:127.0.0.1:%d", localPort)}
	if u := clean(user); u != "" {
		args = append(args, "/u:"+u)
	}
	switch cfg.RDPCertPolicy {
	case "ignore":
		args = append(args, "/cert:ignore")
	case "tofu":
		args = append(args, "/cert:tofu")
	}
	clipboard, printers, drives := rdpRedirections(cfg, profile)
	if clipboard {
		args = append(args, "/clipboard")
	}
	if printers {
		args = append(args, "/printer")
	}
	if drives {
		if home := homeDir(); home != "" {
			args = append(args, "/drive:home,"+home)
		}
	}
	if profile != nil && profile.RemoteApp != nil {
		args = append(args, remoteAppFreeRDPArgs(profile.RemoteApp, major)...)
	} else if cfg.RDPDynamicResolution {
		// A published application has no desktop to resize.
		args = append(args, "/dynamic-resolution")
	}
	return args
}

// lookupClientBinary finds an executable by name. It first uses PATH, then—on
// macOS—falls back to the common Homebrew locations, because a GUI-launched
// agent (deep-link via the .app) does not inherit the user's shell PATH and so
// would not otherwise see brew-installed clients like FreeRDP.
func lookupClientBinary(name string) (string, bool) {
	if path, err := exec.LookPath(name); err == nil {
		return path, true
	}
	if runtime.GOOS == "darwin" {
		for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
			candidate := filepath.Join(dir, name)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate, true
			}
		}
	}
	return "", false
}

// bundledFreeRDPPath returns the FreeRDP client shipped inside the macOS app
// bundle, if present. Layout: Contents/MacOS/endoriumfort-agent-bin alongside
// Contents/Resources/freerdp/<client>. Used before PATH so a bundled client
// wins over any system install.
func bundledFreeRDPPath() (string, bool) {
	if runtime.GOOS != "darwin" {
		return "", false
	}
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	// The CLI is often invoked through the /usr/local/bin symlink.
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	base := filepath.Join(filepath.Dir(exe), "..", "Resources", "freerdp")
	for _, name := range []string{"sdl-freerdp", "xfreerdp3", "xfreerdp"} {
		candidate := filepath.Join(base, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return filepath.Clean(candidate), true
		}
	}
	return "", false
}

// openRDPClientFreeRDP launches a FreeRDP client (Apache-2.0) against the local
// tunnel. It prefers a client bundled in the macOS app, then a system install
// (PATH or Homebrew), and falls back to Remmina on Linux.
func openRDPClientFreeRDP(localPort int, user string, cfg Config, profile *rdpProfile) error {
	path := ""
	if p, ok := bundledFreeRDPPath(); ok {
		path = p
	} else {
		for _, bin := range []string{"xfreerdp", "xfreerdp3", "sdl-freerdp", "wlfreerdp"} {
			if p, ok := lookupClientBinary(bin); ok {
				path = p
				break
			}
		}
	}
	if path != "" {
		major := 3
		if profile != nil && profile.RemoteApp != nil {
			major = freeRDPVersion(path)
		}
		return exec.Command(path, freeRDPArgs(localPort, user, cfg, profile, major)...).Start()
	}
	if runtime.GOOS != "darwin" && (profile == nil || profile.RemoteApp == nil) {
		if path, err := exec.LookPath("remmina"); err == nil {
			return exec.Command(path, "-c", remminaAddress(localPort, user)).Start()
		}
	}
	return fmt.Errorf("aucun client RDP trouvé (installez FreeRDP : 'brew install freerdp' sur macOS, 'apt install freerdp3-x11' ou 'freerdp2-x11' sur Linux)")
}

// remminaAddress leaves out a name that Remmina could take for a part of the
// address: it then asks for it. Escaping does not help, since Remmina 1.4.43
// ends the address at the first '%'.
func remminaAddress(localPort int, user string) string {
	user = strings.TrimSpace(user)
	if user == "" {
		return fmt.Sprintf("rdp://127.0.0.1:%d", localPort)
	}
	if strings.ContainsFunc(user, func(r rune) bool {
		return !unicode.In(r, unicode.L, unicode.M, unicode.N) && !strings.ContainsRune(` .-_'$&()\`, r)
	}) {
		fmt.Printf("  Saisissez ce nom de compte dans Remmina : %s\n", user)
		return fmt.Sprintf("rdp://127.0.0.1:%d", localPort)
	}
	return fmt.Sprintf("rdp://%s@127.0.0.1:%d", user, localPort)
}

// openSSHTerminalLinux launches the first available terminal emulator, passing
// the ssh command through the emulator's command separator flag.
func openSSHTerminalLinux(args []string) error {
	emulators := []struct {
		bin string
		pre []string
	}{
		{"x-terminal-emulator", []string{"-e"}},
		{"gnome-terminal", []string{"--"}},
		{"konsole", []string{"-e"}},
		{"mate-terminal", []string{"--"}},
		{"tilix", []string{"-e"}},
		{"xfce4-terminal", []string{"-x"}},
		{"alacritty", []string{"-e"}},
		{"kitty", nil},
		{"xterm", []string{"-e"}},
	}
	for _, e := range emulators {
		path, err := exec.LookPath(e.bin)
		if err != nil {
			continue
		}
		cmdArgs := append(append([]string{}, e.pre...), args...)
		return exec.Command(path, cmdArgs...).Start()
	}
	return fmt.Errorf("aucun émulateur de terminal trouvé (installez gnome-terminal, konsole ou xterm)")
}

// .rdp files hold the user name and the redirections; they live only long
// enough for mstsc to read them.
const (
	rdpFilePattern = "endoriumfort-*.rdp"
	rdpFileGrace   = time.Minute
	rdpFileMaxAge  = time.Hour
)

// sweepRDPFiles removes this agent's .rdp files left by an earlier run.
func sweepRDPFiles(dir string, now time.Time) {
	matches, _ := filepath.Glob(filepath.Join(dir, rdpFilePattern))
	for _, m := range matches {
		if info, err := os.Lstat(m); err == nil && info.Mode().IsRegular() && now.Sub(info.ModTime()) > rdpFileMaxAge {
			_ = os.Remove(m)
		}
	}
}
