//go:build !windows

package discovery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeCLI writes a shell script that starts a background child, which inherits
// the probe's output pipe and outlives the script, then runs body.
func fakeCLI(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	pids := filepath.Join(dir, "pids")
	path := filepath.Join(dir, "codex")
	script := "#!/bin/sh\nsleep 20 &\necho $! >> '" + pids + "'\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		data, _ := os.ReadFile(pids)
		for _, field := range strings.Fields(string(data)) {
			if pid, err := strconv.Atoi(field); err == nil {
				if child, err := os.FindProcess(pid); err == nil {
					_ = child.Kill()
				}
			}
		}
	})
	return path
}

func TestDiscoverDoesNotWaitForAChildHoldingTheOutputPipe(t *testing.T) {
	cli := fakeCLI(t, "echo 'codex-cli 1.2.3'")
	service := Service{
		waitDelay: 200 * time.Millisecond,
		LookPath: func(name string) (string, error) {
			if name == "codex" {
				return cli, nil
			}
			return "", errors.New("not found")
		},
		CodexModelsPath: filepath.Join(t.TempDir(), "absent.json"),
	}

	started := time.Now()
	catalog := service.Discover(context.Background())
	if elapsed := time.Since(started); elapsed > 15*time.Second {
		t.Fatalf("Discover took %s; it waited for the background child", elapsed)
	}
	codex := catalogHarness(catalog, "codex-cli")
	if codex.Error != "" || codex.Version != "1.2.3" || codex.Authentication != "authenticated" {
		t.Fatalf("codex = %+v, want version 1.2.3, authenticated, no error", *codex)
	}
}

// A wrapper script (as npm installs) can be killed at the deadline while the
// program it started keeps the pipe open.
func TestProbeReturnsAtItsDeadlineWhenAChildKeepsThePipe(t *testing.T) {
	cli := fakeCLI(t, "wait")
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	started := time.Now()
	_, err := Service{waitDelay: 200 * time.Millisecond}.run()(ctx, cli)
	if elapsed := time.Since(started); elapsed > 15*time.Second {
		t.Fatalf("probe took %s; its deadline did not bound it", elapsed)
	}
	if err == nil {
		t.Fatal("probe killed at its deadline reported success")
	}
}
