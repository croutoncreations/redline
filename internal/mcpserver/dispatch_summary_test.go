package mcpserver_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// /v1/scheduler/execute succeeds whether or not it launched anything; only a
// response with a run did. The summary is what an agent repeats to its user.
func TestSchedulerDispatchSummarySaysWhetherAJobLaunched(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{
			name: "launched", status: http.StatusAccepted,
			body: `{"result":{"decision":"RUN","reason":"surplus"},"run":{"id":"run-1"}}`,
			want: "Dispatched run run-1 for claude.",
		},
		{
			name: "held back", status: http.StatusOK,
			body: `{"result":{"decision":"WAIT","reason":"ahead of pace"}}`,
			want: "No job launched for claude: WAIT, ahead of pace.",
		},
		{
			name: "usage unknown", status: http.StatusOK,
			body: `{"result":{"decision":"UNKNOWN","reason":"usage snapshot is stale"}}`,
			want: "No job launched for claude: UNKNOWN, usage snapshot is stale.",
		},
		{
			name: "nothing eligible", status: http.StatusOK,
			body: `{"result":{"decision":"RUN","reason":"surplus","task_selection_reason":"no queued task is eligible"}}`,
			want: "No job launched for claude: RUN, no queued task is eligible.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			result := callTool(t, session, "redline_scheduler_dispatch", map[string]any{"provider_account_id": "claude"})
			if result.IsError || !strings.Contains(contentText(result), tc.want) {
				t.Fatalf("error=%v content=%s\nwant summary %q", result.IsError, contentText(result), tc.want)
			}
		})
	}
}
