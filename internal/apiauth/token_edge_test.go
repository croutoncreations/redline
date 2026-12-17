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

func writeToken(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), "redline.yaml")
	if err := os.WriteFile(apiauth.TokenPath(configPath), []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return configPath
}

func TestReadTokenEnforcesLengthBoundsAndTrimsWhitespace(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string // empty means an error is expected
	}{
		{"empty", "", ""},
		{"one short of minimum", strings.Repeat("a", 31) + "\n", ""},
		{"whitespace only padding to length", strings.Repeat(" ", 40), ""},
		{"minimum", strings.Repeat("a", 32) + "\n", strings.Repeat("a", 32)},
		{"maximum", strings.Repeat("b", 256), strings.Repeat("b", 256)},
		{"one over maximum", strings.Repeat("b", 257), ""},
		{"surrounding whitespace trimmed", "  \t" + strings.Repeat("c", 40) + " \r\n", strings.Repeat("c", 40)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := apiauth.ReadToken(writeToken(t, tc.content, 0o600))
			if tc.want == "" {
				if err == nil {
					t.Fatalf("expected an error, got token %q", got)
				}
				if got != "" {
					t.Fatalf("token %q returned alongside error", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("ReadToken = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// A token that exists but is unusable must be reported, never silently
// replaced: regenerating would revoke every paired device without the
// operator asking and would paper over a tampered file.
func TestEnsureTokenDoesNotReplaceUnusableExistingToken(t *testing.T) {
	cases := map[string]struct {
		content string
		mode    os.FileMode
	}{
		"group readable": {strings.Repeat("a", 40), 0o640},
		"too short":      {"short", 0o600},
		"empty":          {"", 0o600},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			configPath := writeToken(t, tc.content, tc.mode)
			path := apiauth.TokenPath(configPath)
			token, err := apiauth.EnsureToken(configPath)
			if err == nil {
				t.Fatalf("expected error, got token %q", token)
			}
			if token != "" {
				t.Fatalf("returned token %q alongside error", token)
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil || string(data) != tc.content {
				t.Fatalf("existing file was modified: %q, %v", data, readErr)
			}
		})
	}
}

func TestEnsureTokenReportsCreateFailureWithoutLeakingToken(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "missing-dir", "redline.yaml")
	token, err := apiauth.EnsureToken(configPath)
	if err == nil {
		t.Fatalf("expected error, got token %q", token)
	}
	if token != "" {
		t.Fatalf("returned token %q alongside error", token)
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
			t.Fatalf("unexpected token shape %q", token)
		}
		if seen[token] {
			t.Fatalf("duplicate token %q", token)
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
	if token, err := apiauth.RotateToken(configPath); err == nil {
		t.Fatalf("expected rotation failure, got %q", token)
	}
	stored, err := apiauth.ReadToken(configPath)
	if err != nil || stored != original {
		t.Fatalf("original token lost after failed rotation: %q, %v", stored, err)
	}
}
