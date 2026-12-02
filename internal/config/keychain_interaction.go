package config

import (
	"context"
	"errors"
)

// ErrKeychainInteractionRequired distinguishes a secret that needs user
// authorization from a missing item or an unavailable store.
var ErrKeychainInteractionRequired = errors.New("Keychain authorization required")

// ErrKeychainAccessCanceled means the user declined an interactive request.
// Batch clients should stop instead of prompting for each remaining item.
var ErrKeychainAccessCanceled = errors.New("Keychain authorization canceled")

type keychainInteractionPolicy struct{}

// WithoutKeychainInteraction makes Keychain reads return an error immediately
// if macOS would otherwise show authentication UI. Other stores ignore it.
// The default policy is unchanged: explicit CLI/service reads may interact.
func WithoutKeychainInteraction(ctx context.Context) context.Context {
	return context.WithValue(ctx, keychainInteractionPolicy{}, true)
}

// KeychainInteractionAllowed reports whether this context permits a Keychain
// authentication dialog. It does not report whether the Keychain is unlocked.
func KeychainInteractionAllowed(ctx context.Context) bool {
	quiet, _ := ctx.Value(keychainInteractionPolicy{}).(bool)
	return !quiet
}
