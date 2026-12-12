package apiauth_test

import (
	"os"
	"path/filepath"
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

func TestReadTokenRejectsInvalidLengths(t *testing.T) {
	cases := map[string]string{
		"empty":       "\n",
		"too short":   strings.Repeat("a", 31) + "\n",
		"too long":    strings.Repeat("a", 257) + "\n",
		"whitespace":  strings.Repeat(" ", 64) + "\n",
		"padded tiny": "  short  \n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "redline.yaml")
			if err := os.WriteFile(apiauth.TokenPath(configPath), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := apiauth.ReadToken(configPath); err == nil || !strings.Contains(err.Error(), "invalid length") {
				t.Fatalf("err = %v, want invalid length", err)
			}
		})
	}
}

func TestReadTokenAcceptsBoundaryLengthsAndTrimsWhitespace(t *testing.T) {
	for _, length := range []int{32, 256} {
		configPath := filepath.Join(t.TempDir(), "redline.yaml")
		want := strings.Repeat("b", length)
		if err := os.WriteFile(apiauth.TokenPath(configPath), []byte("  "+want+"\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := apiauth.ReadToken(configPath)
		if err != nil || got != want {
			t.Fatalf("length %d: got %q, err %v", length, got, err)
		}
	}
}

// A corrupt or unsafe existing token must surface as an error. Silently
// regenerating would revoke every paired device without the operator asking.
func TestEnsureTokenDoesNotOverwriteUnusableExistingToken(t *testing.T) {
	cases := map[string]struct {
		content string
		mode    os.FileMode
	}{
		"too short":         {"tiny\n", 0o600},
		"broad permissions": {strings.Repeat("c", 40) + "\n", 0o644},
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
				t.Fatalf("expected error, got token %q", token)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tc.content {
				t.Fatalf("EnsureToken modified existing file: %q", data)
			}
		})
	}
}

func TestRotateTokenRefusesCorruptTokenAndLeavesItUntouched(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "redline.yaml")
	path := apiauth.TokenPath(configPath)
	if err := os.WriteFile(path, []byte("tiny\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := apiauth.RotateToken(configPath); err == nil {
		t.Fatal("expected rotation to refuse a corrupt token")
	}
	data, _ := os.ReadFile(path)
	if string(data) != "tiny\n" {
		t.Fatalf("token file changed: %q", data)
	}
}

func TestRotateTokenFailureLeavesOriginalAndNoTempFiles(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "redline.yaml")
	original, err := apiauth.EnsureToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	// Remove write permission on the directory so temp creation fails.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	if _, err := apiauth.RotateToken(configPath); err == nil {
		t.Fatal("expected rotation to fail in a read-only directory")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	stored, err := apiauth.ReadToken(configPath)
	if err != nil || stored != original {
		t.Fatalf("original token lost: got %q err %v", stored, err)
	}
}

func TestCreatePrivateFileIsExclusiveAndOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	file, err := apiauth.CreatePrivateFile(path)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("permissions = %o, want owner-only", info.Mode().Perm())
	}
	if _, err := apiauth.CreatePrivateFile(path); !os.IsExist(err) {
		t.Fatalf("second create err = %v, want exist error", err)
	}
}
