package api_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
)

func TestMuseAccountRequiresOptIn(t *testing.T) {
	server, _, _ := accountsServer(t, "http://127.0.0.1:1")
	for _, body := range []map[string]any{{"id": "assistant", "provider": "muse"}, {"id": "code", "provider": "codex", "muse_beta": true}} {
		code, _, raw := accountRequest(t, "POST", server.URL+"/v1/accounts", body)
		if code != 400 || !strings.Contains(raw, "muse_beta") {
			t.Fatalf("invalid opt-in: %d %s", code, raw)
		}
	}
}

func TestMuseExplainsMissingCLI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", home)
	server, _, _ := accountsServer(t, "http://127.0.0.1:1")
	code, _, raw := accountRequest(t, "POST", server.URL+"/v1/accounts", map[string]any{"id": "assistant", "provider": "muse", "muse_beta": true})
	if code != 400 || !strings.Contains(raw, "requires muse-cli") || !strings.Contains(raw, "muse-cli status") {
		t.Fatalf("missing CLI guidance: %d %s", code, raw)
	}
}

func TestMuseDoesNotLinkRealAccountInDemo(t *testing.T) {
	const local = "http://127.0.0.1:1"
	_, db, path := accountsServer(t, local)
	cfg := testConfig(local)
	cfg.ConfigPath = filepath.Join(filepath.Dir(path), "redline.yaml")
	cfg.DemoScenario = "demo"
	server := httptest.NewServer(api.NewServer(cfg, db, time.Now))
	defer server.Close()
	code, _, raw := accountRequest(t, "POST", server.URL+"/v1/accounts", map[string]any{"id": "assistant", "provider": "muse", "muse_beta": true})
	if code != 409 || !strings.Contains(raw, "demo mode") {
		t.Fatalf("demo account link returned HTTP %d", code)
	}
}

// Opt-in only. Spends allowance and leaves one real Muse side chat.
func TestMuseLiveScheduledJob(t *testing.T) {
	if os.Getenv("REDLINE_MUSE_LIVE") != "submit-one" {
		t.Skip("requires signed-in muse-cli and sends a real message")
	}
	const local = "http://127.0.0.1:1"
	_, db, path := accountsServer(t, local)
	base := testConfig(local)
	base.ConfigPath = filepath.Join(filepath.Dir(path), "redline.yaml")
	setup := httptest.NewServer(api.NewServer(base, db, time.Now))
	defer setup.Close()
	post := func(url string, body any, want int) string {
		t.Helper()
		code, _, raw := accountRequest(t, "POST", url, body)
		if code != want {
			t.Fatalf("%s HTTP %d %.500s", url, code, raw)
		}
		return raw
	}
	post(setup.URL+"/v1/accounts", map[string]any{"id": "assistant", "provider": "muse", "muse_beta": true}, 201)
	// Exercise live account editing before rebuilding the service from disk.
	code, edited, _ := accountRequest(t, "PATCH", setup.URL+"/v1/accounts/assistant", map[string]string{"label": "Personal"})
	if code != 200 || edited.RestartRequired {
		t.Fatalf("live account edit returned HTTP %d, restart required %v", code, edited.RestartRequired)
	}
	saved, err := config.ReadManagedAccounts(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || saved[0].Label != "Personal" || saved[0].MuseIdentity == "" {
		t.Fatal("edited assistant did not persist")
	}
	base.Providers = nil
	base.RunArtifactsDir = t.TempDir()
	base.Scheduler = config.Scheduler{Enabled: true, PollInterval: "1h"}
	base.Policies["standard"] = config.Policy{PaceThresholds: []config.PaceThreshold{{TimeRemaining: "168h", MinWeeklyRemaining: 0.05}}}
	cfg, err := base.WithManagedAccounts(saved)
	if err != nil {
		t.Fatal(err)
	}
	service := api.NewServer(cfg, db, time.Now)
	server := httptest.NewServer(service)
	defer server.Close()
	post(server.URL+"/v1/profiles", domain.ExecutionProfile{ID: "personal", ProviderAccountID: "assistant", HarnessType: "muse", Model: "default", WorkspaceProvider: "existing-directory", Repository: t.TempDir()}, 201)
	post(server.URL+"/v1/tasks", map[string]any{"id": "smoke", "name": "Redline Muse smoke", "priority": 50, "execution_profile_id": "personal", "type": "one_off", "prompt": "Compute 143 times 37 mentally. Reply with only the number and the requested completion marker. Do not use tools, save anything, or take external actions."}, 201)
	raw := post(server.URL+"/v1/scheduler/evaluate", map[string]string{"provider_account_id": "assistant"}, 200)
	var preview schedulerResponseForTest
	if err := json.Unmarshal([]byte(raw), &preview); err != nil || preview.SelectedTask == nil || preview.SelectedTask.ID != "smoke" {
		t.Fatalf("expected a scheduled task: %.1600s", raw)
	}
	t.Log("scheduler selected the test job", preview.Result.Reason)
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Minute)
	defer func() { cancel(); service.Wait() }()
	service.StartScheduler(ctx)
	start := time.Now()
	for ctx.Err() == nil {
		runs, err := db.ListRuns(ctx, 2)
		if err != nil || len(runs) > 1 {
			t.Fatalf("expected at most one run, got %d (%v)", len(runs), err)
		}
		if len(runs) == 1 {
			r := runs[0]
			if r.State == domain.RunFailed {
				t.Fatal(r.Error)
			}
			if r.State == domain.RunCompleted {
				if r.External.SessionID == "" || !strings.Contains(strings.ReplaceAll(r.Summary, ",", ""), "5291") {
					t.Fatal("missing side chat ID or expected answer")
				}
				t.Log("Muse side chat returned 5291", r.ID)
				post(server.URL+"/v1/providers/assistant/refresh", nil, 200)
				for _, p := range dashboardProviders(t, server) {
					if p["id"] == "assistant" && p["snapshot"] != nil && p["snapshot_stale"] != true {
						t.Log("weekly balance after run", p["snapshot"].(map[string]any)["weekly"])
						return
					}
				}
				t.Fatal("missing dashboard reading")
			}
		} else if time.Since(start) > time.Minute {
			t.Fatal("automatic scheduler did not start a run")
		}
		time.Sleep(time.Second)
	}
	t.Fatal("Muse run timed out")
}
