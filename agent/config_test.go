package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestConfigLoadMissingReturnsDefaults(t *testing.T) {
	t.Setenv("EF_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("missing file should not error: %v", err)
	}
	if !reflect.DeepEqual(cfg, defaultConfig()) {
		t.Fatalf("expected defaults, got %+v", cfg)
	}
}

func TestConfigSaveLoadRoundTrip(t *testing.T) {
	t.Setenv("EF_CONFIG", filepath.Join(t.TempDir(), "cfg.json"))
	want := defaultConfig()
	want.AutoCloseEnabled = false
	want.AutoCloseReconnectWindowSeconds = 120
	want.ConnectionRetryAttempts = 7
	if err := saveConfig(want); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := loadConfig()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round-trip mismatch: got %+v want %+v", got, want)
	}
}

func TestConfigPartialFileKeepsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cfg.json")
	t.Setenv("EF_CONFIG", path)
	// Only one field set; the rest must fall back to defaults.
	if err := os.WriteFile(path, []byte(`{"connection_retry_attempts": 9}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.ConnectionRetryAttempts != 9 {
		t.Errorf("retry attempts = %d, want 9", cfg.ConnectionRetryAttempts)
	}
	if cfg.AutoCloseIdleTimeoutSeconds != defaultConfig().AutoCloseIdleTimeoutSeconds {
		t.Errorf("idle timeout should keep default, got %d", cfg.AutoCloseIdleTimeoutSeconds)
	}
}

func TestConfigClampsOutOfRange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cfg.json")
	t.Setenv("EF_CONFIG", path)
	if err := os.WriteFile(path, []byte(`{"connection_retry_attempts": 999, "autoclose_idle_timeout_seconds": 0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	d := defaultConfig()
	if cfg.ConnectionRetryAttempts != d.ConnectionRetryAttempts {
		t.Errorf("out-of-range retry not clamped: %d", cfg.ConnectionRetryAttempts)
	}
	if cfg.AutoCloseIdleTimeoutSeconds != d.AutoCloseIdleTimeoutSeconds {
		t.Errorf("zero idle timeout not clamped: %d", cfg.AutoCloseIdleTimeoutSeconds)
	}
}

func TestSettingKeysSetValidAndInvalid(t *testing.T) {
	cfg := defaultConfig()

	boolKey, _ := findSettingKey("autoclose.enabled")
	if err := boolKey.set(&cfg, "false"); err != nil || cfg.AutoCloseEnabled {
		t.Fatalf("set bool false failed: err=%v val=%v", err, cfg.AutoCloseEnabled)
	}
	if err := boolKey.set(&cfg, "notabool"); err == nil {
		t.Fatal("expected error for invalid bool")
	}

	intKey, _ := findSettingKey("connection.retry-attempts")
	if err := intKey.set(&cfg, "5"); err != nil || cfg.ConnectionRetryAttempts != 5 {
		t.Fatalf("set int 5 failed: err=%v val=%d", err, cfg.ConnectionRetryAttempts)
	}
	if err := intKey.set(&cfg, "0"); err == nil {
		t.Fatal("expected error for retry attempts below range")
	}
	if err := intKey.set(&cfg, "11"); err == nil {
		t.Fatal("expected error for retry attempts above range")
	}

	if _, ok := findSettingKey("does.not.exist"); ok {
		t.Fatal("unknown key should not be found")
	}
}

func TestSettingRDPDrivesAsksOrNeverShares(t *testing.T) {
	cfg := defaultConfig()
	key, ok := findSettingKey("rdp.drives")
	if !ok || key.get(cfg) != "ask" {
		t.Fatalf("known: %v, default %q, want ask", ok, cfg.RDPDrives)
	}
	if err := key.set(&cfg, "never"); err != nil || key.get(cfg) != "never" {
		t.Fatalf("never: %v, now %q", err, key.get(cfg))
	}
	if err := key.set(&cfg, "always"); err == nil {
		t.Fatal("always accepted")
	}

	path := filepath.Join(t.TempDir(), "cfg.json")
	t.Setenv("EF_CONFIG", path)
	for file, want := range map[string]string{"{}": "ask", `{"rdp_drives":"never"}`: "never", `{"rdp_drives":"always"}`: "ask"} {
		if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
		if cfg, err := loadConfig(); err != nil || cfg.RDPDrives != want {
			t.Errorf("%s: %q %v, want %q", file, cfg.RDPDrives, err, want)
		}
	}
}

func TestParseSetArgs(t *testing.T) {
	cases := []struct {
		args      []string
		wantKey   string
		wantValue string
		wantErr   bool
	}{
		{[]string{"connection.retry-attempts", "5"}, "connection.retry-attempts", "5", false},
		{[]string{"connection.retry-attempts=5"}, "connection.retry-attempts", "5", false},
		{[]string{"autoclose.enabled=false"}, "autoclose.enabled", "false", false},
		{[]string{"=oops"}, "", "", true},
		{[]string{"noequals"}, "", "", true},
		{[]string{"a", "b", "c"}, "", "", true},
	}
	for _, c := range cases {
		k, v, err := parseSetArgs(c.args)
		if c.wantErr {
			if err == nil {
				t.Errorf("parseSetArgs(%v) expected error", c.args)
			}
			continue
		}
		if err != nil || k != c.wantKey || v != c.wantValue {
			t.Errorf("parseSetArgs(%v) = (%q,%q,%v), want (%q,%q,nil)", c.args, k, v, err, c.wantKey, c.wantValue)
		}
	}
}
