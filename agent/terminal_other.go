//go:build !windows

package main

import "os/exec"

// newConsoleCommand is only used on Windows (terminal_windows.go).
func newConsoleCommand(path string, args ...string) *exec.Cmd {
	return exec.Command(path, args...)
}
