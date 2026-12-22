package main

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// newConsoleCommand starts a console program in a console window of its own,
// without going through cmd.exe (whose parser reads & and |).
func newConsoleCommand(path string, args ...string) *exec.Cmd {
	cmd := exec.Command(path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE}
	return cmd
}
