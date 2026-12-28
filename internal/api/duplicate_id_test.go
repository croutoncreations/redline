package api_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// Reusing an ID is the caller's conflict, not a server failure.
func TestCreatingWithATakenIDIsAConflict(t *testing.T) {
	t.Parallel()
	server, _ := newAPIServer(t, codexPayload)
	for _, create := range []struct{ path, body, want string }{
		{"/v1/runtime-connections", `{"id":"taken","runtime":"hermes","transport":"gateway","url":"http://127.0.0.1:9119","credential_source":"environment","credential_ref":"HERMES_TOKEN"}`, `runtime connection \"taken\" already exists`},
		{"/v1/agent-contexts", `{"id":"taken","runtime_connection_id":"taken","profile":"default","session_mode":"isolated"}`, `agent context \"taken\" already exists`},
		{"/v1/profiles", `{"id":"taken","provider_account_id":"codex-main","harness_type":"codex-cli","workspace_provider":"devx"}`, `execution profile \"taken\" already exists`},
		{"/v1/tasks", `{"id":"taken","name":"Taken","prompt":"test","execution_profile_id":"taken","type":"one_off"}`, `task \"taken\" already exists`},
	} {
		requestStatus(t, http.MethodPost, server.URL+create.path, create.body, http.StatusCreated)
		response, err := http.Post(server.URL+create.path, "application/json", strings.NewReader(create.body))
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusConflict || !strings.Contains(string(body), create.want) {
			t.Errorf("repeat POST %s = %d %s, want 409 saying %s", create.path, response.StatusCode, body, create.want)
		}
	}
}
