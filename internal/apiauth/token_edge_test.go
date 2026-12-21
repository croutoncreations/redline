//go:build !windows

package apiauth_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/apiauth"
)

func TestEnsureTokenReportsCreateFailureWithoutLeakingToken(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "missing-dir", "redline.yaml")
	token, err := apiauth.EnsureToken(configPath)
	if err == nil {
		t.Fatal("expected token creation to fail")
	}
	if token != "" {
		t.Fatal("returned a token alongside an error")
	}
	if !strings.Contains(err.Error(), apiauth.TokenPath(configPath)) {
		t.Fatalf("error should name the token path: %v", err)
	}
}

func TestEnsureTokenGeneratesURLSafeCredentialsOfSufficientStrength(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 5; i++ {
		token, err := apiauth.EnsureToken(filepath.Join(t.TempDir(), "redline.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		// 32 random bytes, unpadded base64url.
		if len(token) != 43 || strings.ContainsAny(token, "+/= \n") {
			t.Fatal("unexpected token shape")
		}
		if seen[token] {
			t.Fatal("duplicate token")
		}
		seen[token] = true
	}
}

func TestCreatePrivateFileIsExclusiveAndOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	file, err := apiauth.CreatePrivateFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("permissions = %o, want 600", got)
	}
	// A second create must fail rather than truncate or reuse the file.
	if again, err := apiauth.CreatePrivateFile(path); err == nil {
		_ = again.Close()
		t.Fatal("expected exclusive create to fail for an existing file")
	} else if !errors.Is(err, os.ErrExist) {
		t.Fatalf("error = %v, want ErrExist", err)
	}
}

func TestRotateTokenKeepsOriginalWhenReplacementCannotBeWritten(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "redline.yaml")
	original, err := apiauth.EnsureToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	// Read-only directory: the temp file cannot be created.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if f, err := os.Create(filepath.Join(dir, "probe")); err == nil {
		_ = f.Close()
		t.Skip("directory permissions not enforced (running as root?)")
	}
	if _, err := apiauth.RotateToken(configPath); err == nil {
		t.Fatal("expected rotation failure")
	}
	stored, err := apiauth.ReadToken(configPath)
	if err != nil || stored != original {
		t.Fatalf("original token lost after failed rotation: %v", err)
	}
}
