package apiauth_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/apiauth"
)

func TestEnsureTokenCreatesAndReusesProtectedCredential(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "redline.yaml")
	first, err := apiauth.EnsureToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	second, err := apiauth.EnsureToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if first == "" || first != second {
		t.Fatalf("tokens first=%q second=%q", first, second)
	}
	info, err := os.Stat(apiauth.TokenPath(configPath))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("permissions = %o, want 600", got)
	}
}

func TestReadTokenRejectsBroadPermissions(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "redline.yaml")
	path := apiauth.TokenPath(configPath)
	if err := os.WriteFile(path, []byte("abcdefghijklmnopqrstuvwxyz1234567890\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := apiauth.ReadToken(configPath); err == nil {
		t.Fatal("expected insecure permission error")
	}
}

func TestRotateTokenReplacesCredentialAndPreservesPermissions(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "redline.yaml")
	original, err := apiauth.EnsureToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := apiauth.RotateToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if rotated == "" || rotated == original {
		t.Fatalf("rotated token %q must differ from %q", rotated, original)
	}
	stored, err := apiauth.ReadToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if stored != rotated {
		t.Fatalf("stored token = %q, want %q", stored, rotated)
	}
	info, err := os.Stat(apiauth.TokenPath(configPath))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("permissions = %o, want 600", got)
	}
	// Rotation must not leave temporary files beside the credential.
	entries, err := os.ReadDir(filepath.Dir(configPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".api-token-") {
			t.Fatalf("rotation left a temporary file: %s", entry.Name())
		}
	}
}

func TestRotateTokenRequiresAnExistingCredential(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "redline.yaml")
	if _, err := apiauth.RotateToken(configPath); err == nil {
		t.Fatal("expected rotation to fail without an existing token")
	}
}

func TestRotateTokenRejectsInsecurePermissions(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "redline.yaml")
	path := apiauth.TokenPath(configPath)
	if err := os.WriteFile(path, []byte("abcdefghijklmnopqrstuvwxyz1234567890\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := apiauth.RotateToken(configPath); err == nil {
		t.Fatal("expected rotation to refuse a world-readable token")
	}
	// The original credential must survive a refused rotation.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "abcdefghijklmnopqrstuvwxyz1234567890" {
		t.Fatalf("refused rotation modified the token file: %q", string(data))
	}
}

func TestReadTokenEnforcesLengthBounds(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantErr bool
	}{
		{"empty file", "", true},
		{"whitespace only", "   \n\n", true},
		{"one short of minimum", strings.Repeat("a", 31) + "\n", true},
		{"exactly minimum", strings.Repeat("a", 32) + "\n", false},
		{"exactly maximum", strings.Repeat("a", 256) + "\n", false},
		{"one over maximum", strings.Repeat("a", 257) + "\n", true},
		{"padding is trimmed before measuring", "\n  " + strings.Repeat("a", 32) + "  \r\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "redline.yaml")
			if err := os.WriteFile(apiauth.TokenPath(configPath), []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			token, err := apiauth.ReadToken(configPath)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected invalid length error, got token %q", token)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if token != strings.TrimSpace(tc.content) {
				t.Fatalf("token = %q, want trimmed content", token)
			}
		})
	}
}

// A malformed or over-permissive token file must surface as an error rather
// than being silently regenerated: replacing it would revoke every paired
// device without the operator asking for a rotation.
func TestEnsureTokenDoesNotReplaceUnusableExistingToken(t *testing.T) {
	cases := map[string]struct {
		content string
		mode    os.FileMode
	}{
		"too short":         {"short\n", 0o600},
		"broad permissions": {strings.Repeat("a", 40) + "\n", 0o644},
		"too long":          {strings.Repeat("a", 300) + "\n", 0o600},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" && tc.mode != 0o600 {
				t.Skip("POSIX permission bits are not enforced on Windows")
			}
			configPath := filepath.Join(t.TempDir(), "redline.yaml")
			path := apiauth.TokenPath(configPath)
			if err := os.WriteFile(path, []byte(tc.content), tc.mode); err != nil {
				t.Fatal(err)
			}
			// WriteFile is subject to umask; force the intended mode.
			if err := os.Chmod(path, tc.mode); err != nil {
				t.Fatal(err)
			}
			if token, err := apiauth.EnsureToken(configPath); err == nil {
				t.Fatalf("expected error, got token %q", token)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tc.content {
				t.Fatalf("EnsureToken overwrote the existing token file: %q", string(data))
			}
		})
	}
}
