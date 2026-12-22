//go:build !windows

package main

import (
	"io"
	"os"
	"os/exec"

	"github.com/creack/pty"
)

// ptyProcess is a CLI process attached to a pseudo-terminal, exposed as the
// read/write ends the Fyne terminal widget consumes.
type ptyProcess struct {
	in     io.WriteCloser
	out    io.Reader
	resize func(rows, cols uint16)
	close  func()
}

func startCLIPTY(path string, args []string) (*ptyProcess, error) {
	c := exec.Command(path, args...)
	c.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")

	f, err := pty.Start(c)
	if err != nil {
		return nil, err
	}

	return &ptyProcess{
		in:  eraseTranslatingWriter{f},
		out: f,
		resize: func(rows, cols uint16) {
			_ = pty.Setsize(f, &pty.Winsize{Rows: rows, Cols: cols})
		},
		close: func() {
			_ = f.Close()
			if c.Process != nil {
				_ = c.Process.Kill()
			}
		},
	}, nil
}

// eraseTranslatingWriter rewrites the Fyne terminal's Backspace byte (0x08 / BS)
// to 0x7f (DEL) before it reaches the pty. Unix line discipline erases on DEL by
// default, so without this the console prints "^H" instead of deleting characters.
type eraseTranslatingWriter struct {
	w io.WriteCloser
}

func (e eraseTranslatingWriter) Write(p []byte) (int, error) {
	needsTranslation := false
	for _, b := range p {
		if b == 0x08 {
			needsTranslation = true
			break
		}
	}
	if !needsTranslation {
		return e.w.Write(p)
	}

	out := make([]byte, len(p))
	for i, b := range p {
		if b == 0x08 {
			out[i] = 0x7f
		} else {
			out[i] = b
		}
	}
	n, err := e.w.Write(out)
	if n > len(p) {
		n = len(p)
	}
	return n, err
}

func (e eraseTranslatingWriter) Close() error {
	return e.w.Close()
}
