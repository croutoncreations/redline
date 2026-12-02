package config

import (
	"context"
	"testing"
)

func TestKeychainInteractionPolicyIsScopedToReadContext(t *testing.T) {
	original := context.Background()
	if !KeychainInteractionAllowed(original) {
		t.Fatal("default CLI/service policy changed")
	}
	quiet := WithoutKeychainInteraction(original)
	if KeychainInteractionAllowed(quiet) {
		t.Fatal("quiet context permits dialogs")
	}
	child, cancel := context.WithCancel(quiet)
	defer cancel()
	if KeychainInteractionAllowed(child) {
		t.Fatal("derived context lost quiet policy")
	}
	if !KeychainInteractionAllowed(original) {
		t.Fatal("quiet context mutated its parent")
	}
}
