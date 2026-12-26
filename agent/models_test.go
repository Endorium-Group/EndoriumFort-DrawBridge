package main

import (
	"encoding/json"
	"testing"
)

func TestResourceCarried(t *testing.T) {
	const list = `{"items":[
		{"id":1,"protocol":"agent","agentProtocol":"ssh"},
		{"id":2,"protocol":"Agent","agentProtocol":"rdp"},
		{"id":3,"protocol":"rdp","agentProtocol":""},
		{"id":4,"protocol":"postgres"}
	]}`
	var result struct {
		Items []Resource `json:"items"`
	}
	if err := json.Unmarshal([]byte(list), &result); err != nil {
		t.Fatal(err)
	}

	want := []string{"ssh", "rdp", "rdp", "postgres"}
	if len(result.Items) != len(want) {
		t.Fatalf("%d resources, want %d", len(result.Items), len(want))
	}
	for i, r := range result.Items {
		if got := r.carried(); got != want[i] {
			t.Errorf("resource %d carries %q, want %q", r.ID, got, want[i])
		}
	}
}
