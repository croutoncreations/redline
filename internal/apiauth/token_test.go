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

func writeToken(t *testing.T, content string) (string, string) {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), "redline.yaml")
	path := apiauth.TokenPath(configPath)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return configPath, path
}

func TestReadTokenRejectsOutOfRangeLengths(t *testing.T) {
	for name, content := range map[string]string{
		"empty":      "",
		"whitespace": "  \n\n",
		"too short":  strings.Repeat("a", 31) + "\n",
		"too long":   strings.Repeat("a", 257) + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			configPath, _ := writeToken(t, content)
			if _, err := apiauth.ReadToken(configPath); err == nil || !strings.Contains(err.Error(), "invalid length") {
				t.Fatalf("err = %v, want invalid length", err)
			}
		})
	}
	for name, token := range map[string]string{
		"minimum": strings.Repeat("a", 32),
		"maximum": strings.Repeat("a", 256),
	} {
		t.Run(name, func(t *testing.T) {
			configPath, _ := writeToken(t, "  "+token+"\r\n")
			got, err := apiauth.ReadToken(configPath)
			if err != nil || got != token {
				t.Fatalf("token = %q, err = %v", got, err)
			}
		})
	}
}

// A malformed or over-permissive existing credential must surface as an error:
// silently regenerating would hide tampering and invalidate paired devices.
func TestEnsureTokenDoesNotOverwriteUnusableCredential(t *testing.T) {
	configPath, path := writeToken(t, "short\n")
	if _, err := apiauth.EnsureToken(configPath); err == nil {
		t.Fatal("expected EnsureToken to reject a too-short token")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "short\n" {
		t.Fatalf("token file changed: %q, %v", data, err)
	}

	if runtime.GOOS == "windows" {
		return // no POSIX permission bits to check
	}
	broad := strings.Repeat("b", 40) + "\n"
	configPath, path = writeToken(t, broad)
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := apiauth.EnsureToken(configPath); err == nil {
		t.Fatal("expected EnsureToken to reject a group-readable token")
	}
	data, err = os.ReadFile(path)
	if err != nil || string(data) != broad {
		t.Fatalf("token file changed: %q, %v", data, err)
	}
}

func TestRotateTokenFailureKeepsPreviousToken(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permissions are not enforced here")
	}
	configPath, path := writeToken(t, strings.Repeat("c", 40)+"\n")
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := apiauth.RotateToken(configPath); err == nil {
		t.Fatal("expected rotation to fail when the directory is read-only")
	}
	got, err := apiauth.ReadToken(configPath)
	if err != nil || got != strings.Repeat("c", 40) {
		t.Fatalf("previous token not preserved: %q, %v", got, err)
	}
}
