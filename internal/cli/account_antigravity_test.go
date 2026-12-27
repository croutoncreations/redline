package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/cli"
	"github.com/croutoncreations/redline/internal/config"
)

func agyOutput(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "agyusage", "testdata", "usage-2026-12-11.json"))
	if err != nil {
		t.Fatal(err)
	}
	// The fixture's resets are in December 2026; any snapshot validates
	// regardless of the current time, so it is used as is.
	return data
}

func fakeAgy(login string, loginCode int, usage []byte) func(context.Context, string, ...string) (int, []byte, error) {
	return func(_ context.Context, _ string, args ...string) (int, []byte, error) {
		switch strings.Join(args, " ") {
		case "login --status":
			return loginCode, []byte(login), nil
		case "usage --json":
			return 0, usage, nil
		case "--version":
			return 0, []byte("1.5.29\n"), nil
		}
		return 2, nil, nil
	}
}

func TestAddAntigravityAddsOneAccountPerPool(t *testing.T) {
	home, configPath := profileHome(t)
	accountsPath := filepath.Join(home, "accounts.yaml")
	cli.UseAgyForTest(t, "/opt/bin/agy", fakeAgy("Signed in as owner@example.invalid (Google OAuth).\n", 0, agyOutput(t)))
	run := func(args ...string) (int, string) {
		var stdout, stderr bytes.Buffer
		exit := cli.Run(append([]string{"--config", configPath, "account", "add-antigravity"}, args...), &stdout, &stderr, time.Now)
		return exit, stdout.String() + stderr.String()
	}
	if exit, out := run("--dry-run"); exit != 0 || !strings.Contains(out, "would add account antigravity-gemini") {
		t.Fatalf("dry run: %d %s", exit, out)
	}
	if _, err := os.Stat(accountsPath); !os.IsNotExist(err) {
		t.Fatal("a dry run wrote the accounts file")
	}
	exit, out := run("--label", "Ultra")
	if exit != 0 || !strings.Contains(out, "antigravity-partner") || !strings.Contains(out, "when its service next starts") {
		t.Fatalf("add: %d %s", exit, out)
	}
	if strings.Contains(out, "@") {
		t.Fatalf("output names the account: %s", out)
	}
	saved, err := config.ReadManagedAccounts(accountsPath)
	if err != nil || len(saved) != 2 {
		t.Fatalf("saved = %#v err=%v", saved, err)
	}
	if saved[0].ID != "antigravity-gemini" || saved[0].AntigravityPool != "gemini" || saved[0].Label != "Ultra · Gemini" ||
		saved[1].AntigravityPool != "partner" || saved[0].AgyPath != "/opt/bin/agy" || saved[0].UsageSource != "native" {
		t.Fatalf("saved = %#v", saved)
	}
	raw, _ := os.ReadFile(accountsPath)
	if strings.Contains(string(raw), "@") {
		t.Fatalf("accounts file carries an address:\n%s", raw)
	}
	if exit, out := run(); exit == 0 || !strings.Contains(out, "already exists") {
		t.Fatalf("second add: %d %s", exit, out)
	}
	if exit, out := run("--prefix", "agy", "--pools", "gemini"); exit == 0 || !strings.Contains(out, "Antigravity gemini pool") {
		t.Fatalf("same pool twice: %d %s", exit, out)
	}
}

func TestAddAntigravityRefusesASignedOutOrUnreadableCLI(t *testing.T) {
	_, configPath := profileHome(t)
	for want, run := range map[string]func(context.Context, string, ...string) (int, []byte, error){
		"agy login":                   fakeAgy("Not signed in.\n", 1, agyOutput(t)),
		"not signed in with a Google": fakeAgy("Signed in as a@example.invalid (API key).\n", 0, agyOutput(t)),
		"did not return JSON":         fakeAgy("Signed in as a@example.invalid (Google OAuth).\n", 0, []byte("oops")),
	} {
		cli.UseAgyForTest(t, "/opt/bin/agy", run)
		var stdout, stderr bytes.Buffer
		exit := cli.Run([]string{"--config", configPath, "account", "add-antigravity"}, &stdout, &stderr, time.Now)
		if exit == 0 || !strings.Contains(stderr.String(), want) {
			t.Errorf("exit %d, want %q in %s", exit, want, stderr.String())
		}
	}
}
