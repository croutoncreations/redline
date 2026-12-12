package apiauth_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/apiauth"
)

func writeToken(t *testing.T, contents string, mode os.FileMode) (configPath, path string) {
	t.Helper()
	configPath = filepath.Join(t.TempDir(), "redline.yaml")
	path = apiauth.TokenPath(configPath)
	if err := os.WriteFile(path, []byte(contents), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return configPath, path
}

func TestReadTokenEnforcesLengthBounds(t *testing.T) {
	cases := []struct {
		name  string
		token string
		ok    bool
	}{
		{"empty", "", false},
		{"one short of minimum", strings.Repeat("a", 31), false},
		{"minimum", strings.Repeat("a", 32), true},
		{"maximum", strings.Repeat("a", 256), true},
		{"one over maximum", strings.Repeat("a", 257), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configPath, _ := writeToken(t, tc.token+"\n", 0o600)
			got, err := apiauth.ReadToken(configPath)
			if tc.ok {
				if err != nil || got != tc.token {
					t.Fatalf("ReadToken = %q, %v; want %q", got, err, tc.token)
				}
				return
			}
			if err == nil {
				t.Fatalf("ReadToken accepted invalid token of length %d", len(got))
			}
		})
	}
}

func TestReadTokenTrimsSurroundingWhitespace(t *testing.T) {
	token := strings.Repeat("b", 40)
	configPath, _ := writeToken(t, "\n  "+token+" \r\n", 0o600)
	got, err := apiauth.ReadToken(configPath)
	if err != nil || got != token {
		t.Fatalf("ReadToken = %q, %v; want %q", got, err, token)
	}
}

func TestReadTokenCountsLengthAfterTrimming(t *testing.T) {
	// 31 real characters padded with whitespace must not slip past the minimum.
	configPath, _ := writeToken(t, "   "+strings.Repeat("a", 31)+"   \n", 0o600)
	if _, err := apiauth.ReadToken(configPath); err == nil {
		t.Fatal("whitespace padding satisfied the minimum token length")
	}
}

// A damaged or unsafe credential must surface as an error, never be silently
// replaced: replacing it would hand out a new token without the operator
// knowing the old one may have leaked or been truncated.
func TestEnsureTokenDoesNotOverwriteInvalidExistingToken(t *testing.T) {
	cases := []struct {
		name     string
		contents string
		mode     os.FileMode
		posix    bool
	}{
		{"too short", "short\n", 0o600, false},
		{"empty file", "", 0o600, false},
		{"group readable", strings.Repeat("c", 40) + "\n", 0o640, true},
		{"world readable", strings.Repeat("c", 40) + "\n", 0o644, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.posix && runtime.GOOS == "windows" {
				t.Skip("POSIX permission bits are not enforced on Windows")
			}
			configPath, path := writeToken(t, tc.contents, tc.mode)
			if token, err := apiauth.EnsureToken(configPath); err == nil {
				t.Fatalf("EnsureToken returned %q for an invalid existing token", token)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tc.contents {
				t.Fatalf("EnsureToken modified the existing file: %q", data)
			}
		})
	}
}

func TestEnsureTokenGeneratesWellFormedUniqueTokens(t *testing.T) {
	first, err := apiauth.EnsureToken(filepath.Join(t.TempDir(), "redline.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := apiauth.EnsureToken(filepath.Join(t.TempDir(), "redline.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("two installs generated the same token")
	}
	// 32 random bytes, unpadded URL-safe base64.
	if len(first) != 43 || strings.ContainsAny(first, "+/=\n ") {
		t.Fatalf("unexpected token shape %q", first)
	}
}

func TestCreatePrivateFileIsExclusiveAndOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	file, err := apiauth.CreatePrivateFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Fatalf("permissions = %o, want 600", got)
		}
	}
	if _, err := apiauth.CreatePrivateFile(path); !errors.Is(err, os.ErrExist) {
		t.Fatalf("second create error = %v, want exist error", err)
	}
}

func TestRotateTokenFailureLeavesPreviousTokenIntact(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX directory permissions enforced")
	}
	original := strings.Repeat("d", 40)
	configPath, path := writeToken(t, original+"\n", 0o600)
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := apiauth.RotateToken(configPath); err == nil {
		t.Fatal("expected rotation to fail in a read-only directory")
	}
	got, err := apiauth.ReadToken(configPath)
	if err != nil || got != original {
		t.Fatalf("token after failed rotation = %q, %v; want %q", got, err, original)
	}
}
