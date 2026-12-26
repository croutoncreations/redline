package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/apiclient"
)

func TestReloadAccountsAsksOnlyTheServiceUsingThisFile(t *testing.T) {
	directory := t.TempDir()
	mine, theirs := filepath.Join(directory, "accounts.yaml"), filepath.Join(directory, "other.yaml")
	for _, path := range []string{mine, theirs} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		serves  string
		token   string
		status  int
		want    string
		reloads int
	}{
		"applied":         {mine, "token", http.StatusOK, accountsApplied, 1},
		"another service": {theirs, "token", http.StatusOK, accountsNotApplied, 0},
		"no token":        {mine, "", http.StatusOK, accountsNotApplied, 0},
		"refused":         {mine, "token", http.StatusConflict, "did not apply it", 1},
	} {
		t.Run(name, func(t *testing.T) {
			reloads := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path == "/v1/accounts/reload" {
					reloads++
					w.WriteHeader(tc.status)
				}
				_, _ = w.Write([]byte(`{"error":"no","accounts":[],"accounts_file":` + strconv.Quote(tc.serves) + `}`))
			}))
			defer server.Close()
			got := reloadAccounts(apiclient.Client{BaseURL: server.URL, Token: tc.token}, mine)
			if !strings.Contains(got, tc.want) || reloads != tc.reloads {
				t.Fatalf("%q after %d reloads", got, reloads)
			}
		})
	}
}
