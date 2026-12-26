//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRelayStateInterruptedBeforeRenamePreservesOldState(t *testing.T) {
	store := NewRelayStateStore(filepath.Join(t.TempDir(), "private", "relay-state.json"))
	original := RelayManagedState{Mode: RelayModeSelfHosted, URL: "https://old.example.com", SessionID: "session-abcdefghij0123"}
	replacement := RelayManagedState{Mode: RelayModeSelfHosted, URL: "https://new.example.com", SessionID: original.SessionID}
	if err := store.Save(original); err != nil {
		t.Fatal(err)
	}
	previous := relayStateBeforeRename
	relayStateBeforeRename = func() error { return errors.New("synthetic interruption") }
	t.Cleanup(func() { relayStateBeforeRename = previous })
	if err := store.Save(replacement); err == nil {
		t.Fatal("interrupted Save unexpectedly succeeded")
	}
	loaded, exists, err := store.Load()
	if err != nil || !exists || loaded != original {
		t.Fatalf("old state not preserved: loaded=%#v exists=%v err=%v", loaded, exists, err)
	}
}

func TestRelayStateFailureAfterRenameReportsUncertainCommit(t *testing.T) {
	store := NewRelayStateStore(filepath.Join(t.TempDir(), "private", "relay-state.json"))
	original := RelayManagedState{Mode: RelayModeSelfHosted, URL: "https://old.example.com", SessionID: "session-abcdefghij0123"}
	replacement := RelayManagedState{Mode: RelayModeSelfHosted, URL: "https://new.example.com", SessionID: original.SessionID}
	if err := store.Save(original); err != nil {
		t.Fatal(err)
	}
	previous := relayStateAfterRename
	relayStateAfterRename = func() error { return errors.New("synthetic directory failure") }
	t.Cleanup(func() { relayStateAfterRename = previous })
	err := store.Save(replacement)
	var uncertain *RelayStateCommitError
	if !errors.As(err, &uncertain) {
		t.Fatalf("post-rename error = %v, want RelayStateCommitError", err)
	}
	loaded, exists, loadErr := store.Load()
	if loadErr != nil || !exists || loaded != replacement {
		t.Fatalf("published state not observable: loaded=%#v exists=%v err=%v", loaded, exists, loadErr)
	}
}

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
