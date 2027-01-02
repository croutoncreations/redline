package api

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/config"
)

// A codex_home names a login of its own. Plain `codex login` signs in the
// default one instead, which leaves this account signed out.
func TestCodexHomeAccountSignInNamesItsOwnLogin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, _, _ := liveServer(t)
	// An explicit spelling of ~/.codex is the default login, not a codex_home.
	s.config.Providers["codex-default"] = config.Provider{Provider: "codex", CodexAppServer: true, CodexHome: filepath.Join(home, ".codex")}
	s.config.Providers["codex-work"] = config.Provider{Provider: "codex", CodexAppServer: true, CodexHome: "/private/example homes/work"}
	s.config.Providers["codex-space"] = config.Provider{Provider: "codex", CodexAppServer: true, CodexHome: "/private/example/work "}
	s.config.Providers["codex-plain"] = config.Provider{Provider: "codex", CodexAppServer: true}

	for _, scope := range []string{"/v1", "/v1/android", "/v1/ios"} {
		w := send(t, s, "GET", scope+"/accounts", "")
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", scope, w.Code, w.Body.String())
		}
		var response struct {
			Accounts []struct {
				ID           string `json:"id"`
				SignIn       string `json:"sign_in"`
				CodexProfile bool   `json:"codex_profile"`
			} `json:"accounts"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		signIn, profile := map[string]string{}, map[string]bool{}
		for _, a := range response.Accounts {
			signIn[a.ID], profile[a.ID] = a.SignIn, a.CodexProfile
		}
		if !profile["codex-work"] || profile["codex-plain"] || profile["codex-default"] {
			t.Errorf("%s: codex_profile = %v", scope, profile)
		}
		if strings.Contains(signIn["codex-work"], "`codex login`") {
			t.Errorf("%s: guidance signs in the default login: %q", scope, signIn["codex-work"])
		}
		if plain := signIn["codex-plain"] + signIn["codex-default"]; strings.Count(plain, "with `codex login`") != 2 {
			t.Errorf("%s: default login guidance = %q", scope, plain)
		}
		// The computer names the directory; a phone is never sent it.
		if scope == "/v1" {
			if want := "`CODEX_HOME='/private/example homes/work' codex login`"; !strings.Contains(signIn["codex-work"], want) {
				t.Errorf("guidance = %q, want %q", signIn["codex-work"], want)
			}
			// Codex is given the directory as written, trailing space included.
			if want := "`CODEX_HOME='/private/example/work ' codex login`"; !strings.Contains(signIn["codex-space"], want) {
				t.Errorf("guidance = %q, want %q", signIn["codex-space"], want)
			}
		} else if strings.Contains(w.Body.String(), "example homes") {
			t.Errorf("%s sent the directory: %s", scope, w.Body.String())
		}
	}
}
