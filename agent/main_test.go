package main

import (
	"os"
	"testing"
)

// TestMain keeps tests from ever opening a real confirmation dialog on the
// developer's desktop (deeplink_prompt_*.go): no dialog is available, so a
// link that reaches the prompt without a terminal is refused.
func TestMain(m *testing.M) {
	guiConfirm = func(string, confirmation) (bool, bool) { return false, false }
	os.Exit(m.Run())
}
