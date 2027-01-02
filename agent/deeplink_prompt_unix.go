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
// kdialog on Linux. The texts go as arguments, never into a script or markup.
// "No" is the default button.
func nativeConfirmDialog(title string, c confirmation) (ok, available bool) {
	text := strings.TrimSpace(c.text) + "\n\n" + c.question
	if runtime.GOOS == "darwin" {
		return runDialog(exec.Command("osascript",
			"-e", "on run argv",
			"-e", "display dialog (item 2 of argv) with title (item 1 of argv) buttons {item 3 of argv, item 4 of argv} default button 1 cancel button 1 with icon caution",
			"-e", "end run",
			title, text, c.no, c.yes))
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return false, false
	}
	if p, err := exec.LookPath("zenity"); err == nil {
		return runDialog(exec.Command(p, "--question", "--no-markup", "--default-cancel",
			"--title", title, "--text", text, "--ok-label", c.yes, "--cancel-label", c.no))
	}
	if p, err := exec.LookPath("kdialog"); err == nil {
		// Its yes/no question answers yes to the Enter key, and "\n" in a text
		// makes a new line.
		cmd := exec.Command(p, "--title", title, "--menu", strings.ReplaceAll(text, `\`, `\\`),
			"no", c.no, "yes", c.yes, "--default", c.no)
		var answer strings.Builder
		cmd.Stdout = &answer
		ok, available = runDialog(cmd)
		return ok && strings.TrimSpace(answer.String()) == "yes", available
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
