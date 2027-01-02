package api_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

// An ?access_token= link on this machine is traded for a local dashboard
// session, which may spend banked resets. Only the owner token earns one.
func TestDashboardLinkWithWrongAccessTokenIsRefused(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg := testConfig("http://unused")
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	server := api.NewServer(cfg, db, func() time.Time { return apiNow })

	for name, token := range map[string]string{
		"same length": strings.Repeat("x", len(cfg.APIToken)),
		"prefix":      cfg.APIToken[:len(cfg.APIToken)-1],
		"extended":    cfg.APIToken + "x",
		"other case":  strings.ToUpper(cfg.APIToken),
	} {
		for _, path := range []string{"/", "/dashboard", "/m", "/efficiency"} {
			t.Run(name+" "+path, func(t *testing.T) {
				w := httptest.NewRecorder()
				server.ServeHTTP(w, httptest.NewRequest(http.MethodGet,
					"http://localhost"+path+"?access_token="+url.QueryEscape(token), nil))
				if w.Code != http.StatusUnauthorized {
					t.Errorf("status = %d, want 401: %s", w.Code, w.Body)
				}
				if cookies := w.Result().Cookies(); len(cookies) != 0 {
					t.Errorf("set %d cookies", len(cookies))
				}
				sessions, err := db.DeviceSessions(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if len(sessions) != 0 {
					t.Fatalf("created device sessions: %+v", sessions)
				}
			})
		}
	}
}
