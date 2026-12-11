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
		name  string
		token string
		ok    bool
	}{
		{"empty", "", false},
		{"whitespace only", "   \n", false},
		{"one short of minimum", strings.Repeat("a", 31), false},
		{"minimum", strings.Repeat("a", 32), true},
		{"maximum", strings.Repeat("a", 256), true},
		{"one over maximum", strings.Repeat("a", 257), false},
		{"surrounding whitespace is trimmed before measuring", "  " + strings.Repeat("a", 32) + " \r\n", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "redline.yaml")
			if err := os.WriteFile(apiauth.TokenPath(configPath), []byte(tc.token), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := apiauth.ReadToken(configPath)
			if tc.ok {
				if err != nil || got != strings.TrimSpace(tc.token) {
					t.Fatalf("ReadToken = %q, %v; want trimmed token", got, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ReadToken accepted invalid token %q", got)
			}
			if strings.Contains(err.Error(), strings.TrimSpace(tc.token)) && strings.TrimSpace(tc.token) != "" {
				t.Fatalf("error leaks token contents: %v", err)
			}
		})
	}
}

// EnsureToken must fail closed on an existing but unusable token file. Silently
// regenerating would revoke every paired device; returning a weak token would
// weaken authentication.
func TestEnsureTokenDoesNotReplaceUnusableExistingToken(t *testing.T) {
	cases := []struct {
		name string
		body string
		mode os.FileMode
	}{
		{"too short", "short\n", 0o600},
		{"group readable", strings.Repeat("a", 40) + "\n", 0o640},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.mode != 0o600 && runtime.GOOS == "windows" {
				t.Skip("Windows has no POSIX permission bits")
			}
			configPath := filepath.Join(t.TempDir(), "redline.yaml")
			path := apiauth.TokenPath(configPath)
			if err := os.WriteFile(path, []byte(tc.body), tc.mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, tc.mode); err != nil {
				t.Fatal(err)
			}
			if token, err := apiauth.EnsureToken(configPath); err == nil {
				t.Fatalf("EnsureToken returned %q for an unusable token file", token)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tc.body {
				t.Fatalf("EnsureToken rewrote the existing file: %q", data)
			}
		})
	}
}

func TestRotateTokenLeavesNoTemporaryFilesAndProducesValidToken(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "redline.yaml")
	if _, err := apiauth.EnsureToken(configPath); err != nil {
		t.Fatal(err)
	}
	rotated, err := apiauth.RotateToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := apiauth.ReadToken(configPath)
	if err != nil || stored != rotated {
		t.Fatalf("stored token = %q, %v; want %q", stored, err, rotated)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "api-token" {
		t.Fatalf("directory contains leftovers: %v", entries)
	}
}
