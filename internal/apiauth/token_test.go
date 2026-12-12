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
		{"empty", "", true},
		{"whitespace only", "   \n\n", true},
		{"one short of minimum", strings.Repeat("a", 31) + "\n", true},
		{"minimum", strings.Repeat("a", 32) + "\n", false},
		{"maximum", strings.Repeat("a", 256) + "\n", false},
		{"one over maximum", strings.Repeat("a", 257) + "\n", true},
		{"padding does not count toward length", "  " + strings.Repeat("a", 31) + "  \n", true},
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
					t.Fatalf("expected invalid length error, got token of %d bytes", len(token))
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

// A malformed or insecure token must never be silently replaced by
// EnsureToken: doing so would revoke every paired device without the operator
// asking, and would mask a permissions problem.
func TestEnsureTokenDoesNotOverwriteUnusableExistingToken(t *testing.T) {
	cases := []struct {
		name    string
		content string
		mode    os.FileMode
	}{
		{"too short", "short\n", 0o600},
		{"group readable", strings.Repeat("a", 40) + "\n", 0o640},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "redline.yaml")
			path := apiauth.TokenPath(configPath)
			if err := os.WriteFile(path, []byte(tc.content), tc.mode); err != nil {
				t.Fatal(err)
			}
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
				t.Fatalf("EnsureToken modified existing file: %q", string(data))
			}
		})
	}
}

func TestEnsureTokenGeneratesDistinctHighEntropyTokens(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 5; i++ {
		token, err := apiauth.EnsureToken(filepath.Join(t.TempDir(), "redline.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		// 32 random bytes in unpadded base64url is 43 characters.
		if len(token) != 43 || strings.ContainsAny(token, "+/=\n ") {
			t.Fatalf("unexpected token shape %q", token)
		}
		if seen[token] {
			t.Fatalf("duplicate token generated: %q", token)
		}
		seen[token] = true
	}
}

func TestRotateTokenFailureKeepsPreviousCredential(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory write permissions are not enforced here")
	}
	dir := t.TempDir()
	configPath := filepath.Join(dir, "redline.yaml")
	original, err := apiauth.EnsureToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	// A read-only directory makes creating the replacement file fail.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if token, err := apiauth.RotateToken(configPath); err == nil {
		t.Fatalf("expected rotation to fail, got token %q", token)
	}
	stored, err := apiauth.ReadToken(configPath)
	if err != nil {
		t.Fatalf("previous token unreadable after failed rotation: %v", err)
	}
	if stored != original {
		t.Fatalf("failed rotation changed token: %q != %q", stored, original)
	}
}
