//go:build windows

package main

import (
	"io"
	"os"
	"syscall"

	"github.com/ActiveState/termtest/conpty"
)

// ptyProcess is a CLI process attached to a ConPTY, exposed as the read/write
// ends the Fyne terminal widget consumes.
type ptyProcess struct {
	in     io.WriteCloser
	out    io.Reader
	resize func(rows, cols uint16)
	close  func()
}

func startCLIPTY(path string, args []string) (*ptyProcess, error) {
	cpty, err := conpty.New(80, 25)
	if err != nil {
		return nil, err
	}

	if _, _, err := cpty.Spawn(path, args, &syscall.ProcAttr{Env: os.Environ()}); err != nil {
		_ = cpty.Close()
		return nil, err
	}

	return &ptyProcess{
		in:  cpty.InPipe(),
		out: cpty.OutPipe(),
		resize: func(rows, cols uint16) {
			_ = cpty.Resize(cols, rows)
		},
		close: func() {
			_ = cpty.Close()
		},
	}, nil
}
