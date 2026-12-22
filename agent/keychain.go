package main

import (
	"bytes"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// Native secret storage. The token is kept in the OS keychain instead of a
// file: macOS Keychain via the `security` CLI, Linux Secret Service via
// `secret-tool` (libsecret). Windows keeps the DPAPI-encrypted file. All are
// CGO-free (we shell out), and each entry is keyed by the normalized server URL
// so credentials stay scoped per server.
const keychainService = "space.endorium.agent"

// keychainKind returns the available native secret-store CLI, or "" if none.
func keychainKind() string {
	switch runtime.GOOS {
	case "darwin":
		if _, err := exec.LookPath("security"); err == nil {
			return "security"
		}
	case "linux":
		if _, err := exec.LookPath("secret-tool"); err == nil {
			return "secret-tool"
		}
	}
	return ""
}

func keychainSave(account, secret string) error {
	switch keychainKind() {
	case "security":
		return securitySave(account, secret)
	case "secret-tool":
		// secret-tool reads the secret from stdin, so it never appears in argv.
		cmd := exec.Command("secret-tool", "store", "--label",
			"EndoriumFort Agent ("+account+")", "service", keychainService, "account", account)
		cmd.Stdin = strings.NewReader(secret)
		return runQuiet(cmd)
	}
	return fmt.Errorf("aucun trousseau natif disponible")
}

func keychainLoad(account string) (string, error) {
	switch keychainKind() {
	case "security":
		out, err := exec.Command("security", "find-generic-password",
			"-s", keychainService, "-a", account, "-w").Output()
		if err != nil {
			return "", err
		}
		return strings.TrimRight(string(out), "\r\n"), nil
	case "secret-tool":
		out, err := exec.Command("secret-tool", "lookup",
			"service", keychainService, "account", account).Output()
		if err != nil {
			return "", err
		}
		return strings.TrimRight(string(out), "\r\n"), nil
	}
	return "", fmt.Errorf("aucun trousseau natif disponible")
}

func keychainDelete(account string) error {
	switch keychainKind() {
	case "security":
		return runQuiet(exec.Command("security", "delete-generic-password",
			"-s", keychainService, "-a", account))
	case "secret-tool":
		return runQuiet(exec.Command("secret-tool", "clear",
			"service", keychainService, "account", account))
	}
	return fmt.Errorf("aucun trousseau natif disponible")
}

// runQuiet runs a command and surfaces stderr in the returned error.
func runQuiet(cmd *exec.Cmd) error {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// securitySave stores the token in the macOS keychain without putting it in
// argv, where `ps` shows it: the command goes to `security -i` on stdin.
//
// No -A: the item's access list holds only /usr/bin/security, the tool that
// created it and the one the agent reads it back with, so other applications
// get an access prompt instead of reading it silently. Binding it to the
// agent's own binary (-T) needs a signed, stable binary.
// An item saved by an older version (with -A) is deleted first, so its open
// access list is not kept by -U.
//
// `security -i` exits 0 even when its command fails: the token is read back
// to check it was stored.
func securitySave(account, secret string) error {
	line, err := securityAddLine(account, secret)
	if err != nil {
		return err
	}
	_ = runQuiet(exec.Command("security", "delete-generic-password", "-s", keychainService, "-a", account))
	cmd := exec.Command("security", "-i")
	cmd.Stdin = strings.NewReader(line)
	if err := runQuiet(cmd); err != nil {
		return err
	}
	got, err := keychainLoad(account)
	if err != nil {
		return fmt.Errorf("trousseau : jeton non enregistré : %w", err)
	}
	if got != secret {
		return fmt.Errorf("trousseau : jeton relu différent")
	}
	return nil
}

// securityAddLine builds the `security -i` command. Its parser takes
// double-quoted words; a value that would need escaping is refused, and the
// caller then keeps the token in its protected file.
func securityAddLine(account, secret string) (string, error) {
	for _, v := range []string{account, secret} {
		if v == "" || strings.ContainsAny(v, "\"\\") {
			return "", fmt.Errorf("valeur non transmissible au trousseau")
		}
		for _, r := range v {
			if r < 0x20 || r == 0x7f {
				return "", fmt.Errorf("valeur non transmissible au trousseau")
			}
		}
	}
	return fmt.Sprintf("add-generic-password -U -s \"%s\" -a \"%s\" -w \"%s\"\n", keychainService, account, secret), nil
}
