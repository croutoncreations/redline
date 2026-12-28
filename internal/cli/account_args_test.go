package cli_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Flag parsing stops at the first stray argument, so an unquoted two-word
// label used to drop every flag after it: the account was saved on the default
// login instead of the card, without the label's second word, and the command
// reported success.
func TestAccountAddAndEditRejectStrayArgumentsBeforeCallingTheService(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		t.Errorf("unexpected request %s %s %s", r.Method, r.URL.Path, body)
		_, _ = w.Write([]byte(accountsReply))
	}))
	defer server.Close()
	for _, args := range [][]string{
		{"add", "claude-client", "--provider", "claude", "--label", "Client", "Work", "--card", "claude@ab12cd34"},
		{"edit", "claude-client", "--label", "Client", "Work", "--card", "claude@ab12cd34"},
	} {
		code, stdout, stderr := runCLI(t, "", append([]string{"--api", server.URL, "account"}, args...)...)
		if code != 1 || !strings.Contains(stderr, `unexpected argument "Work"`) {
			t.Errorf("%v: code = %d stdout = %q stderr = %q", args, code, stdout, stderr)
		}
	}
}

func TestAddAccountCommandsThatWriteTheFileRejectStrayArguments(t *testing.T) {
	for _, command := range []string{"add-profile", "add-openai-credits", "add-claude-credits"} {
		t.Run(command, func(t *testing.T) {
			var configPath string
			var args []string
			if command == "add-profile" {
				_, configPath = profileHome(t)
				args = []string{"claude-kilo", "--dir", "~/.claude-cc-kilo", "--label", "Kilo", "Work", "--dry-run"}
			} else {
				configPath, _ = creditsHome(t)
				args = []string{"api-credits", "--label", "Linked", "Work", "--min-balance", "10"}
			}
			code, stdout, stderr := runCLI(t, "", append([]string{"--config", configPath, "account", command}, args...)...)
			if code != 1 || !strings.Contains(stderr, `unexpected argument "Work"`) {
				t.Errorf("code = %d stdout = %q stderr = %q", code, stdout, stderr)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(configPath), "accounts.yaml")); !os.IsNotExist(err) {
				t.Errorf("a rejected command wrote the accounts file (%v)", err)
			}
		})
	}
}

// Only the ID was read, so everything after it was dropped: disabling two
// accounts left the second one running work, and `remove <id> --dry-run`
// removed the account. Both reported success.
func TestAccountDisableEnableAndRemoveRejectExtraArgumentsBeforeCallingTheService(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		_, _ = w.Write([]byte(accountsReply))
	}))
	defer server.Close()
	for _, args := range [][]string{
		{"disable", "claude-client", "claude-work"},
		{"enable", "claude-client", "claude-work"},
		{"remove", "claude-client", "claude-work"},
		{"remove", "claude-client", "--dry-run"},
	} {
		code, stdout, stderr := runCLI(t, "", append([]string{"--api", server.URL, "account"}, args...)...)
		usage := "usage: redline account " + args[0] + " <id>"
		if code != 1 || !strings.Contains(stderr, usage) {
			t.Errorf("%v: code = %d stdout = %q stderr = %q", args, code, stdout, stderr)
		}
	}
}
