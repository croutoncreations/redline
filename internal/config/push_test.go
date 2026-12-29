package config_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/croutoncreations/redline/internal/config"
)

// Windows reports 0666 for every writable file, whatever its ACL, so a mode
// requirement there would refuse every secret file and disable push.
func TestPushAcceptsAPrivateSecretFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth")
	if err := os.WriteFile(path, []byte("shared-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	token, err := (config.Push{RelayURL: "https://relay.example", AuthTokenFile: path}).ReadAuthToken()
	if err != nil || token != "shared-secret" {
		t.Fatalf("token read = %v, err = %v", token == "shared-secret", err)
	}
}

func TestPushConfigValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth")
	if err := os.WriteFile(path, []byte("shared-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		url   string
		valid bool
	}{
		{"", true}, {"https://relay.example/base", true}, {"http://localhost:1234", true}, {"http://127.0.0.1:1234", true}, {"http://[::1]:1234", true},
		{"http://relay.example", false}, {"ftp://127.0.0.1", false}, {"/relative", false}, {"https://user:password@relay.example", false}, {"https://relay.example?q=secret", false}, {"https://relay.example#fragment", false},
	} {
		p := config.Push{RelayURL: tt.url, AuthTokenFile: path}
		if err := p.Validate(); (err == nil) != tt.valid {
			t.Errorf("url=%s valid=%v err=%v", tt.url, tt.valid, err)
		}
	}
	modes := []os.FileMode{0644, 0400, 0700}
	if runtime.GOOS == "windows" {
		modes = nil // Windows has no permission bits to reject.
	}
	for _, mode := range modes {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		if err := (config.Push{RelayURL: "https://relay.example", AuthTokenFile: path}).Validate(); err == nil {
			t.Errorf("mode %o accepted", mode)
		}
	}
	if err := (config.Push{RelayURL: "https://relay.example", AuthTokenFile: path + "-missing"}).Validate(); err == nil {
		t.Fatal("missing file accepted")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	configured := validConfig + "\npush:\n  relay_url: https://relay.example\n  auth_token_file: " + path + "\n"
	cfg, err := config.Load(writeConfig(t, configured))
	if err != nil {
		t.Fatal(err)
	}
	token, err := cfg.Push.ReadAuthToken()
	if err != nil || token != "shared-secret" {
		t.Fatal("could not read startup credential")
	}
	if len(cfg.Warnings) != 0 {
		t.Fatal("push config was not recognized")
	}
	_, err = config.Load(writeConfig(t, strings.Replace(configured, "https://relay.example", "http://relay.example", 1)))
	if err == nil {
		t.Fatal("Load skipped push validation")
	}
}

// A bad push setting stops the service at startup, so the error must say which
// key failed and how. The configured file path is withheld: a secret pasted
// where the path belongs would otherwise be logged.
func TestPushConfigErrorsSayWhatWasWrong(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string, mode os.FileMode) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	good := write("good", "shared-secret\n", 0600)
	const relay = "https://relay.example"
	for _, tt := range []struct {
		name, url, file string
		wants           []string
	}{
		{"unset file", relay, "", []string{"push.auth_token_file is required"}},
		{"missing file", relay, filepath.Join(dir, "shared-secret-missing"), []string{"push.auth_token_file", "no such file or directory"}},
		{"relative path", relay, "shared-secret-relative", []string{"push.auth_token_file", "no such file or directory", "absolute path"}},
		{"loose mode", relay, write("loose", "shared-secret\n", 0644), []string{"push.auth_token_file has mode 0644", "want 0600", "chmod 600"}},
		{"directory", relay, dir, []string{"push.auth_token_file must be a regular file", "directory"}},
		{"empty file", relay, write("empty", "\n", 0600), []string{"push.auth_token_file is empty", "one line"}},
		{"two lines", relay, write("two", "shared-secret\nshared-secret\n", 0600), []string{"push.auth_token_file", "more than one line"}},
		{"unparseable", "https://u:shared-secret@relay.example/%zz", good, []string{"push.relay_url", "not a valid URL"}},
		{"no scheme", "relay.example", good, []string{"push.relay_url", "has no host", "https://"}},
		{"credentials", "https://user:shared-secret@relay.example", good, []string{"push.relay_url", "contains credentials"}},
		{"query", "https://relay.example?key=shared-secret", good, []string{"push.relay_url", "contains a query string"}},
		{"fragment", "https://relay.example#shared-secret", good, []string{"push.relay_url", "contains a fragment"}},
		{"plain http", "http://relay.example/shared-secret", good, []string{"push.relay_url requires HTTPS", "got http://relay.example"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				switch tt.name {
				case "loose mode":
					t.Skip("Windows has no permission bits to reject")
				case "missing file", "relative path":
					tt.wants = append([]string{}, tt.wants...)
					for i, want := range tt.wants {
						if want == "no such file or directory" {
							tt.wants[i] = syscall.ENOENT.Error()
						}
					}
				}
			}
			_, err := (config.Push{RelayURL: tt.url, AuthTokenFile: tt.file}).ReadAuthToken()
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tt.wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not mention %q", err, want)
				}
			}
			if strings.Contains(err.Error(), "shared-secret") || strings.Contains(err.Error(), dir) {
				t.Errorf("error repeats a configured value: %q", err)
			}
		})
	}
	err := (config.Push{RelayURL: relay, AuthTokenFile: filepath.Join(dir, "absent")}).Validate()
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file error %v does not wrap fs.ErrNotExist", err)
	}
}
