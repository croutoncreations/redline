package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A run queued to resume after a usage limit is stored as failed, but its job
// has not failed: the desktop app shows it as paused, and so must the phone.
// A terminal usage-limit stop ("usage_limited") is still a failure.
func TestFetchRunsDoesNotCountRunsWaitingForAUsageLimitAsFailed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/runs" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(`[
{"id":"waiting","task_id":"t","state":"failed","outcome":"usage_limit_waiting","exit_code":1,
 "started_at":"2026-12-24T10:00:00Z","completed_at":"2026-12-24T10:05:00Z"},
{"id":"stopped","task_id":"t","state":"failed","outcome":"usage_limited","exit_code":1,
 "started_at":"2026-12-24T09:00:00Z","completed_at":"2026-12-24T09:05:00Z"}]`))
	}))
	defer server.Close()

	raw, err := NewClient(server.URL, "token").FetchRuns()
	if err != nil {
		t.Fatalf("FetchRuns: %v", err)
	}
	var view struct {
		FailedCount int `json:"failed_count"`
		Runs        []struct {
			ID      string `json:"id"`
			Waiting bool   `json:"waiting"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(raw), &view); err != nil {
		t.Fatal(err)
	}
	if view.FailedCount != 1 {
		t.Errorf("failed_count = %d, want 1 (only the terminal stop)", view.FailedCount)
	}
	if len(view.Runs) != 2 || !view.Runs[0].Waiting || view.Runs[1].Waiting {
		t.Errorf("runs = %+v, want only the first waiting", view.Runs)
	}
}
