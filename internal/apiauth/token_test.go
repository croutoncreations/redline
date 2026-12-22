package apiauth_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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
	// Explicitly set the test mode even under a restrictive umask.
	if err := os.Chmod(path, 0o644); err != nil {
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
	// Explicitly set the test mode even under a restrictive umask.
	if err := os.Chmod(path, 0o644); err != nil {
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
		"empty":           "",
		"whitespace only": "   \n",
		"too short":       strings.Repeat("a", 31) + "\n",
		"too long":        strings.Repeat("a", 257) + "\n",
	}
	for name, contents := range cases {
		t.Run(name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "redline.yaml")
			if err := os.WriteFile(apiauth.TokenPath(configPath), []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := apiauth.ReadToken(configPath); err == nil {
				t.Fatal("expected invalid length error")
			}
		})
	}
}

func TestReadTokenAcceptsLengthBoundsAndTrimsWhitespace(t *testing.T) {
	for _, length := range []int{32, 256} {
		configPath := filepath.Join(t.TempDir(), "redline.yaml")
		want := strings.Repeat("a", length)
		if err := os.WriteFile(apiauth.TokenPath(configPath), []byte("  "+want+" \r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := apiauth.ReadToken(configPath)
		if err != nil || got != want {
			t.Fatalf("length %d: got %q, err %v", length, got, err)
		}
	}
}

// EnsureToken must never "repair" a credential it cannot trust by silently
// replacing it: that would hide a permissions problem and invalidate every
// paired device without the operator asking for rotation.
func TestEnsureTokenDoesNotOverwriteUnusableExistingToken(t *testing.T) {
	cases := map[string]struct {
		contents string
		mode     os.FileMode
	}{
		"too short":        {"short\n", 0o600},
		"empty":            {"", 0o600},
		"group readable":   {strings.Repeat("a", 40), 0o640},
		"broad permission": {strings.Repeat("a", 40) + "\n", 0o644},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if tc.mode != 0o600 && runtime.GOOS == "windows" {
				t.Skip("POSIX permission bits are not enforced on Windows")
			}
			configPath := filepath.Join(t.TempDir(), "redline.yaml")
			path := apiauth.TokenPath(configPath)
			if err := os.WriteFile(path, []byte(tc.contents), tc.mode); err != nil {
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
			if string(data) != tc.contents {
				t.Fatalf("EnsureToken modified the existing token file: %q", data)
			}
		})
	}
}

// Concurrent first-run callers must converge on a single credential.
func TestEnsureTokenConcurrentCallersAgree(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "redline.yaml")
	const callers = 16
	tokens := make([]string, callers)
	errs := make([]error, callers)
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	ready.Add(callers)
	done.Add(callers)
	for i := 0; i < callers; i++ {
		go func(i int) {
			defer done.Done()
			ready.Done()
			<-start
			tokens[i], errs[i] = apiauth.EnsureToken(configPath)
		}(i)
	}
	ready.Wait()
	close(start)
	done.Wait()
	entries, err := os.ReadDir(filepath.Dir(configPath))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(apiauth.TokenPath(configPath)) {
		t.Fatal("expected only the published token after concurrent creation")
	}
	stored, err := apiauth.ReadToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	for i := range tokens {
		if errs[i] != nil {
			t.Fatalf("caller %d: %v", i, errs[i])
		}
		if tokens[i] != stored {
			t.Fatalf("caller %d received a different token", i)
		}
	}
}
