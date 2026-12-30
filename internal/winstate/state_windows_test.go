package winstate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPrivateState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	op, err := Begin(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer op.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if other, err := Begin(ctx, path); !errors.Is(err, context.DeadlineExceeded) {
		if other != nil {
			other.Close()
		}
		t.Fatalf("concurrent operation: %v", err)
	}
	for _, value := range []string{"old", "replacement"} {
		if err := op.Write([]byte(value), nil); err != nil {
			t.Fatal(err)
		}
		if got, ok, err := op.Read(128); !ok || err != nil || string(got) != value {
			t.Fatalf("read: %v", err)
		}
	}
	if _, _, err := op.Read(1); err == nil {
		t.Fatal("ignored read limit")
	}
	if err := os.Link(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := op.Read(128); err == nil {
		t.Fatal("accepted hardlinked file")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("inherited ACL"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := op.Read(128); err == nil {
		t.Fatal("accepted inherited multi-user ACL")
	}
}
