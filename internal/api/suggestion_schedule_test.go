package api_test

import (
	"github.com/croutoncreations/redline/internal/domain"
	"net/http"
	"os/exec"
	"testing"
)

func TestSuggestionScheduleAPIPersistsAndRejectsUnsafeCadence(t *testing.T) {
	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git: %s %v", out, err)
	}
	if out, err := exec.Command("git", "-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "initial").CombinedOutput(); err != nil {
		t.Fatalf("commit: %s %v", out, err)
	}
	server, db := newAPIServer(t, codexPayload)
	postJSON[domain.ExecutionProfile](t, server.URL+"/v1/profiles", map[string]any{"id": "discovery", "provider_account_id": "codex-main", "harness_type": "codex-cli", "workspace_provider": "git-worktree", "repository": repo})
	task := postJSON[domain.Task](t, server.URL+"/v1/tasks", map[string]any{"id": "discovery-job", "name": "Discover", "prompt": "Propose work", "execution_profile_id": "discovery", "type": "recurring", "min_interval": "24h", "suggestion_schedule": "after_resolved"})
	if task.SuggestionSchedule != "after_resolved" || task.SuggestionResolution != "completed" {
		t.Fatalf("task=%+v", task)
	}
	requestStatus(t, http.MethodPatch, server.URL+"/v1/tasks/"+task.ID, `{"suggestion_resolution":"queued"}`, http.StatusOK)
	saved, err := db.GetTask(t.Context(), task.ID)
	if err != nil || saved.SuggestionResolution != "queued" {
		t.Fatalf("saved=%+v %v", saved, err)
	}
	requestStatus(t, http.MethodPatch, server.URL+"/v1/tasks/"+task.ID, `{"min_interval":"0s"}`, http.StatusBadRequest)
	requestStatus(t, http.MethodPatch, server.URL+"/v1/tasks/"+task.ID, `{"firesale_min_interval":"1m"}`, http.StatusBadRequest)
}
