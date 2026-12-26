package main

import (
	"errors"
	"os"
	"strings"
)

const (
	codeLabel = "Code de l'application d'authentification"
	codeTries = 3
)

var (
	errCodeWanted  = errors.New("le code de l'application d'authentification est demandé")
	errPasskeyOnly = errors.New("ce compte n'a qu'une clé d'accès, que l'agent ne lit pas : ouvrez la ressource depuis la console, ou ajoutez une application d'authentification à votre compte")
	errFirstSignIn = errors.New("terminez d'abord votre première connexion dans la console (mot de passe, second facteur)")
)

// signIn asks askCode for the code when the account needs one and EF_TOTP_CODE
// is not set. askCode is told whether the server refused the previous one.
func signIn(serverURL, user, password string, insecureTLS bool, askCode func(refused bool) string) (string, string, error) {
	code := digits(os.Getenv("EF_TOTP_CODE"))
	token, role, err := apiLogin(serverURL, user, password, code, insecureTLS)
	if code != "" && codeRefused(err) {
		return "", "", errors.New("le code donné dans EF_TOTP_CODE est refusé")
	}
	if !errors.Is(err, errCodeWanted) {
		return token, role, err
	}

	for try := range codeTries {
		if code = digits(askCode(try > 0)); code == "" {
			if try > 0 {
				break
			}
			return "", "", errors.New("aucun code donné : saisissez-le, ou passez-le dans EF_TOTP_CODE. Un compte qui n'a qu'une clé d'accès s'utilise depuis la console")
		}
		if token, role, err = apiLogin(serverURL, user, password, code, insecureTLS); !codeRefused(err) {
			return token, role, err
		}
	}
	return "", "", errors.New("code refusé")
}

// codeRefused reads the answer to a sign-in with a code. A 1.x server asks for
// the code again when the account also has a passkey.
func codeRefused(err error) bool {
	return errors.Is(err, errCodeWanted) || (err != nil && strings.Contains(err.Error(), "Invalid TOTP code"))
}

// digits drops the space that many apps show in the middle of a code.
func digits(code string) string {
	return strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, code)
}
