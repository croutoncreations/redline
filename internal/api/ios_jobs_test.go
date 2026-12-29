package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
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
	defer s.push.Close()
	for index, spec := range []struct{ id, account, harness, actual, model string }{
		{"bug-hunt", "work", "codex-cli", "codex", "gpt-5"},
		{"secret", "personal", "claude-code", "claude", ""},
		{"secret-key", "key", "pi", "anthropic", ""},
		{"secret-pair", "pair", "duet", "", ""},
		{"secret-old", "removed", "codex-cli", "", ""},
		{"secret-mixed", "work", "claude-code", "", ""},
		{"secret-model", "work", "pi", "", "claude-opus"},
		{"secret-route", "work", "pi", "", "gpt-5"},
		{"secret-cmd", "work", "command", "", ""},
		{"secret-prior", "personal", "codex-cli", "anthropic", ""},
		{"rerouted", "work", "pi", "anthropic", "openai/gpt-5"},
	} {
		p := domain.ExecutionProfile{ID: "p-" + spec.id, ProviderAccountID: spec.account, HarnessType: spec.harness, Model: spec.model, WorkspaceProvider: "existing-directory"}
		switch spec.id {
		case "secret-route":
			p.HarnessArgs = []string{"--provider", "Anthropic"}
		case "secret-cmd":
			p.HarnessCommand = "/usr/bin/env claude -p"
		}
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
	// Reassigning a profile cannot transfer access to the old runs. A control
	// that raced this edit must not mutate the replacement job binding either.
	old, err := db.GetProfile(ctx, "p-secret-prior")
	if err != nil {
		t.Fatal(err)
	}
	replacement := old
	replacement.ProviderAccountID = "work"
	if err := db.UpdateProfile(ctx, replacement); err != nil {
		t.Fatal(err)
	}
	if err := db.SetTaskControlForProfile(ctx, "secret-prior", "disable", now, old, ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("stale binding mutated task: %v", err)
	}
	if !s.iosAllowedTask(ctx, "secret-prior") {
		t.Fatal("old account's execution blocked reassigned task")
	}
	if s.iosAllowedRun(ctx, "r-secret-prior") {
		t.Fatal("reassignment exposed prior run")
	}
	if err := db.UpdateProfile(ctx, old); err != nil {
		t.Fatal(err)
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
		if strings.Contains(got, "secret") || !strings.Contains(got, "bug-hunt") || strings.Contains(got, "desktop-only") || strings.Contains(got, "rerouted") {
			t.Fatalf("%s: %s", path, got)
		}
	}
	for _, path := range []string{"/v1/tasks", "/v1/runs", "/v1/providers/work/candidates"} {
		if got := request(false, "GET", path, http.StatusOK); !strings.Contains(got, "secret") {
			t.Fatalf("desktop %s missing restricted record: %s", path, got)
		}
	}
	for _, id := range []string{"secret", "secret-key", "secret-pair", "secret-mixed", "secret-model", "secret-old", "secret-route", "secret-cmd", "rerouted"} {
		for _, control := range []string{"disable", "enable", "dispatch"} {
			request(true, "POST", "/v1/tasks/"+id+"/"+control, http.StatusNotFound)
		}
		task, err := db.GetTask(ctx, id)
		if err != nil || !task.Enabled {
			t.Fatalf("changed %s: %v", id, err)
		}
	}
	for _, id := range []string{"secret", "secret-key", "secret-pair", "secret-mixed", "secret-model", "secret-old", "secret-route", "secret-cmd", "rerouted"} {
		for _, suffix := range []string{"", "/events", "/logs"} {
			request(true, "GET", "/v1/runs/r-"+id+suffix, http.StatusNotFound)
		}
		request(true, "POST", "/v1/runs/r-"+id+"/read", http.StatusNotFound)
	}
	// A failed retry should not clear the routing observed on the last success.
	if _, err := db.AdmitTask(ctx, "failed-retry", "rerouted", "work", "", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteRun(ctx, "failed-retry", domain.RunCompletion{State: domain.RunFailed}, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if s.iosNotificationAllowed(ctx, domain.NotificationEvent{TaskID: "rerouted"}) {
		t.Fatal("allowed an alert for a previously rerouted job")
	}
	// A legacy [] and a nil argument list represent the same unpinned arguments.
	oldArgs, err := db.GetProfile(ctx, "p-bug-hunt")
	if err != nil {
		t.Fatal(err)
	}
	oldArgs.HarnessArgs = []string{}
	if err := db.SetTaskControlForProfile(ctx, "bug-hunt", "disable", now, oldArgs, ""); err != nil {
		t.Errorf("empty arguments failed to match null: %v", err)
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

func TestIOSRetryResumesOnlyAccountsItControls(t *testing.T) {
	ctx, now := t.Context(), time.Now().UTC()
	db, err := storetest.Open(filepath.Join(t.TempDir(), "retry.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewServer(config.Config{Providers: map[string]config.Provider{"work": {Provider: "codex"}, "personal": {Provider: "claude"}}}, db, func() time.Time { return now })
	defer s.push.Close()
	// "hidden" uses an account iOS controls, but its harness keeps it out of scope.
	for _, job := range []struct{ id, account, harness string }{
		{"work", "work", "codex-cli"}, {"personal", "personal", "codex-cli"}, {"hidden", "work", "claude-code"},
	} {
		if err := db.CreateProfile(ctx, domain.ExecutionProfile{ID: job.id, ProviderAccountID: job.account, HarnessType: job.harness, WorkspaceProvider: "devx"}, now); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateTask(ctx, domain.Task{ID: job.id, Name: job.id, ExecutionProfileID: job.id, Type: domain.OneOff}, now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.AdmitTask(ctx, "r-"+job.id, job.id, job.account, "", now); err != nil {
			t.Fatal(err)
		}
		if err := db.CompleteRun(ctx, "r-"+job.id, domain.RunCompletion{State: domain.RunFailed}, now); err != nil {
			t.Fatal(err)
		}
		if err := db.SetProviderPaused(ctx, job.account, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		job, account string
		want         int
	}{
		{"personal", "personal", http.StatusNotFound},
		{"work", "personal", http.StatusNotFound},
		{"hidden", "work", http.StatusNotFound},
		{"work", "work", http.StatusOK},
	} {
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, withIOSScope(httptest.NewRequest("POST", "/v1/tasks/"+tt.job+"/retry", strings.NewReader(`{"resume_account":"`+tt.account+`"}`))))
		if w.Code != tt.want {
			t.Errorf("retry %s resuming %s: status %d, want %d, %s", tt.job, tt.account, w.Code, tt.want, w.Body.String())
		}
		for account, want := range map[string]bool{"personal": true, "work": tt.want != http.StatusOK} {
			if paused, err := db.ProviderPaused(ctx, account); err != nil || paused != want {
				t.Errorf("after retry %s resuming %s: %s paused = %v, want %v (err %v)", tt.job, tt.account, account, paused, want, err)
			}
		}
	}
	for _, id := range []string{"personal", "hidden"} {
		if task, err := db.GetTask(ctx, id); err != nil || task.State != domain.Failed {
			t.Errorf("out-of-scope job changed: %#v, %v", task, err)
		}
	}
}

func TestIOSUnpinnedExecutions(t *testing.T) {
	ctx := t.Context()
	db, err := storetest.Open(filepath.Join(t.TempDir(), "routes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewServer(config.Config{Providers: map[string]config.Provider{"work": {Provider: "codex"}}}, db, time.Now)
	defer s.push.Close()
	if s.iosProfileMatches(ctx, domain.Task{ID: "job", ExecutionProfileID: "p", RuntimeJobID: "external"}, domain.ExecutionProfile{ID: "p", ProviderAccountID: "work", HarnessType: "codex-cli"}) {
		t.Error("runtime job displayed despite unavailable controls")
	}
	for _, tt := range []struct {
		harness, model, cmd string
		args                []string
		want                bool
	}{
		{"pi", "", "", nil, false},
		{"pi", "openrouter/openrouter/auto", "", nil, false},
		{"pi", "openrouter/auto:nitro", "", nil, false},
		{"opencode", "openai/gpt-5", "", []string{"-mauto"}, false},
		{"hermes", "openai/gpt-5", "", []string{"--profile", "fallback"}, false},
		{"opencode", "openai/gpt-5", "", []string{"--agent=custom"}, false},
		{"pi", "default", "", nil, false},
		{"pi", "gpt-5", "", nil, false},
		{"pi", "openai/gpt-5", "", nil, true},
		{"pi", "openai-codex/gpt-5", "", []string{"--model=default"}, false},
		{"opencode", "", "", nil, false},
		{"hermes", "default", "", nil, false},
		{"command", "", "/opt/homebrew/bin/pi --print", nil, false},
		{"command", "", "env opencode run", nil, false},
		{"command", "", "npx @mariozechner/pi-coding-agent", nil, false},
		{"command", "", "./scripts/assemble", nil, true},
		{"codex-cli", "", "", nil, true},
	} {
		p := domain.ExecutionProfile{ID: "p", ProviderAccountID: "work", HarnessType: tt.harness, Model: tt.model, HarnessCommand: tt.cmd, HarnessArgs: tt.args}
		if got := s.iosTaskMatches(ctx, domain.Task{ID: "job", ExecutionProfileID: p.ID}, p); got != tt.want {
			t.Errorf("%+v: got %v", tt, got)
		}
	}
}

func TestIOSHiddenExecutionHooks(t *testing.T) {
	s, _, _ := liveServer(t)
	for _, hook := range []string{"claude -p", "env pi --print", "opencode run"} {
		p := domain.ExecutionProfile{ID: "p", ProviderAccountID: "other", HarnessType: "codex-cli", OnUsageLimitCommand: hook}
		if s.iosProfileMatches(t.Context(), domain.Task{ExecutionProfileID: p.ID}, p) {
			t.Errorf("allowed hidden fallback %q", hook)
		}
	}
}
