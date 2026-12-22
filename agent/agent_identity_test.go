package main

import (
	"net/http"
	"runtime"
	"testing"
)

func TestSetAgentIdentityHeaders(t *testing.T) {
	h := http.Header{}
	setAgentIdentityHeaders(h)

	if got := h.Get(headerAgentOS); got != runtime.GOOS {
		t.Errorf("%s = %q, want %q", headerAgentOS, got, runtime.GOOS)
	}
	if got := h.Get(headerAgentArch); got != runtime.GOARCH {
		t.Errorf("%s = %q, want %q", headerAgentArch, got, runtime.GOARCH)
	}
	if got := h.Get(headerAgentVersion); got != version {
		t.Errorf("%s = %q, want %q", headerAgentVersion, got, version)
	}
}
