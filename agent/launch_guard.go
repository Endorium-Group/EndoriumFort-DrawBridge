package main

// Guards for values that reach a native client's command line (END-179). A
// deep link is written by whatever web page the user clicked, so its user
// names and host names are untrusted: they must never be able to add a shell
// command, an ssh option or a line to a .rdp file.

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// sshLoginRE is the set of SSH login names the agent hands to ssh: POSIX
// names plus the '@', '.' and '\' of directory accounts. It has no shell
// metacharacter, no space and no quote.
var sshLoginRE = regexp.MustCompile(`^[A-Za-z0-9._@\\-]{1,64}$`)

// validSSHLogin reports whether user can be passed to ssh. Empty means "let
// ssh pick", which is valid. A leading '-' would be read as an option.
func validSSHLogin(user string) bool {
	if user == "" {
		return true
	}
	return sshLoginRE.MatchString(user) && !strings.HasPrefix(user, "-")
}

// validRDPLogin reports whether user can go into a .rdp file or a FreeRDP
// /u: argument. Neither goes through a shell, so spaces and letters of any
// script are fine (directory accounts have them); control characters are not,
// since a line break would add a line to the .rdp file.
func validRDPLogin(user string) bool {
	if len(user) > 256 {
		return false
	}
	for _, r := range user {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return false
		}
	}
	return true
}

// validLinkLogin reports whether the RDP user of a link shows as it is in the
// link's question, where it stands between « and ».
func validLinkLogin(user string) bool {
	return len(user) <= 256 && !manyMarksRE.MatchString(user) && !strings.ContainsFunc(user, func(r rune) bool {
		switch {
		case r == '«' || r == '»':
			return true
		case r <= unicode.MaxLatin1:
			return !unicode.IsPrint(r)
		}
		return !unicode.In(r, unicode.L, unicode.M, unicode.N) && r != '’' && r != '・' ||
			unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
	})
}

// manyMarksRE: a name needs no more than six marks on a letter, and a longer
// pile leaves its line.
var manyMarksRE = regexp.MustCompile(`\pM{7}`)

// longestHost counts the port too: the question shows a host whole.
const longestHost = 100

// linkHostRE: a console writes its own address as its browser does, in these
// characters only (xn-- for the other letters).
var linkHostRE = regexp.MustCompile(`^(?:[a-z0-9._-]+|\[[0-9a-f:.]+\])(?::[0-9]+)?$`)

// safeArgRE matches the arguments the agent builds for ssh: option names,
// numbers, the host key alias and user@127.0.0.1.
var safeArgRE = regexp.MustCompile(`^[A-Za-z0-9._@\\=:/\[\]-]+$`)

// checkLaunchArgs refuses any argument that a shell, cmd.exe or Windows
// Terminal could read as more than one word or as a command separator. The
// launchers quote what they pass, so this is a second line of defence.
func checkLaunchArgs(args []string) error {
	for _, a := range args {
		if !safeArgRE.MatchString(a) {
			return fmt.Errorf("argument refusé pour le lancement : %q", a)
		}
	}
	return nil
}

// aliasHostRE keeps the characters of a DNS name; everything else in a host
// (IPv6 colons, or the sub-delims net/url accepts) becomes '_'.
var aliasHostRE = regexp.MustCompile(`[^A-Za-z0-9.-]`)

func sanitizeAliasHost(host string) string {
	return aliasHostRE.ReplaceAllString(host, "_")
}

// shellQuote single-quotes a value for a POSIX shell.
func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// shellLine joins args into one POSIX shell command line, each word quoted.
func shellLine(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = shellQuote(a)
	}
	return strings.Join(quoted, " ")
}

// appleScriptString returns v as an AppleScript string literal. Unlike Go's
// %q it leaves non-ASCII letters as they are, which AppleScript expects.
func appleScriptString(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return `"` + v + `"`
}
