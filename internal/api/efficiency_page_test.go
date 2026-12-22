package api_test

import (
	"bytes"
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

// With an API token, /efficiency behaves like the other dashboard pages: a
// signed-out visitor gets the sign-in page (not a JSON 401), and an
// ?access_token= link is exchanged for a session cookie and stripped.
func TestEfficiencyPageSignsInLikeTheDashboard(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := testConfig("http://unused")
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	server := httptest.NewServer(api.NewServer(cfg, db, func() time.Time { return apiNow }))
	defer server.Close()
	client := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}

	request, err := http.NewRequest(http.MethodGet, server.URL+"/efficiency", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Accept", "text/html")
	signedOut, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = signedOut.Body.Close()
	if !strings.Contains(signedOut.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("signed-out /efficiency: status=%d content-type=%q", signedOut.StatusCode, signedOut.Header.Get("Content-Type"))
	}

	bootstrap, err := client.Get(server.URL + "/efficiency?range=4&access_token=" + url.QueryEscape(cfg.APIToken))
	if err != nil {
		t.Fatal(err)
	}
	_ = bootstrap.Body.Close()
	location := bootstrap.Header.Get("Location")
	if bootstrap.StatusCode != http.StatusSeeOther || len(bootstrap.Cookies()) != 1 ||
		!strings.HasPrefix(location, "/efficiency") || strings.Contains(location, "access_token") {
		t.Fatalf("bootstrap: status=%d location=%q cookies=%d", bootstrap.StatusCode, location, len(bootstrap.Cookies()))
	}
}

func TestEfficiencyPageServesTheDashboard(t *testing.T) {
	t.Parallel()
	server, _ := newAPIServer(t, codexPayload)
	for _, test := range []struct{ path, contentType, contains string }{
		{"/efficiency", "text/html", `id="efficiency-view"`},
		{"/assets/efficiency.js", "text/javascript", "/v1/metrics/efficiency"},
		{"/assets/efficiency.css", "text/css", ".eff-hero"},
	} {
		resp, err := http.Get(server.URL + test.path)
		if err != nil {
			t.Fatal(err)
		}
		body := new(bytes.Buffer)
		_, _ = body.ReadFrom(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), test.contentType) || !strings.Contains(body.String(), test.contains) {
			t.Fatalf("GET %s: status=%d content-type=%q", test.path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
}
