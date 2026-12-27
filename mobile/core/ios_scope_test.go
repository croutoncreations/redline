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
