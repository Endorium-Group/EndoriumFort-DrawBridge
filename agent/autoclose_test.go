package main

import (
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time      { return c.t }
func (c *fakeClock) add(d time.Duration) { c.t = c.t.Add(d) }

// probeFunc returns a health probe whose result is controlled by *ok and which
// counts calls via *calls.
func probeFunc(ok *bool, calls *int) func() bool {
	return func() bool {
		*calls++
		return *ok
	}
}

func newTestAutoCloser(clk *fakeClock, ok *bool, calls *int) *autoCloser {
	return newAutoCloser(clk.now, probeFunc(ok, calls))
}

func TestAutoCloseCleanExit(t *testing.T) {
	clk := &fakeClock{t: time.Unix(0, 0)}
	ok, calls := true, 0
	ac := newTestAutoCloser(clk, &ok, &calls)

	// Active session, then the client disconnects with the backend still healthy.
	if act := ac.step(1, 1, true); act.stop {
		t.Fatalf("active session should not stop: %+v", act)
	}
	clk.add(time.Second)
	if act := ac.step(0, 1, true); act.stop || act.notice != "" {
		t.Fatalf("clean idle start should wait quietly: %+v", act)
	}
	clk.add(3 * time.Second)
	act := ac.step(0, 1, true)
	if !act.stop || act.reason != "session_ended" {
		t.Fatalf("expected session_ended after grace, got %+v", act)
	}
}

func TestAutoCloseBackendOutageThenTimeout(t *testing.T) {
	clk := &fakeClock{t: time.Unix(0, 0)}
	ok, calls := false, 0 // backend unreachable
	ac := newTestAutoCloser(clk, &ok, &calls)

	ac.step(1, 1, true) // active session
	clk.add(time.Second)
	act := ac.step(0, 1, true) // session ends while backend is down
	if act.stop {
		t.Fatalf("outage should not close immediately: %+v", act)
	}
	if act.notice != "reconnect_waiting" {
		t.Fatalf("expected reconnect_waiting notice, got %+v", act)
	}

	// Still within the reconnect window: stay open.
	clk.add(10 * time.Second)
	if act := ac.step(0, 1, true); act.stop {
		t.Fatalf("should stay open within reconnect window: %+v", act)
	}

	// Past the reconnect window: close.
	clk.add(60 * time.Second)
	act = ac.step(0, 1, true)
	if !act.stop || act.reason != "reconnect_timeout" {
		t.Fatalf("expected reconnect_timeout, got %+v", act)
	}
}

func TestAutoCloseReconnectResets(t *testing.T) {
	clk := &fakeClock{t: time.Unix(0, 0)}
	ok, calls := false, 0
	ac := newTestAutoCloser(clk, &ok, &calls)

	ac.step(1, 1, true)
	clk.add(time.Second)
	if act := ac.step(0, 1, true); act.notice != "reconnect_waiting" {
		t.Fatalf("expected reconnect_waiting, got %+v", act)
	}

	// A new connection arrives: the reconnect state must reset.
	if act := ac.step(1, 1, true); act.stop {
		t.Fatalf("reconnection should reset, not stop: %+v", act)
	}

	// A subsequent clean exit (backend healthy) must close normally.
	ok = true
	clk.add(time.Second)
	if act := ac.step(0, 1, true); act.stop {
		t.Fatalf("clean idle start should wait: %+v", act)
	}
	clk.add(3 * time.Second)
	act := ac.step(0, 1, true)
	if !act.stop || act.reason != "session_ended" {
		t.Fatalf("expected session_ended after reconnect+clean exit, got %+v", act)
	}
}

func TestAutoCloseIdleTimeout(t *testing.T) {
	clk := &fakeClock{t: time.Unix(0, 0)}
	ok, calls := true, 0 // backend healthy so only the idle timeout applies
	ac := newTestAutoCloser(clk, &ok, &calls)

	if act := ac.step(0, 0, true); act.stop {
		t.Fatalf("should wait while never connected: %+v", act)
	}
	clk.add(30 * time.Second)
	act := ac.step(0, 0, true)
	if !act.stop || act.reason != "idle_timeout" {
		t.Fatalf("expected idle_timeout, got %+v", act)
	}
}

func TestAutoCloseBackendLostBeforeConnection(t *testing.T) {
	clk := &fakeClock{t: time.Unix(0, 0)}
	ok, calls := false, 0 // backend unreachable from the start
	ac := newTestAutoCloser(clk, &ok, &calls)

	// Three failing probes, one per health interval, before the idle timeout.
	if act := ac.step(0, 0, true); act.stop { // probe fail #1
		t.Fatalf("one failure should not close: %+v", act)
	}
	clk.add(5 * time.Second)
	if act := ac.step(0, 0, true); act.stop { // #2
		t.Fatalf("two failures should not close: %+v", act)
	}
	clk.add(5 * time.Second)
	act := ac.step(0, 0, true) // #3
	if !act.stop || act.reason != "backend_lost" {
		t.Fatalf("expected backend_lost after repeated failures, got %+v", act)
	}
	if calls != 3 {
		t.Fatalf("expected 3 health probes, got %d", calls)
	}
}

func TestAutoCloseListenerStopped(t *testing.T) {
	clk := &fakeClock{t: time.Unix(0, 0)}
	ok, calls := true, 0
	ac := newTestAutoCloser(clk, &ok, &calls)

	act := ac.step(0, 0, false)
	if !act.stop || act.reason != "listener_stopped" {
		t.Fatalf("expected listener_stopped, got %+v", act)
	}
}
