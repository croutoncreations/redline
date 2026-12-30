//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package config

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveRelayInGroupWritableDirectory(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o775); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "relay-state.json")
	resolver := NewRelayResolver(NewRelayStateStore(path), nil)

	resolved, err := resolver.Resolve(context.Background(), RelayBootstrap{})
	if err != nil || resolved.Mode != RelayModeOff {
		t.Fatalf("relay off with no state: mode %q, err %v", resolved.Mode, err)
	}
	if _, err := resolver.Resolve(context.Background(), RelayBootstrap{Enabled: true}); err == nil {
		t.Fatal("enabling the relay must reject a group-writable directory")
	}
	if err := os.WriteFile(path, []byte(`{"mode":"off"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve(context.Background(), RelayBootstrap{}); err == nil {
		t.Fatal("an existing state file must still get the directory checks")
	}
}

func TestDisabledRelayRejectsDanglingStateSymlink(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "relay-state.json")
	if err := os.Symlink(filepath.Join(dir, "missing"), path); err != nil {
		t.Fatal(err)
	}
	resolver := NewRelayResolver(NewRelayStateStore(path), nil)
	if _, err := resolver.Resolve(t.Context(), RelayBootstrap{}); err == nil {
		t.Fatal("dangling state symlink treated as absent")
	}
}
