package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/nativeusage"
	"github.com/croutoncreations/redline/internal/store"
	"github.com/croutoncreations/redline/internal/usage"
)

// liveServer is redemptionServer with "main" managed, beside a second account
// so that main can be switched off.
func liveServer(t *testing.T) (*Server, *store.DB, string) {
	t.Helper()
	s, db, _ := redemptionServer(t, "claude")
	directory := t.TempDir()
	accounts := []config.ManagedAccount{
		{ID: "main", Provider: "claude", UsageSource: "native", BankedResets: config.BankedResets{OnExpiry: "redeem", RedeemLead: "2h"}},
		{ID: "other", Provider: "codex", UsageSource: "native"},
	}
	base := s.config
	base.APIToken = ""
	base.Database, base.ConfigPath = filepath.Join(directory, "redline.db"), filepath.Join(directory, "redline.yaml")
	base.ActivePolicy = "standard"
	base.Policies = map[string]config.Policy{"standard": {TriggerMargin: .02, RollingReserve: .25}}
	base.UsageMonitor.Enabled = true
	base.Providers = nil
	cfg, err := base.WithManagedAccounts(accounts)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.WriteManagedAccounts(cfg.AccountsFilePath(), accounts); err != nil {
		t.Fatal(err)
	}
	live := NewServerWithDependencies(cfg, db, s.now, nil, nil)
	live.usageSources = s.usageSources
	return live, db, cfg.AccountsFilePath()
}

func send(t *testing.T, s *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	s.ServeHTTP(recorder, request)
	return recorder
}

func TestAccountChangesApplyWithoutRestart(t *testing.T) {
	s, _, _ := liveServer(t)
	expect := func(step string, response *httptest.ResponseRecorder, code int, ids ...string) {
		t.Helper()
		if response.Code != code || strings.Contains(response.Body.String(), `"pending"`) || strings.Contains(response.Body.String(), `"restart_required":true`) {
			t.Fatalf("%s = %d %s", step, response.Code, response.Body)
		}
		var running []string
		for id := range s.cfg().Providers {
			running = append(running, id)
		}
		slices.Sort(running)
		if !slices.Equal(running, ids) {
			t.Fatalf("%s: running %v, want %v", step, running, ids)
		}
		for _, id := range []string{"main", "other", "extra"} {
			if got, want := s.primer.Kind(id) != "", slices.Contains(ids, id); got != want {
				t.Fatalf("%s: primer knows %s = %v", step, id, got)
			}
		}
	}
	expect("add", send(t, s, http.MethodPost, "/v1/accounts", `{"id":"extra","provider":"claude","openusage_card":"claude@ab12cd34","usage_source":"openusage"}`),
		http.StatusCreated, "extra", "main", "other")
	expect("rename", send(t, s, http.MethodPatch, "/v1/accounts/main", `{"label":"Personal"}`), http.StatusOK, "extra", "main", "other")
	if body := send(t, s, http.MethodGet, "/v1/dashboard", "").Body.String(); !strings.Contains(body, `"label":"Personal"`) {
		t.Fatalf("the dashboard shows the old name: %s", body)
	}
	if got := s.cfg().Providers["main"].BankedResets; got.OnExpiry != "redeem" || got.RedeemLead != "2h" {
		t.Fatalf("a rename changed the reset settings: %+v", got)
	}
	expect("disable", send(t, s, http.MethodPatch, "/v1/accounts/main", `{"disabled":true}`), http.StatusOK, "extra", "other")
	expect("enable", send(t, s, http.MethodPatch, "/v1/accounts/main", `{"disabled":false}`), http.StatusOK, "extra", "main", "other")
	expect("remove", send(t, s, http.MethodDelete, "/v1/accounts/extra", ""), http.StatusOK, "main", "other")
}

