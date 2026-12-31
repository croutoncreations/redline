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
