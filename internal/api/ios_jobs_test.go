package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

func TestIOSJobScope(t *testing.T) {
	ctx := t.Context()
	db, err := storetest.Open(filepath.Join(t.TempDir(), "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	s := NewServer(config.Config{Providers: map[string]config.Provider{
		"work": {Provider: "codex"}, "personal": {Provider: "claude"}, "key": {Provider: "anthropic-api-credits"}, "pair": {Provider: "duet"},
	}}, db, func() time.Time { return now })
	for index, spec := range []struct{ id, account, harness, actual, model string }{
		{"bug-hunt", "work", "codex-cli", "codex", "gpt-5"},
		{"secret", "personal", "claude-code", "claude", ""},
		{"secret-key", "key", "pi", "anthropic", ""},
		{"secret-pair", "pair", "duet", "", ""},
		{"secret-old", "removed", "codex-cli", "", ""},
		{"secret-mixed", "work", "claude-code", "", ""},
		{"secret-model", "work", "pi", "", "claude-opus"},
		{"rerouted", "work", "pi", "anthropic", ""},
	} {
		p := domain.ExecutionProfile{ID: "p-" + spec.id, ProviderAccountID: spec.account, HarnessType: spec.harness, Model: spec.model, WorkspaceProvider: "existing-directory"}
		if err := db.CreateProfile(ctx, p, now); err != nil {
			t.Fatal(err)
		}
		task := domain.Task{ID: spec.id, Name: spec.id, Prompt: "desktop-only prompt", ExecutionProfileID: p.ID, Type: domain.Recurring}
		if err := db.CreateTask(ctx, task, now); err != nil {
			t.Fatal(err)
		}
		started := now.Add(time.Duration(index) * time.Second)
		id := "r-" + spec.id
		if _, err := db.AdmitTask(ctx, id, task.ID, spec.account, "", started); err != nil {
			t.Fatal(err)
		}
		if err := db.CompleteRun(ctx, id, domain.RunCompletion{State: domain.RunCompleted, ActualProvider: spec.actual, Summary: spec.id}, started); err != nil {
			t.Fatal(err)
		}
	}
	request := func(scoped bool, method, path string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		if scoped {
			r = withIOSScope(r)
		}
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: status %d, want %d, %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	for _, path := range []string{"/v1/tasks", "/v1/runs", "/v1/runs?limit=1", "/v1/providers/work/candidates"} {
		got := request(true, "GET", path, http.StatusOK)
		if strings.Contains(got, "secret") || !strings.Contains(got, "bug-hunt") || strings.Contains(got, "desktop-only") || strings.HasPrefix(path, "/v1/runs") && strings.Contains(got, "rerouted") {
			t.Fatalf("%s: %s", path, got)
		}
	}
	for _, path := range []string{"/v1/tasks", "/v1/runs", "/v1/providers/work/candidates"} {
		if got := request(false, "GET", path, http.StatusOK); !strings.Contains(got, "secret") {
			t.Fatalf("desktop %s missing restricted record: %s", path, got)
		}
	}
	for _, id := range []string{"secret", "secret-key", "secret-pair", "secret-mixed", "secret-model", "secret-old"} {
		for _, control := range []string{"disable", "enable", "dispatch"} {
			request(true, "POST", "/v1/tasks/"+id+"/"+control, http.StatusNotFound)
		}
		task, err := db.GetTask(ctx, id)
		if err != nil || !task.Enabled {
			t.Fatalf("changed %s: %v", id, err)
		}
	}
	for _, id := range []string{"secret", "secret-key", "secret-pair", "secret-mixed", "secret-model", "secret-old", "rerouted"} {
		for _, suffix := range []string{"", "/events", "/logs"} {
			request(true, "GET", "/v1/runs/r-"+id+suffix, http.StatusNotFound)
		}
		request(true, "POST", "/v1/runs/r-"+id+"/read", http.StatusNotFound)
	}
	request(true, "GET", "/v1/runs/r-bug-hunt/events", http.StatusOK)
	request(true, "POST", "/v1/tasks/bug-hunt/disable", http.StatusOK)
	request(true, "POST", "/v1/tasks/bug-hunt/enable", http.StatusOK)
	request(true, "POST", "/v1/runs/read-all", http.StatusOK)
	runs, err := db.ListRuns(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		if (r.ActivityReadAt != nil) != (r.ID == "r-bug-hunt") {
			t.Errorf("unexpected read state for %s", r.ID)
		}
	}
}
