//go:build windows || (linux && !android)

package config

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"testing"
)

func TestRelayKeyringGuards(t *testing.T) {
	s := relayKeyring{account: "test-" + rand.Text()}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Load(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := s.Replace(ctx, "unused"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := s.Clear(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, value := range []string{"", "  ", "invalid\x00value"} {
		if err := s.Replace(t.Context(), value); err == nil {
			t.Fatal("accepted invalid credential")
		}
	}
}

// Opt in only inside a disposable user profile with a running credential store.
func TestRelayKeyringLifecycle(t *testing.T) {
	if os.Getenv("REDLINE_TEST_KEYRING") != "1" {
		t.Skip("requires disposable user keyring")
	}
	s := relayKeyring{account: "test-" + rand.Text()}
	ctx := t.Context()
	if _, err := s.Load(ctx); !errors.Is(err, ErrLicenseNotFound) {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Clear(context.Background()); err != nil {
			t.Error(err)
		}
	})
	for range 2 {
		value := rand.Text()
		if err := s.Replace(ctx, value); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Load(ctx); err != nil || got != value {
			t.Fatalf("round trip failed: %v", err)
		}
	}
	if err := s.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(ctx); !errors.Is(err, ErrLicenseNotFound) {
		t.Fatalf("after clear: %v", err)
	}
}

func TestVaultWaitHonorsCancellation(t *testing.T) {
	vaultGate <- struct{}{}
	defer func() { <-vaultGate }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (relayKeyring{account: "test-" + rand.Text()}).Load(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("blocked store returned %v", err)
	}
}
