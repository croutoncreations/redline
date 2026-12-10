//go:build !windows

package followups_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/followups"
)

func TestOnlyARegularFileIsRead(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret.json")
	if err := os.WriteFile(secret, []byte(goodFile), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	if _, err := followups.ReadProposals(link, profiles(), ""); err == nil {
		t.Fatal("a symlink must not be followed")
	}
	fifo := filepath.Join(dir, "fifo.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	done := make(chan error, 1)
	go func() { _, err := followups.ReadProposals(fifo, profiles(), ""); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a FIFO must be refused")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reading a FIFO blocked")
	}
}
