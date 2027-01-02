package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/discovery"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

// A caller that goes away kills the discovery commands it started, so what
// they reported must not be served to later callers.
func TestProfileOptionsDoNotCacheAnAbandonedDiscovery(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	discoverer := discovery.Service{
		LookPath: func(name string) (string, error) { return "/bin/" + name, nil },
		// Like exec.CommandContext: a command for a dead context fails.
		Run: func(ctx context.Context, _ string, args ...string) ([]byte, error) {
			if args[0] == "status" {
				return []byte(`{"isAuthenticated":false}`), ctx.Err()
			}
			return []byte("1.0.0"), ctx.Err()
		},
		ReadFile: func(string) ([]byte, error) { return []byte(`{}`), nil },
	}
	server := api.NewServerWithHarnessDiscoverer(testConfig("http://unused"), db, func() time.Time { return apiNow }, discoverer)

	abandoned, cancel := context.WithCancel(t.Context())
	cancel()
	server.ServeHTTP(httptest.NewRecorder(),
		httptest.NewRequestWithContext(abandoned, http.MethodGet, "http://127.0.0.1/v1/profile-options", nil))

	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/v1/profile-options", nil))
	var catalog discovery.Catalog
	if err := json.NewDecoder(response.Body).Decode(&catalog); err != nil {
		t.Fatalf("status=%d: %v", response.Code, err)
	}
	if len(catalog.Harnesses) == 0 {
		t.Fatal("no harnesses")
	}
	for _, harness := range catalog.Harnesses {
		if harness.Error != "" {
			t.Errorf("%s: served the abandoned request's failure: %s", harness.ID, harness.Error)
		}
	}
}
