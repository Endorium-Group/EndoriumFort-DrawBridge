package main

import (
	"strings"
	"testing"
)

func TestParseTunnelSpecsValid(t *testing.T) {
	specs, err := parseTunnelSpecs([]string{"3:8888", "7:8890"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(specs) != 2 {
		t.Fatalf("expected 2 specs, got %d", len(specs))
	}
	if specs[0].ResourceID != 3 || specs[0].LocalPort != 8888 {
		t.Fatalf("unexpected first spec: %+v", specs[0])
	}
	if specs[1].ResourceID != 7 || specs[1].LocalPort != 8890 {
		t.Fatalf("unexpected second spec: %+v", specs[1])
	}
}

func TestParseTunnelSpecsRejectsDuplicatePort(t *testing.T) {
	_, err := parseTunnelSpecs([]string{"3:8888", "7:8888"})
	if err == nil {
		t.Fatal("expected duplicate port error")
	}
	if !strings.Contains(err.Error(), "dupli") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseTunnelSpecsRejectsInvalidFormat(t *testing.T) {
	_, err := parseTunnelSpecs([]string{"3-8888"})
	if err == nil {
		t.Fatal("expected invalid format error")
	}
}

func TestTunnelFlagSetRejectsEmpty(t *testing.T) {
	var tf tunnelFlag
	if err := tf.Set("   "); err == nil {
		t.Fatal("expected error for empty spec")
	}
}
