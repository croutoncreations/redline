package apiauth_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/apiauth"
)

func TestReadTokenEnforcesLengthBoundsAndTrimsWhitespace(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string // empty means an error is expected
	}{
		{"empty", "", ""},
		{"one short of minimum", strings.Repeat("a", 31) + "\n", ""},
		{"whitespace padding only", strings.Repeat(" ", 40) + "\n", ""},
		{"minimum", strings.Repeat("a", 32) + "\n", strings.Repeat("a", 32)},
		{"maximum with surrounding whitespace", "  " + strings.Repeat("b", 256) + " \r\n", strings.Repeat("b", 256)},
		{"one over maximum", strings.Repeat("c", 257) + "\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "redline.yaml")
			if err := os.WriteFile(apiauth.TokenPath(configPath), []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := apiauth.ReadToken(configPath)
			if tc.want == "" {
				if err == nil {
					t.Fatalf("ReadToken accepted invalid token %q", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("ReadToken = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// EnsureToken must never "repair" a bad existing credential by silently
// replacing it: an operator has to notice and fix permissions or rotate.
func TestEnsureTokenDoesNotOverwriteUnusableExistingToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not meaningful on Windows")
	}
	cases := map[string]struct {
		content string
		mode    os.FileMode
	}{
		"broad permissions": {"abcdefghijklmnopqrstuvwxyz1234567890\n", 0o644},
		"too short":         {"short\n", 0o600},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "redline.yaml")
			path := apiauth.TokenPath(configPath)
			if err := os.WriteFile(path, []byte(tc.content), tc.mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, tc.mode); err != nil {
				t.Fatal(err)
			}
			if token, err := apiauth.EnsureToken(configPath); err == nil {
				t.Fatalf("EnsureToken accepted unusable token, returned %q", token)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tc.content {
				t.Fatalf("EnsureToken modified the existing token file: %q", data)
			}
		})
	}
}

func TestRotateTokenFailureLeavesOriginalCredentialIntact(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory write permissions are not enforced for this user/platform")
	}
	dir := t.TempDir()
	configPath := filepath.Join(dir, "redline.yaml")
	original, err := apiauth.EnsureToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	// A read-only directory makes the replacement temp file impossible to create.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := apiauth.RotateToken(configPath); err == nil {
		t.Fatal("expected rotation to fail when the replacement cannot be created")
	}
	got, err := apiauth.ReadToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if got != original {
		t.Fatalf("failed rotation changed the token: got %q want %q", got, original)
	}
}
