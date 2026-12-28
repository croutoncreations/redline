package api

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/discovery"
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

// Only accounts on the default login make that login ambiguous, so adding one
// that reads another card must not stop automatic resets on the first.
func TestAddingACardAccountKeepsAutomaticResets(t *testing.T) {
	for _, provider := range []string{"claude", "codex"} {
		main := config.Provider{Provider: provider, UsageSource: "native", BankedResets: config.BankedResets{OnExpiry: "redeem"}}
		s, _, _ := redemptionServer(t, provider)
		s.config.UsageMonitor.Enabled = true
		next := s.cfg()
		next.Providers = map[string]config.Provider{"main": main,
			"work": {Provider: provider, UsageSource: "openusage", OpenUsageCard: provider + "@ab12cd34"}}
		if err := s.applyAccounts(next, nil); err != nil {
			t.Fatal(err)
		}
		if !s.automaticRedemptionEnabled(main) {
			t.Errorf("%s: a card account stopped automatic resets: %s", provider, s.automaticRedemptionUnavailable(main))
		}
		next.Providers = map[string]config.Provider{"main": main, "twin": {Provider: provider, UsageSource: "native"}}
		if err := s.applyAccounts(next, nil); err != nil {
			t.Fatal(err)
		}
		if s.automaticRedemptionEnabled(main) {
			t.Errorf("%s: two accounts on one login may spend its resets", provider)
		}
	}
}

// A reset chosen for one login, with that account's permission, must not be
// sent after the ID moves to another login or the permission is withdrawn.
// Other edits must not hold it up.
func TestAutomaticResetUsesTheLoginAndPermissionThatChoseIt(t *testing.T) {
	for name, tc := range map[string]struct {
		edit  func(*config.Provider)
		spent bool
	}{
		"other login":       {func(p *config.Provider) { p.ClaudeConfigDir = "/profiles/other" }, false},
		"permission off":    {func(p *config.Provider) { p.BankedResets.OnExpiry = "off" }, false},
		"unrelated setting": {func(p *config.Provider) { p.MaxConcurrentRuns = 3 }, true},
	} {
		for _, when := range []string{"before", "during"} {
			t.Run(name+" "+when, func(t *testing.T) {
				s, _, _ := liveServer(t)
				was := s.cfg().Providers["main"]
				change := func() {
					next := s.cfg()
					next.Providers = maps.Clone(next.Providers)
					edited := was
					tc.edit(&edited)
					next.Providers["main"] = edited
					if err := s.applyAccounts(next, nil); err != nil {
						t.Error(err)
					}
				}
				spent := false
				s.redeemer = testRedeemer{
					prepare: func() nativeusage.RedeemRequest {
						if when == "during" {
							change()
						}
						return nativeusage.RedeemRequest{ResetID: "reset", RequestID: "request"}
					},
					redeem: func(nativeusage.RedeemRequest) (nativeusage.RedeemResult, error) {
						spent = true
						return nativeusage.RedeemResult{Outcome: "redeemed"}, nil
					},
				}
				if when == "before" {
					change()
				}
				_, err := s.redeemBankedResetAs(t.Context(), "main", was, "automatic", false, "reset", "")
				if spent != tc.spent || (err == nil) != tc.spent {
					t.Fatalf("spent = %v, err = %v", spent, err)
				}
			})
		}
	}
}