// Switching an account off after a reset was chosen, but before the request is
// recorded, must stop it being spent.
func TestDisablingStopsAResetAboutToBeSpent(t *testing.T) {
	s, db, _ := liveServer(t)
	s.redeemer = testRedeemer{
		prepare: func() nativeusage.RedeemRequest {
			if response := send(t, s, http.MethodPatch, "/v1/accounts/main", `{"disabled":true}`); response.Code != http.StatusOK {
				t.Errorf("disable = %d %s", response.Code, response.Body)
			}
			return nativeusage.RedeemRequest{ResetID: "reset", RequestID: "request"}
		},
		redeem: func(nativeusage.RedeemRequest) (nativeusage.RedeemResult, error) {
			t.Error("spent a reset on an account that is off")
			return nativeusage.RedeemResult{}, nil
		},
	}
	if _, err := s.redeemBankedResetExpected(t.Context(), "main", "automatic", false, "reset"); err == nil {
		t.Fatal("redemption reported success")
	}
	if pending, err := db.PendingBankedResetRedemption(t.Context(), "main"); err == nil {
		t.Fatalf("left a pending redemption: %+v", pending)
	}
}

// A reset already being sent finishes, a change made meanwhile doesn't wait
// for the provider, and a rename never gets in the way.
func TestAccountChangeDoesNotInterruptARedemptionBeingSent(t *testing.T) {
	for _, change := range []string{`{"disabled":true}`, `{"label":"New"}`} {
		s, _, _ := liveServer(t)
		sent := 0
		s.redeemer = testRedeemer{
			prepare: func() nativeusage.RedeemRequest {
				if strings.Contains(change, "label") {
					send(t, s, http.MethodPatch, "/v1/accounts/main", change)
				}
				return nativeusage.RedeemRequest{ResetID: "reset", RequestID: "request"}
			},
			redeem: func(nativeusage.RedeemRequest) (nativeusage.RedeemResult, error) {
				sent++
				if response := send(t, s, http.MethodPatch, "/v1/accounts/main", change); response.Code != http.StatusOK {
					t.Errorf("change = %d %s", response.Code, response.Body)
				}
				return nativeusage.RedeemResult{Outcome: "redeemed"}, nil
			},
		}
		result, err := s.redeemBankedResetExpected(t.Context(), "main", "automatic", false, "reset")
		if err != nil || result.Outcome != "redeemed" || sent != 1 {
			t.Fatalf("%s: %+v, %v, sent %d", change, result, err, sent)
		}
	}
}

func TestHoldAccountRefusesAChangedAccount(t *testing.T) {
	s, _, _ := liveServer(t)
	was := s.cfg().Providers["main"]
	release, err := s.holdAccount("main", was)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		send(t, s, http.MethodPatch, "/v1/accounts/main", `{"disabled":true}`)
	}()
	select {
	case <-done:
		t.Fatal("the account changed while it was held")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	<-done
	if _, err := s.holdAccount("main", was); err == nil {
		t.Fatal("held an account that is off")
	}
	if _, _, err := s.fetchAndStore(t.Context(), "main"); err == nil {
		t.Fatal("read usage for an account that is off")
	}
	if err := s.dispatchAutomatic(t.Context(), "main"); err != nil {
		t.Fatalf("a cycle that began before the change reported %v", err)
	}
}

func TestReloadAccounts(t *testing.T) {
	s, _, path := liveServer(t)
	saved, err := config.ReadManagedAccounts(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.WriteManagedAccounts(path, append(saved, config.ManagedAccount{ID: "added", Provider: "claude", ClaudeConfigDir: "/profiles/a", UsageSource: "native"})); err != nil {
		t.Fatal(err)
	}
	if response := send(t, s, http.MethodPost, "/v1/accounts/reload", ""); response.Code != http.StatusOK || strings.Contains(response.Body.String(), `"pending"`) {
		t.Fatalf("reload = %d %s", response.Code, response.Body)
	}
	if _, ok := s.cfg().Providers["added"]; !ok {
		t.Fatal("the added account is not running")
	}
	// A file that would not load leaves the current accounts running.
	if err := config.WriteManagedAccounts(path, append(saved, config.ManagedAccount{ID: "twin", Provider: "claude"})); err != nil {
		t.Fatal(err)
	}
	if response := send(t, s, http.MethodPost, "/v1/accounts/reload", ""); response.Code != http.StatusConflict {
		t.Fatalf("reload = %d %s", response.Code, response.Body)
	}
	if len(s.cfg().Providers) != 3 {
		t.Fatalf("running %v", s.cfg().Providers)
	}
}

// Run with -race: account changes against everything that reads the list.
func TestAccountChangesWhileTheServiceIsBusy(t *testing.T) {
	s, _, _ := liveServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	s.StartScheduler(ctx)
	var readers sync.WaitGroup
	for _, read := range []func(){
		func() { s.usageMonitor.RunCycle(ctx, s.now()) },
		func() { s.primer.Tick(ctx) },
		func() { _ = s.dispatchAutomatic(ctx, "main") },
		func() {
			if _, err := s.dashboardData(ctx); err != nil && ctx.Err() == nil {
				t.Errorf("dashboard: %v", err)
			}
		},
	} {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for ctx.Err() == nil {
				read()
			}
		}()
	}
	for range 20 {
		for _, body := range []string{`{"disabled":true}`, `{"disabled":false,"label":"Busy"}`} {
			if response := send(t, s, http.MethodPatch, "/v1/accounts/main", body); response.Code != http.StatusOK {
				t.Errorf("change = %d %s", response.Code, response.Body)
			}
		}
	}
	cancel()
	readers.Wait()
	s.Wait()
}

