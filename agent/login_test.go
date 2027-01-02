package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestSignIn(t *testing.T) {
	const (
		token      = `{"token":"eft_1","role":"operator","bootstrap":{"required":false}}`
		toComplete = `{"token":"eft_1","role":"operator","bootstrap":{"required":true}}`
		code       = `{"status":"mfa_required","mfaMethods":["totp"]}`
		codeOrPK   = `{"status":"mfa_required","mfaMethods":["webauthn","totp"]}`
		passkey    = `{"status":"mfa_required","mfaMethods":["webauthn"]}`
		byIP       = "WebAuthn requires a valid domain. Configure ENDORIUMFORT_WEBAUTHN_RP_ID"
	)

	for _, c := range []struct {
		name  string
		env   string   // EF_TOTP_CODE
		first string   // answer without a code
		wrong string   // answer to any code but 654321, a 401 when empty
		typed []string // the input ends after them
		sent  []string // codes the server received
		err   string   // part of the error, "" for a token
	}{
		{name: "no second factor", first: token, sent: []string{""}},
		{name: "code", first: code, typed: []string{"654321"}, sent: []string{"", "654321"}},
		{name: "code with a space", first: codeOrPK, typed: []string{"654 321"}, sent: []string{"", "654321"}},
		{name: "refused once", first: code, typed: []string{"111111", "654321"}, sent: []string{"", "111111", "654321"}},
		{name: "refused three times", first: code, typed: []string{"1", "2", "3"}, sent: []string{"", "1", "2", "3"}, err: "code refusé"},
		{name: "refused, then nothing", first: code, typed: []string{"1", "", ""}, sent: []string{"", "1"}, err: "code refusé"},
		{name: "an empty line first", first: code, typed: []string{"", "654321"}, sent: []string{"", "654321"}},
		{name: "empty lines only", first: code, typed: []string{"", "", ""}, sent: []string{""}, err: "aucun code"},
		{name: "no input", first: code, sent: []string{""}, err: "aucun code"},
		{name: "refused by a 1.x server", first: codeOrPK, wrong: codeOrPK, typed: []string{"1", "654321"}, sent: []string{"", "1", "654321"}},
		{name: "server reached by its IP address", first: byIP, typed: []string{"654321"}, sent: []string{"", "654321"}},
		{name: "passkey only, by its IP address", first: byIP, wrong: byIP, typed: []string{"1"}, sent: []string{"", "1"}, err: "depuis la console"},
		{name: "given code, passkey only, by its IP address", env: "1", wrong: byIP, sent: []string{"1"}, err: "depuis la console"},
		{name: "code given", env: " 654 321\n", sent: []string{"654321"}},
		{name: "given code refused", env: "111111", sent: []string{"111111"}, err: "EF_TOTP_CODE est refusé"},
		{name: "given code refused by a 1.x server", env: "1", wrong: codeOrPK, sent: []string{"1"}, err: "EF_TOTP_CODE est refusé"},
		{name: "wrong password with a given code", env: "1", wrong: "Invalid credentials", sent: []string{"1"}, err: "Invalid credentials"},
		{name: "passkey only", first: passkey, sent: []string{""}, err: "depuis la console"},
		{name: "account to complete", first: toComplete, sent: []string{""}, err: "à compléter"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("EF_TOTP_CODE", c.env)

			var sent []string
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["user"] != "alice" || body["password"] != "fake-password" {
					t.Errorf("sign-in with %v (%v)", body, err)
				}
				sent = append(sent, body["totpCode"])

				answer, status := c.wrong, http.StatusUnauthorized
				switch body["totpCode"] {
				case "":
					answer, status = c.first, http.StatusBadRequest
				case "654321":
					answer = token
				}
				switch {
				case strings.HasPrefix(answer, "{"):
					fmt.Fprint(w, answer)
				case answer == "":
					http.Error(w, "Invalid TOTP code", status)
				default:
					http.Error(w, answer, status)
				}
			}))
			defer server.Close()

			typed, ended := c.typed, false
			got, role, err := signIn(server.URL, "alice", "fake-password", true, func(refused bool) (string, error) {
				if ended || refused != (len(sent) > 1) {
					t.Fatalf("code asked with refused = %v after %q, input ended: %v", refused, sent, ended)
				}
				if ended = len(typed) == 0; ended {
					return "", io.EOF
				}
				line := typed[0] + "\n"
				typed = typed[1:]
				return line, nil
			})

			if !slices.Equal(sent, c.sent) || len(typed) > 0 {
				t.Errorf("codes sent %q, want %q; typed for nothing: %q", sent, c.sent, typed)
			}
			switch {
			case c.err == "" && (err != nil || got != "eft_1" || role != "operator"):
				t.Errorf("token %q, role %q, %v", got, role, err)
			case c.err != "" && (err == nil || got != "" || !strings.Contains(err.Error(), c.err)):
				t.Errorf("token %q, error %v, want %q", got, err, c.err)
			}
		})
	}
}
