package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestManageLoopRequestsShutdown(t *testing.T) {
	for _, input := range []string{"quit\n", "exit\n", "", "list\n", "quit"} {
		t.Run(fmt.Sprintf("input=%q", input), func(t *testing.T) {
			ctx, requestStop := context.WithCancel(context.Background())
			defer requestStop()
			manager := newTunnelManager("https://example.invalid", "fake-token", false)
			runManageLoop(manager, strings.NewReader(input), requestStop)
			if ctx.Err() != context.Canceled {
				t.Fatal("management loop returned without requesting shutdown")
			}
		})
	}
}

func TestManageLoopConcurrentShutdown(t *testing.T) {
	ctx, requestStop := context.WithCancel(context.Background())
	defer requestStop()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	manager := newTunnelManager("https://example.invalid", "fake-token", false)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		runManageLoop(manager, reader, requestStop)
	}()
	go func() {
		defer wg.Done()
		requestStop()
		_, _ = io.WriteString(writer, "quit\n")
		_ = writer.Close()
	}()
	wg.Wait()
	if ctx.Err() != context.Canceled {
		t.Fatal("concurrent requests did not cancel the context")
	}
}

// Exercise the real startTunnels coordination in a subprocess: panics and OS
// signals must not escape into the test runner or interfere with other tests.
func TestStartTunnelsShutdown(t *testing.T) {
	if os.Getenv("EF_SHUTDOWN_TEST_HELPER") == "1" {
		// Port 0 is rejected before listening; no backend or socket is needed
		// to exercise the shutdown bug, which was independent of tunnel state.
		startTunnels("https://example.invalid", "fake-token", []TunnelBinding{{LocalPort: 0}}, false, true, os.Getenv("EF_SHUTDOWN_TEST_TUI") == "true", false)
		return
	}
	tests := []struct {
		name   string
		input  string
		signal os.Signal
		tui    bool
	}{
		{name: "quit", input: "quit\n"},
		{name: "exit", input: "exit\n"},
		{name: "EOF"},
		{name: "quit-with-tui", input: "quit\n", tui: true},
		{name: "SIGINT", signal: os.Interrupt},
		{name: "SIGTERM", signal: syscall.SIGTERM},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.signal != nil && runtime.GOOS == "windows" {
				t.Skip("Go does not support sending these process signals on Windows")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStartTunnelsShutdown$")
			cmd.Env = append(os.Environ(), "EF_SHUTDOWN_TEST_HELPER=1", fmt.Sprintf("EF_SHUTDOWN_TEST_TUI=%t", tt.tui))
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			output := &shutdownTestOutput{ready: make(chan struct{})}
			cmd.Stdout = output
			cmd.Stderr = output
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			select {
			case <-output.ready:
			case <-ctx.Done():
				_ = cmd.Wait()
				t.Fatalf("management loop did not start: %s", output.String())
			}
			if tt.signal != nil {
				if err := cmd.Process.Signal(tt.signal); err != nil {
					cancel()
					_ = cmd.Wait()
					t.Fatal(err)
				}
			} else {
				_, _ = io.WriteString(input, tt.input)
				_ = input.Close()
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("shutdown failed: %v\n%s", err, output.String())
			}
			if strings.Contains(output.String(), "panic:") {
				t.Fatalf("shutdown panicked:\n%s", output.String())
			}
		})
	}
}

type shutdownTestOutput struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	once  sync.Once
	ready chan struct{}
}

func (w *shutdownTestOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.buf.Write(p)
	if bytes.Contains(w.buf.Bytes(), []byte("Mode manage actif:")) {
		w.once.Do(func() { close(w.ready) })
	}
	return n, err
}

func (w *shutdownTestOutput) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}
