//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// nativeConfirmDialog asks in a desktop dialog: AppleScript on macOS, zenity or
// kdialog on Linux. The text goes as an argument, never into a script or
// markup. "Refuser" is the default answer.
func nativeConfirmDialog(title, text string) (ok, available bool) {
	text = strings.TrimSpace(text) + "\n\nOuvrir cette connexion ?"
	if runtime.GOOS == "darwin" {
		return runDialog(exec.Command("osascript",
			"-e", "on run argv",
			"-e", `display dialog (item 2 of argv) with title (item 1 of argv) buttons {"Refuser", "Ouvrir"} default button "Refuser" cancel button "Refuser" with icon caution`,
			"-e", "end run",
			title, text))
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return false, false
	}
	if p, err := exec.LookPath("zenity"); err == nil {
		return runDialog(exec.Command(p, "--question", "--no-markup", "--default-cancel",
			"--title", title, "--text", text, "--ok-label", "Ouvrir", "--cancel-label", "Refuser"))
	}
	if p, err := exec.LookPath("kdialog"); err == nil {
		return runDialog(exec.Command(p, "--title", title, "--warningyesno", text,
			"--yes-label", "Ouvrir", "--no-label", "Refuser"))
	}
	return false, false
}

// runDialog: exit 0 means accepted, 1 means refused, anything else (or a
// missing program) means no dialog could be shown.
func runDialog(cmd *exec.Cmd) (ok, available bool) {
	err := cmd.Run()
	if err == nil {
		return true, true
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, true
	}
	return false, false
}
