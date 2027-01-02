package core

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIOSScopeOldDesktopNeverFallsBack(t *testing.T) {
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/ios/dashboard" {
			t.Errorf("unscoped request %s", r.URL.Path)
		}
		http.NotFound(w, r)
	}))
	defer h.Close()
	c := NewClient(h.URL, "test")
	c.EnableIOSScope()
	if _, err := c.FetchUsage(); !IsIOSUpgradeRequired(err) {
		t.Fatalf("expected upgrade error: %v", err)
	}
}

func TestIOSScopeRejectsRedirects(t *testing.T) {
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/dashboard" {
			t.Error("followed unscoped redirect")
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/v1/dashboard", http.StatusFound)
	}))
	defer h.Close()
	c := NewClient(h.URL, "test")
	c.EnableIOSScope()
	if _, err := c.FetchUsage(); err == nil {
		t.Fatal("redirect accepted")
	}
	if err := c.consumeUsageStream(t.Context(), nil, usageFields, func() {}); err == nil {
		t.Fatal("stream redirect accepted")
	}
}

func TestAndroidFullViewKeepsAlertsScoped(t *testing.T) {
	c := NewClient("http://127.0.0.1", "test")
	c.EnableAndroidFullView()
	for _, path := range []string{"/v1/dashboard?fields=providers", "/v1/dashboard/events?fields=providers", "/v1/accounts", "/v1/firesales", "/v1/metrics/efficiency?range=all", "/v1/scheduler/enable"} {
		if got := c.scopedPath(path); got != path {
			t.Errorf("full view sent %s to %s", path, got)
		}
	}
	for _, query := range []string{"", "?after_id=3", "?latest=1"} {
		if got := c.scopedPath("/v1/notifications" + query); got != "/v1/android/notifications"+query {
			t.Errorf("alerts went to %s", got)
		}
	}
}

func TestAndroidScopeNoLegacyFallback(t *testing.T) {
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/android/dashboard" {
			t.Errorf("unscoped: %s", r.URL.Path)
		}
		http.NotFound(w, r)
	}))
	defer h.Close()
	c := NewClient(h.URL, "test")
	c.EnableAndroidScope()
	if _, err := c.FetchUsage(); !IsAndroidUpgradeRequired(err) {
		t.Fatal("missing upgrade error")
	}
	for _, path := range []string{"accounts", "accounts/personal", "firesales/personal", "providers/personal/candidates", "accounts/discover/codex", "dashboard/events?fields=providers", "notifications?after_id=3", "metrics/efficiency?range=all", "resets"} {
		if c.scopedPath("/v1/"+path) != "/v1/android/"+path {
			t.Errorf("unscoped %s", path)
		}
	}
	if c.scopedPath("/v1/scheduler/enable") != "/v1/android/scheduler/enable" {
		t.Fatal("lost scheduler control")
	}
}