type revisionFunc func()

func (f revisionFunc) Resolve(context.Context, domain.ExecutionProfile) (string, error) {
	f()
	return "revision", nil
}

type countingExecutor struct{ runs *atomic.Int32 }

func (e countingExecutor) Execute(context.Context, domain.Run, domain.Task, domain.ExecutionProfile) error {
	e.runs.Add(1)
	return nil
}

// Switching an account off after a job was chosen, but before it is admitted,
// must stop it starting. The same job starts when nothing changes.
func TestDisablingStopsAJobAboutToStart(t *testing.T) {
	for _, disable := range []bool{false, true} {
		s, db, _ := liveServer(t)
		// Plenty left and a reset soon, so the policy admits work.
		snapshot := decision.UsageSnapshot{Account: "main", Provider: "claude", Source: "native", ObservedAt: s.now(),
			Short:  &decision.UsageWindow{Remaining: 1, ResetsAt: s.now().Add(4 * time.Hour)},
			Weekly: decision.UsageWindow{Remaining: .9, ResetsAt: s.now().Add(12 * time.Hour)}}
		source := staticUsageSource{snapshots: map[string]decision.UsageSnapshot{"main": snapshot}}
		s.usageSources = usage.NewManager(source, source, s.now)
		profile := domain.ExecutionProfile{ID: "p", ProviderAccountID: "main", HarnessType: "claude-code", Model: "haiku", WorkspaceProvider: "devx", Repository: "/repo"}
		if err := db.CreateProfile(t.Context(), profile, s.now()); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateTask(t.Context(), domain.Task{ID: "job", Name: "job", Priority: 50, ExecutionProfileID: "p", Type: domain.OneOff}, s.now()); err != nil {
			t.Fatal(err)
		}
		var runs atomic.Int32
		reached := false
		s.executor = countingExecutor{&runs}
		s.revision = revisionFunc(func() {
			reached = true
			if disable {
				if response := send(t, s, http.MethodPatch, "/v1/accounts/main", `{"disabled":true}`); response.Code != http.StatusOK {
					t.Errorf("disable = %d %s", response.Code, response.Body)
				}
			}
		})
		response, admitted, err := s.dispatch(t.Context(), schedulerRequest{ProviderAccountID: "main"}, "automatic")
		s.workers.Wait()
		if !reached || admitted == disable || (runs.Load() == 0) != disable {
			t.Fatalf("disable=%v: reached=%v admitted=%v runs=%d result=%+v err=%v", disable, reached, admitted, runs.Load(), response.Result, err)
		}
		if disable {
			continue
		}
		// The fake executor never finishes the run, so it still counts as active.
		if err := db.DeleteTask(t.Context(), "job"); err == nil {
			t.Fatal("deleted a job that is running")
		}
		if removed := send(t, s, http.MethodDelete, "/v1/accounts/main", ""); removed.Code != http.StatusConflict {
			t.Fatalf("removed an account in use: %d %s", removed.Code, removed.Body)
		}
	}
}
