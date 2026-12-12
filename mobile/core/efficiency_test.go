package core

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchEfficiencyPassesTheReportThrough(t *testing.T) {
	report := `{"range":"4","exclude_early":true,"groups":[]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/metrics/efficiency" ||
			r.URL.Query().Get("range") != "4" || r.URL.Query().Get("exclude_early") != "true" {
			t.Errorf("request = %s %s", r.Method, r.URL.String())
		}
		fmt.Fprint(w, report)
	}))
	defer server.Close()
	raw, err := NewClient(server.URL, "token").FetchEfficiency("4", true)
	if err != nil || raw != report {
		t.Fatalf("%s %v", raw, err)
	}
}

func TestFetchEfficiencyLeavesDefaultsToTheDesktop(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "range=last" {
			t.Errorf("query = %q", r.URL.RawQuery)
		}
		fmt.Fprint(w, `{"groups":[]}`)
	}))
	defer server.Close()
	if _, err := NewClient(server.URL, "token").FetchEfficiency("last", false); err != nil {
		t.Fatal(err)
	}
}

// A desktop that predates the endpoint answers 404, which the app shows as
// "update Redline on your Mac".
func TestFetchEfficiencyNotFoundOnOlderDesktop(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()
	if _, err := NewClient(server.URL, "token").FetchEfficiency("last", false); !IsNotFound(err) {
		t.Fatalf("expected typed 404, got %v", err)
	}
}
