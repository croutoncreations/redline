package grokbot

import "testing"

func TestRegistryAcceptsTokenOnlyWhilePending(t *testing.T) {
	registry := NewRegistry()
	token, _, err := registry.Register("job-1")
	if err != nil {
		t.Fatal(err)
	}
	if !registry.AcceptsToken(token) {
		t.Fatal("pending token was rejected")
	}
	if registry.AcceptsToken("other-token") || registry.AcceptsToken("") {
		t.Fatal("unknown token was accepted")
	}
	if err := registry.Complete("job-1", token, CallbackPayload{Status: StatusCompleted}); err != nil {
		t.Fatal(err)
	}
	if registry.AcceptsToken(token) {
		t.Fatal("completed token was still accepted")
	}
}

func TestRegistryConnectionForToken(t *testing.T) {
	registry := NewRegistry()
	token, _, err := registry.RegisterFor("job-1", "conn-a")
	if err != nil {
		t.Fatal(err)
	}
	got, ok := registry.ConnectionForToken(token)
	if !ok || got != "conn-a" {
		t.Fatalf("connection = %q ok=%v", got, ok)
	}
	if _, ok := registry.ConnectionForToken("other-token"); ok {
		t.Fatal("unknown token returned a connection")
	}
}
