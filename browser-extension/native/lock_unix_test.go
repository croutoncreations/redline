//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/croutoncreations/redline/internal/apicredits"
	"github.com/croutoncreations/redline/internal/config"
)

func TestAccountLockCreatesParentAndOnlyContentionIsBusy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "nested", "accounts.yaml")
	unlock, err := lockAccounts(path)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if info, err := os.Stat(filepath.Dir(path)); err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("lock parent was not created privately")
	}
	if second, err := lockAccounts(path); !errors.Is(err, errAccountsBusy) {
		if second != nil {
			second()
		}
		t.Fatalf("lock contention = %v", err)
	}
	bad := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(bad, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if unlock, err := lockAccounts(filepath.Join(bad, "accounts.yaml")); err == nil || errors.Is(err, errAccountsBusy) {
		if unlock != nil {
			unlock()
		}
		t.Fatalf("path failure reported as busy: %v", err)
	}
}

func TestAddCreditsCreatesCustomAccountsDirectory(t *testing.T) {
	h := setupHost(t)
	status := 200
	mockConsole(t, h, &status)
	path := filepath.Join(t.TempDir(), "new", "managed", "accounts.yaml")
	cfg, err := os.ReadFile(h.configPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg = append(cfg, []byte("\naccounts_file: "+strconv.Quote(path)+"\n")...)
	if err := os.WriteFile(h.configPath, cfg, 0600); err != nil {
		t.Fatal(err)
	}
	row := inspectConsole(t, h)[0]
	result := h.handle(request{Action: "add", ID: "custom", Candidate: row.Token})
	if !result.OK {
		t.Fatal(result.Error)
	}
	accounts, err := config.ReadManagedAccounts(path)
	if err != nil || len(accounts) != 1 || accounts[0].ID != "custom" {
		t.Fatalf("account was not added: %v %v", accounts, err)
	}
}

func TestFailedAccountsWriteRollsBackNewSession(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	h := setupHost(t)
	status := 200
	mockConsole(t, h, &status)
	cfg, _, err := h.load()
	if err != nil {
		t.Fatal(err)
	}
	// Precreate the lock so it can be acquired without creating a directory
	// entry, while forcing the later atomic configuration write to fail.
	lock, err := lockAccounts(cfg.AccountsFilePath())
	if err != nil {
		t.Fatal(err)
	}
	lock()
	h.store = apicredits.FileSecretStore{Dir: t.TempDir()}
	row := inspectConsole(t, h)[0]
	dir := filepath.Dir(h.configPath)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	result := h.handle(request{Action: "add", ID: "rollback", Candidate: row.Token})
	if result.OK {
		t.Fatal("configuration write unexpectedly succeeded")
	}
	if _, err := h.store.Load(context.Background(), "rollback", apicredits.SecretSessionKey); !errors.Is(err, apicredits.ErrSecretNotFound) {
		t.Fatal("failed account write left an orphaned session")
	}
}
