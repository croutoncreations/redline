//go:build !windows

package cursorusage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeCursorAgent puts a cursor-agent running script first on PATH.
func fakeCursorAgent(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cursor-agent"), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	previous := cliWaitDelay
	cliWaitDelay = 500 * time.Millisecond
	t.Cleanup(func() { cliWaitDelay = previous })
}

// A child that outlives cursor-agent still holds its stdout. The account check
// must not wait for it: scheduling every Cursor account waits on this check.
func TestCursorCLIAccountDoesNotWaitOnChildHoldingOutput(t *testing.T) {
	fakeCursorAgent(t, "sleep 30 &\necho '{\"isAuthenticated\":true,\"userInfo\":{\"email\":\"a@example.com\"}}'\n")
	started := time.Now()
	email, err := cursorCLIAccount(context.Background())
	if elapsed := time.Since(started); elapsed > 15*time.Second {
		t.Fatalf("check took %s, waiting on the child", elapsed)
	}
	if err != nil || email != "a@example.com" {
		t.Fatalf("cursorCLIAccount = %q, %v; want the reported account", email, err)
	}
}

// When cursor-agent hangs, the deadline kills it but not what it started.
func TestCursorCLIAccountDeadlineHoldsWithChildProcess(t *testing.T) {
	fakeCursorAgent(t, "sleep 30\necho done\n")
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := cursorCLIAccount(ctx)
	if elapsed := time.Since(started); elapsed > 15*time.Second {
		t.Fatalf("check took %s after a 500ms deadline", elapsed)
	}
	if err == nil {
		t.Fatal("a hung cursor-agent reported no error")
	}
}
