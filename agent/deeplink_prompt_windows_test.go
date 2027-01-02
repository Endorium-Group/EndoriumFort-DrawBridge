package main

import "testing"

func TestMessageBoxSaysWhatYesAndNoDo(t *testing.T) {
	got := messageBoxText(confirmation{text: "  Texte", question: "Partager ces fichiers ?", yes: "Partager", no: "Ouvrir sans partager"})
	if want := "Texte\n\nPartager ces fichiers ?\n\nOui : Partager\nNon : Ouvrir sans partager"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
