// Command endoriumfort-agent-gui is a standalone windowed terminal for the
// EndoriumFort agent. It embeds a VT100 terminal (Fyne) that runs the existing
// endoriumfort-agent CLI inside a pseudo-terminal, so the interactive console and
// tunnel logs get their own application window, Dock/taskbar entry, and icon on
// macOS, Windows, and Linux. The CLI binary remains the source of truth; this app
// only hosts it.
package main

import (
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/widget"
	"github.com/fyne-io/terminal"
)

//go:embed appicon.png
var iconBytes []byte

// version is set at build time via -ldflags "-X main.version=x.y.z".
var version = "dev"

func main() {
	a := app.NewWithID("space.endorium.agent.gui")
	icon := fyne.NewStaticResource("endoriumfort-agent.png", iconBytes)
	a.SetIcon(icon)

	w := a.NewWindow("EndoriumFort Agent v" + version)
	w.SetIcon(icon)
	w.Resize(fyne.NewSize(920, 560))

	term := terminal.New()
	w.SetContent(term)

	proc, err := startCLIPTY(locateCLI(), cliArgs())
	if err != nil {
		w.SetContent(widget.NewLabel("Impossible de lancer l'agent EndoriumFort :\n" + err.Error()))
	} else {
		// Keep the pseudo-terminal sized to the widget.
		configCh := make(chan terminal.Config, 4)
		term.AddListener(configCh)
		go func() {
			for cfg := range configCh {
				if cfg.Rows > 0 && cfg.Columns > 0 {
					proc.resize(uint16(cfg.Rows), uint16(cfg.Columns))
				}
			}
		}()

		// When the CLI exits (Ctrl+C, end of session), close the app window.
		go func() {
			_ = term.RunWithConnection(proc.in, proc.out)
			fyne.Do(a.Quit)
		}()
	}

	w.ShowAndRun()
	if proc != nil {
		proc.close()
	}
}

// cliArgs maps the GUI's own arguments onto the CLI. A deep-link URL is turned
// into the CLI's `open-link <url>` command; anything else is passed through so
// the GUI can front any CLI subcommand. No arguments means interactive mode.
func cliArgs() []string {
	args := os.Args[1:]
	if len(args) > 0 && strings.HasPrefix(strings.ToLower(strings.TrimSpace(args[0])), "endoriumfort://") {
		return []string{"open-link", args[0]}
	}
	return args
}

// locateCLI finds the endoriumfort-agent executable next to the GUI binary first
// (installer layout), then falls back to PATH.
func locateCLI() string {
	names := cliNames()
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, name := range names {
			candidate := filepath.Join(dir, name)
			if isExecutable(candidate) {
				return candidate
			}
		}
	}
	for _, name := range names {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return names[len(names)-1]
}

func cliNames() []string {
	if runtime.GOOS == "windows" {
		return []string{"endoriumfort-agent.exe"}
	}
	// The macOS bundle ships the CLI as endoriumfort-agent-bin; system installs
	// expose it as endoriumfort-agent.
	return []string{"endoriumfort-agent-bin", "endoriumfort-agent"}
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}
