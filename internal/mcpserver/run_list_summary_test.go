package mcpserver_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// The service is asked for one run past the limit only to learn whether more
// exist, so that probe must not be reported as the number of runs.
func TestRunsListSummaryDoesNotReportTheProbeAsTheTotal(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/runs", func(w http.ResponseWriter, r *http.Request) {
		limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil {
			t.Errorf("limit: %v", err)
		}
		const recorded = 500
		runs := make([]map[string]any, min(limit, recorded))
		for i := range runs {
			runs[i] = map[string]any{"id": "run-" + strconv.Itoa(i)}
		}
		_ = json.NewEncoder(w).Encode(runs)
	})
	session := connect(t, mux)

	result := callTool(t, session, "redline_runs_list", map[string]any{})
	if result.IsError {
		t.Fatalf("runs error: %s", contentText(result))
	}
	var output struct {
		Summary string `json:"summary"`
	}
	decodeStructured(t, result, &output)
	if strings.Contains(output.Summary, "of 21") {
		t.Fatalf("summary = %q, but 500 runs exist", output.Summary)
	}
	if want := "Returned the 20 most recent run(s); more are available."; output.Summary != want {
		t.Fatalf("summary = %q, want %q", output.Summary, want)
	}
}
