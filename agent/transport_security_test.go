package main

import (
	"testing"
)

func TestZeroBytes(t *testing.T) {
	buf := []byte("supersecret")
	zeroBytes(buf)
	for i, b := range buf {
		if b != 0 {
			t.Fatalf("expected zero at index %d", i)
		}
	}
}
