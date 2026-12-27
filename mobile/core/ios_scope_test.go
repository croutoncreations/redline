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