// Turning off automatic resets in Settings, saved as an override, also counts.
func TestSavedOverrideStopsAResetAboutToBeSpent(t *testing.T) {
	s, db, _ := liveServer(t)
	was := s.cfg().Providers["main"]
	if err := db.SaveBankedResetSettings(t.Context(), store.BankedResetSettings{ProviderAccountID: "main",
		Login: config.MeteringIdentity(was), OnExpiry: "off", RedeemLead: "1h", UpdatedAt: s.now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.holdForRedemption(t.Context(), "main", was, "automatic"); err == nil {
		t.Fatal("spent a reset after automatic use was turned off")
	}
	release, err := s.holdForRedemption(t.Context(), "main", was, "manual")
	if err != nil {
		t.Fatalf("a manual reset needs no such permission: %v", err)
	}
	release()
}

func TestRemovingAnAccountSettlesWhatItLeavesBehind(t *testing.T) {
	s, db, _ := liveServer(t)
	if _, _, err := db.StartManualFiresale(t.Context(), "main", s.now(), s.now().Add(time.Hour), "test", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.BeginBankedResetRedemption(t.Context(), store.BankedResetRedemption{ProviderAccountID: "main",
		ResetID: "reset", RequestID: "request", Trigger: "automatic", CreatedAt: s.now()}); err != nil {
		t.Fatal(err)
	}
	if response := send(t, s, http.MethodDelete, "/v1/accounts/main", ""); response.Code != http.StatusConflict {
		t.Fatalf("removed an account with an unresolved reset: %d %s", response.Code, response.Body)
	}
	later := s.now().Add(abandonedRedemption)
	s.now = func() time.Time { return later }
	if response := send(t, s, http.MethodDelete, "/v1/accounts/main", ""); response.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", response.Code, response.Body)
	}
	if _, err := db.PendingBankedResetRedemption(t.Context(), "main"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a new account with this ID would inherit the request: %v", err)
	}
	if _, err := db.ActiveManualFiresaleFor(t.Context(), "main"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the firesale outlived its account: %v", err)
	}
}

// A retry of an unresolved request must never go out with another login, by
// whichever route the login would change. Switching off keeps the login.
func TestUnresolvedResetKeepsTheAccountsLogin(t *testing.T) {
	s, db, path := liveServer(t)
	if _, err := db.BeginBankedResetRedemption(t.Context(), store.BankedResetRedemption{ProviderAccountID: "main",
		ResetID: "reset", RequestID: "request", Trigger: "automatic", CreatedAt: s.now()}); err != nil {
		t.Fatal(err)
	}
	refused := func(step string, response *httptest.ResponseRecorder) {
		t.Helper()
		if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "result isn't known") {
			t.Fatalf("%s = %d %s", step, response.Code, response.Body)
		}
	}
	original, err := config.ReadManagedAccounts(path)
	if err != nil {
		t.Fatal(err)
	}
	card := `{"openusage_card":"claude@ab12cd34","usage_source":"auto"}`
	refused("edit", send(t, s, http.MethodPatch, "/v1/accounts/main", card))
	if saved, err := config.ReadManagedAccounts(path); err != nil || saved[0].OpenUsageCard != "" {
		t.Fatalf("a refused edit was saved: %+v, %v", saved, err)
	}
	if response := send(t, s, http.MethodPatch, "/v1/accounts/main", `{"disabled":true}`); response.Code != http.StatusOK {
		t.Fatalf("switch off = %d %s", response.Code, response.Body)
	}
	refused("edit while off", send(t, s, http.MethodPatch, "/v1/accounts/main", card))
	if response := send(t, s, http.MethodPatch, "/v1/accounts/main", `{"disabled":false}`); response.Code != http.StatusOK {
		t.Fatalf("switch on = %d %s", response.Code, response.Body)
	}
	moved := slices.Clone(original)
	moved[0].ClaudeConfigDir = "/profiles/other"
	for step, accounts := range map[string][]config.ManagedAccount{"reload with another login": moved, "reload without it": original[1:]} {
		if err := config.WriteManagedAccounts(path, accounts); err != nil {
			t.Fatal(err)
		}
		refused(step, send(t, s, http.MethodPost, "/v1/accounts/reload", ""))
	}
	if got := s.cfg().Providers["main"]; got.ClaudeConfigDir != "" || got.Provider != "claude" {
		t.Fatalf("a refused reload took effect: %+v", got)
	}
}

type notifyFunc func()

func (f notifyFunc) Notify(context.Context, domain.NotificationEvent) error { f(); return nil }

// Starting a firesale runs notification hooks for ones that just ended. An
// account removed during a hook must not be left with a new firesale.
func TestFiresaleDoesNotStartOnAnAccountRemovedMeanwhile(t *testing.T) {
	s, db, _ := liveServer(t)
	if _, _, err := db.StartManualFiresale(t.Context(), "other", s.now().Add(-time.Hour), s.now(), "test", nil); err != nil {
		t.Fatal(err)
	}
	removed := false
	s.notifier = notifyFunc(func() {
		if !removed {
			removed = true
			if response := send(t, s, http.MethodDelete, "/v1/accounts/main", ""); response.Code != http.StatusOK {
				t.Errorf("remove = %d %s", response.Code, response.Body)
			}
		}
	})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/", strings.NewReader(`{"account":"main","until":"24h"}`))
	request.Header.Set("Content-Type", "application/json")
	s.startManualFiresale(recorder, request)
	if !removed || recorder.Code != http.StatusNotFound {
		t.Fatalf("removed=%v, start = %d %s", removed, recorder.Code, recorder.Body)
	}
	if _, err := db.ActiveManualFiresaleFor(t.Context(), "main"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a firesale was left behind: %v", err)
	}
}

type usageFunc func() (decision.UsageSnapshot, error)

func (usageFunc) Name() string { return "test" }
func (f usageFunc) Fetch(context.Context, config.Provider) (decision.UsageSnapshot, []byte, error) {
	snapshot, err := f()
	return snapshot, nil, err
}

// Switching an account off while its usage is read is not a scheduler failure.
func TestDisablingDuringACheckIsNotAnError(t *testing.T) {
	s, _, _ := liveServer(t)
	notifier := &redemptionNotifier{}
	s.notifier = notifier
	source := usageFunc(func() (decision.UsageSnapshot, error) {
		send(t, s, http.MethodPatch, "/v1/accounts/main", `{"disabled":true}`)
		return decision.UsageSnapshot{Provider: "claude", Source: "native", ObservedAt: s.now(),
			Weekly: decision.UsageWindow{Remaining: .5, ResetsAt: s.now().Add(time.Hour)}}, nil
	})
	s.usageSources = usage.NewManager(source, source, s.now)
	response, admitted, err := s.dispatch(t.Context(), schedulerRequest{ProviderAccountID: "main"}, "automatic")
	if err != nil || admitted || response.Result.Decision != decision.Wait || len(notifier.events) != 0 {
		t.Fatalf("result=%+v admitted=%v err=%v events=%v", response.Result, admitted, err, notifier.events)
	}
}

type blockingDiscoverer struct{ started, release chan struct{} }

func (d blockingDiscoverer) Discover(context.Context) discovery.Catalog {
	close(d.started)
	<-d.release
	return discovery.Catalog{}
}

func TestAccountChangeDoesNotWaitForDiscovery(t *testing.T) {
	s, _, _ := liveServer(t)
	d := blockingDiscoverer{make(chan struct{}), make(chan struct{})}
	s.discovery = d
	finished := make(chan struct{})
	go func() { defer close(finished); send(t, s, http.MethodGet, "/v1/profile-options", "") }()
	<-d.started
	changed := make(chan struct{})
	go func() {
		defer close(changed)
		send(t, s, http.MethodPatch, "/v1/accounts/main", `{"label":"New"}`)
	}()
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Error("an account change waited for harness discovery")
	}
	close(d.release)
	<-finished
	<-changed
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

// A file reload and an unrelated API edit both apply the entire saved list.
// They must respect the same profile guard as DELETE.
func TestAccountReloadProtectsReferencedAccounts(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			s, db, path := liveServer(t)
			profile := domain.ExecutionProfile{ID: "retain-me", ProviderAccountID: "main", HarnessType: "claude-code", Model: "haiku", WorkspaceProvider: "devx", Repository: "/repo"}
			if err := db.CreateProfile(t.Context(), profile, s.now()); err != nil {
				t.Fatal(err)
			}
			if err := config.WriteManagedAccounts(path, []config.ManagedAccount{{ID: "other", Provider: "codex", UsageSource: "native"}}); err != nil {
				t.Fatal(err)
			}
			target, body := "/v1/accounts/reload", ""
			if method == http.MethodPatch {
				target, body = "/v1/accounts/other", `{"label":"Changed"}`
			}
			response := send(t, s, method, target, body)
			if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "retain-me") {
				t.Fatalf("expected profile conflict, got %d %s", response.Code, response.Body)
			}
			if len(s.cfg().Providers) != 2 || s.cfg().Providers["other"].Label != "" {
				t.Fatal("applied part of a rejected change")
			}
			saved, err := config.ReadManagedAccounts(path)
			if err != nil || len(saved) != 1 || saved[0].Label != "" {
				t.Fatalf("wrote a rejected change: %v", err)
			}
		})
	}
}

