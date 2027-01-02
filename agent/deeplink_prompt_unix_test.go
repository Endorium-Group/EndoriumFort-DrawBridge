//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// standInProgram makes PATH hold one program, which writes its arguments to the
// file returned, one a line, says what it is given to say and exits with code.
func standInProgram(t *testing.T, name string, code int, says ...string) string {
	t.Helper()
	dir := t.TempDir()
	notes := filepath.Join(dir, "arguments")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" > '%[1]s.part' && /bin/mv '%[1]s.part' '%[1]s'\necho '%[3]s'\nexit %[2]d\n", notes, code, strings.Join(says, " "))
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return notes
}

func TestNativeDialogAsksTheQuestion(t *testing.T) {
	question := confirmation{text: "  Texte", question: "Partager ces fichiers ?", yes: "Partager", no: "Ouvrir sans partager"}
	labels := map[string]string{
		"zenity":    "--default-cancel\n--title\nTitre\n--text\nTexte\n\nPartager ces fichiers ?\n--ok-label\nPartager\n--cancel-label\nOuvrir sans partager\n",
		"kdialog":   "--title\nTitre\n--combobox\nTexte\n\nPartager ces fichiers ?\nOuvrir sans partager\nPartager\n--default\nOuvrir sans partager\n",
		"osascript": "Titre\nTexte\n\nPartager ces fichiers ?\nOuvrir sans partager\nPartager\n",
	}
	programs := []string{"zenity", "kdialog"}
	if runtime.GOOS == "darwin" {
		programs = []string{"osascript"}
	}
	t.Setenv("DISPLAY", ":0")
	for _, program := range programs {
		for code, want := range map[int][2]bool{0: {true, true}, 1: {false, true}, 5: {false, false}} {
			notes := standInProgram(t, program, code, question.yes)
			if ok, available := nativeConfirmDialog("Titre", question); ok != want[0] || available != want[1] {
				t.Errorf("%s exits %d: ok %v, available %v, want %v", program, code, ok, available, want)
			}
			if raw, err := os.ReadFile(notes); err != nil || !strings.Contains(string(raw), labels[program]) {
				t.Errorf("%s got %v\n%s", program, err, raw)
			}
		}
	}
}

func TestKDialogAcceptsOnItsWordOnly(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS asks with AppleScript")
	}
	t.Setenv("DISPLAY", ":0")
	for _, answer := range []string{"Refuser", "", "Ouvrir Refuser"} {
		notes := standInProgram(t, "kdialog", 0, answer)
		if ok, available := nativeConfirmDialog("Titre", confirmation{text: `CORP\nadia`, yes: "Ouvrir", no: "Refuser"}); ok || !available {
			t.Errorf("%q: ok %v, available %v", answer, ok, available)
		}
		if raw, err := os.ReadFile(notes); err != nil || !strings.Contains(string(raw), `CORP\\nadia`) {
			t.Errorf("%v\n%s", err, raw)
		}
	}
}