// Changes made through the API apply at once, but a hand edit of the accounts
// file waits for a restart: the account keeps running until then. A profile
// must not be bound to it in the meantime, or its jobs are stranded when the
// account goes away.
func TestProfilesCannotTargetAnAccountLeavingAtTheNextRestart(t *testing.T) {
	kept := config.ManagedAccount{ID: "other", Provider: "codex", UsageSource: "native"}
	rewrite := func(accounts ...config.ManagedAccount) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			t.Helper()
			if err := config.WriteManagedAccounts(path, accounts); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, test := range []struct {
		name   string
		edit   func(*testing.T, string)
		reason string
	}{
		{"switched off", rewrite(config.ManagedAccount{ID: "main", Provider: "claude", UsageSource: "native", Disabled: true}, kept), "has been switched off"},
		{"removed", rewrite(kept), "has been removed"},
		{"unreadable", func(t *testing.T, path string) {
			t.Helper()
			if err := os.WriteFile(path, []byte("accounts: ["), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "the accounts file cannot be read"},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, db, path := liveServer(t)
			create := func(id, account string) *httptest.ResponseRecorder {
				body, err := json.Marshal(domain.ExecutionProfile{
					ID: id, ProviderAccountID: account, HarnessType: "codex-cli", Model: "model",
					WorkspaceProvider: "devx", Repository: "/tmp/repo", BaseBranch: "main", CleanupPolicy: "retain",
				})
				if err != nil {
					t.Fatal(err)
				}
				return send(t, s, http.MethodPost, "/v1/profiles", string(body))
			}
			if response := create("elsewhere", "other"); response.Code != http.StatusCreated {
				t.Fatalf("create on the other account = %d %s", response.Code, response.Body)
			}

			test.edit(t, path)

			refused := func(step string, response *httptest.ResponseRecorder) {
				t.Helper()
				if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "account_conflict") || !strings.Contains(response.Body.String(), test.reason) {
					t.Fatalf("%s = %d %s, want a conflict saying %q", step, response.Code, response.Body, test.reason)
				}
			}
			refused("create", create("stranded", "main"))
			if _, err := db.GetProfile(t.Context(), "stranded"); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("refused profile was saved: %v", err)
			}
			refused("move", send(t, s, http.MethodPatch, "/v1/profiles/elsewhere", `{"provider_account_id":"main"}`))
			if profile, err := db.GetProfile(t.Context(), "elsewhere"); err != nil || profile.ProviderAccountID != "other" {
				t.Fatalf("refused move changed the profile: %+v %v", profile, err)
			}
		})
	}
}

func TestPendingResetPinsCodexTransport(t *testing.T) {
	s, db, _ := liveServer(t)
	was := config.Provider{Provider: "codex", UsageSource: "native"}
	before := s.cfg()
	before.Providers = map[string]config.Provider{"main": was}
	s.live.Store(&before)
	if _, err := db.BeginBankedResetRedemption(t.Context(), store.BankedResetRedemption{ProviderAccountID: "main", ResetID: "credit", RequestID: "pending", Trigger: "automatic", CreatedAt: s.now()}); err != nil {
		t.Fatal(err)
	}
	next := before
	changed := was
	changed.CodexAppServer = true
	next.Providers = map[string]config.Provider{"main": changed}
	if err := s.applyAccounts(next, nil); err == nil || !strings.Contains(err.Error(), "result isn't known") {
		t.Fatalf("allowed pending transport change: %v", err)
	}
	if release, err := s.holdForRedemption(t.Context(), "main", changed, "manual"); err == nil {
		release()
		t.Fatal("spent with changed transport")
	}
}
