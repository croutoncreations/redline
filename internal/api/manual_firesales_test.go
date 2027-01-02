package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
	"github.com/croutoncreations/redline/internal/usage"
)

func TestManualFiresaleExpiryWhilePaused(t *testing.T) {
	s, db, _ := redemptionServer(t, "claude")
	n := &redemptionNotifier{}
	s.notifier = n
	if _, _, err := db.StartManualFiresale(t.Context(), "main", s.now(), s.now().Add(time.Minute), "owner", nil); err != nil {
		t.Fatal(err)
	}
	if err := db.SetProviderPaused(t.Context(), "main", true); err != nil {
		t.Fatal(err)
	}
	now := s.now().Add(2 * time.Minute)
	s.now = func() time.Time { return now }
	if err := s.dispatchAutomatic(t.Context(), "main"); err != nil {
		t.Fatal(err)
	}
	if len(n.events) != 1 || n.events[0].Data["reason"] != "deadline_passed" {
		t.Fatalf("events=%+v", n.events)
	}
}

type manualNoticeObserver func(domain.NotificationEvent) error

func (f manualNoticeObserver) Notify(_ context.Context, e domain.NotificationEvent) error {
	return f(e)
}

func TestManualFiresaleNoticesPersistedOutsideLocks(t *testing.T) {
	s, db, _ := redemptionServer(t, "claude")
	calls := 0
	s.notifier = manualNoticeObserver(func(e domain.NotificationEvent) error {
		calls++
		if !s.manualFiresaleMu.TryLock() {
			t.Fatal("notification delivered under lock")
		}
		s.manualFiresaleMu.Unlock()
		_, err := db.ActiveManualFiresaleFor(t.Context(), "main")
		if (e.Type == domain.EventFiresaleEnded) != errors.Is(err, store.ErrNotFound) {
			t.Fatalf("not persisted: event=%+v err=%v", e, err)
		}
		return errors.New("hook failed")
	})
	// A failing hook is logged; it never turns a committed start or stop into
	// an error the client would retry against changed state.
	if w := manualAction(s, "POST", "/v1/firesales", `{"account":"main","until":"15m"}`, "secret"); w.Code != 201 {
		t.Fatalf("start=%d %s", w.Code, w.Body)
	}
	if w := manualAction(s, "GET", "/v1/firesales", "", "secret"); w.Code != 200 {
		t.Fatalf("list=%d %s", w.Code, w.Body)
	}
	if w := manualAction(s, "POST", "/v1/firesales", `{"account":"main","until":"15m"}`, "secret"); w.Code != 200 {
		t.Fatalf("extend=%d %s", w.Code, w.Body)
	}
	if w := manualAction(s, "DELETE", "/v1/firesales/main", "", "secret"); w.Code != 204 {
		t.Fatalf("stop=%d %s", w.Code, w.Body)
	}
	if _, err := s.reconcileManualFiresalesLocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls=%d", calls)
	}
}

func manualAction(s *Server, method, path, body, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestManualFiresalesAPI(t *testing.T) {
	s, db, snapshot := redemptionServer(t, "claude")
	n := &redemptionNotifier{}
	s.notifier = n
	for _, method := range []string{"GET", "POST", "DELETE"} {
		path := "/v1/firesales"
		if method == "DELETE" {
			path += "/main"
		}
		if w := manualAction(s, method, path, `{}`, ""); w.Code != 401 {
			t.Fatalf("unauth %s=%d", method, w.Code)
		}
	}
	if err := db.CreateDeviceSession(t.Context(), store.DeviceSession{ID: "phone", Name: "My phone", Kind: "mobile", CreatedAt: s.now(), LastUsedAt: s.now()}, deviceTokenHash("phone-token"), s.sessionIssuer()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`null`, 400}, {`{}`, 400}, {`{"account":"missing","until":"15m"}`, 404},
		{`{"account":"main","until":"4m"}`, 400}, {`{"account":"main","until":"169h"}`, 400}, {`{"account":"main","until":"nonsense"}`, 400},
		{`{"account":"main","until":"15m"}`, 201},
		{`{"account":"main","until":"2h"}`, 200},
	} {
		w := manualAction(s, "POST", "/v1/firesales", tc.body, "phone-token")
		if w.Code != tc.status {
			t.Fatalf("body=%s status=%d response=%s", tc.body, w.Code, w.Body.String())
		}
	}
	if len(n.events) != 1 || n.events[0].Data["trigger"] != "manual" || n.events[0].Data["started_by"] != "device:My phone" {
		t.Fatalf("events=%+v", n.events)
	}
	w := manualAction(s, "GET", "/v1/firesales", "", "phone-token")
	var state struct {
		Manual   []store.ManualFiresale `json:"manual"`
		Eligible []struct {
			Account, Label, Provider string
			WeeklyResetsAt           *time.Time `json:"weekly_resets_at"`
			Reason                   *string    `json:"reason_unavailable"`
		} `json:"eligible"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil || w.Code != 200 || len(state.Manual) != 1 || len(state.Eligible) != 1 {
		t.Fatalf("status=%d state=%+v err=%v", w.Code, state, err)
	}
	if state.Eligible[0].Account != "main" || state.Eligible[0].Label != "main" || state.Eligible[0].Provider != "claude" || !state.Eligible[0].WeeklyResetsAt.Equal(snapshot.Weekly.ResetsAt) || state.Eligible[0].Reason != nil {
		t.Fatalf("eligible=%+v", state.Eligible)
	}
	for _, tc := range []struct {
		account string
		status  int
	}{{"missing", 404}, {"main", 204}, {"main", 404}} {
		if w := manualAction(s, "DELETE", "/v1/firesales/"+tc.account, "", "phone-token"); w.Code != tc.status {
			t.Fatalf("stop %s=%d %s", tc.account, w.Code, w.Body.String())
		}
	}
	if len(n.events) != 2 || n.events[1].Data["reason"] != "stopped" {
		t.Fatalf("events=%+v", n.events)
	}
	if w := manualAction(s, "POST", "/v1/firesales", `{"account":"main","until":"weekly_reset"}`, "secret"); w.Code != 201 {
		t.Fatalf("reset start=%d %s", w.Code, w.Body.String())
	}
	sale, _ := db.ActiveManualFiresaleFor(t.Context(), "main")
	if !sale.Deadline.Equal(snapshot.Weekly.ResetsAt) || sale.StartedBy != "owner" {
		t.Fatalf("sale=%+v", sale)
	}
}

func TestResetAnnouncedSampleManualActionRequiresExplicitProvider(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		s, db, _ := redemptionServer(t, "claude")
		s.config.Notifications.Enabled = true
		s.notifier = nil // Build the test service from the enabled configuration.
		body := `{"event":"reset.announced"}`
		if explicit {
			body = `{"event":"reset.announced","provider":"main"}`
		}
		w := manualAction(s, "POST", "/v1/notifications/test", body, "secret")
		var delivery domain.NotificationDelivery
		if err := json.Unmarshal(w.Body.Bytes(), &delivery); err != nil || w.Code != 200 {
			t.Fatalf("test=%d %s err=%v", w.Code, w.Body, err)
		}
		var event domain.NotificationEvent
		if err := json.Unmarshal(delivery.Payload, &event); err != nil {
			t.Fatal(err)
		}
		if explicit {
			if event.Data["manual_account"] != "main" || event.Data["manual_for"] != "15m" || event.Data["kind"] != "PROMISED" {
				t.Fatalf("event=%+v", event)
			}
		} else if event.Data["manual_account"] != "" || event.Data["kind"] != "COMPLETED" {
			t.Fatalf("event=%+v", event)
		}
		if sales, err := db.ActiveManualFiresales(t.Context()); err != nil || len(sales) != 0 {
			t.Fatalf("sample started sale: %+v err=%v", sales, err)
		}
	}
}

func TestManualFiresaleUnavailableReasonsAndConflicts(t *testing.T) {
	for _, tc := range []struct{ name, reason string }{{"missing usage", "weekly usage not reported"}, {"empty", "weekly allowance used up"}, {"paused", "provider paused"}, {"demo", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, snapshot := redemptionServer(t, "claude")
			if tc.name == "missing usage" {
				provider := s.config.Providers["main"]
				provider.Provider = "codex"
				s.config.Providers["main"] = provider
			}
			if tc.name == "empty" {
				snapshot.Weekly.Remaining = 0
				snapshot.ObservedAt = snapshot.ObservedAt.Add(time.Second)
				s.now = func() time.Time { return snapshot.ObservedAt }
				if err := db.SaveSnapshot(t.Context(), snapshot, nil); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "paused" {
				if err := db.SetProviderPaused(t.Context(), "main", true); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "demo" {
				s.redemptionDisabled = true
			}
			w := manualAction(s, "GET", "/v1/firesales", "", "secret")
			if w.Code != 200 {
				t.Fatalf("get=%d %s", w.Code, w.Body)
			}
			if tc.reason != "" && !strings.Contains(w.Body.String(), `"reason_unavailable":"`+tc.reason+`"`) {
				t.Fatalf("reason missing: %s", w.Body)
			}
			if tc.name == "missing usage" && !strings.Contains(w.Body.String(), `"weekly_resets_at":null`) {
				t.Fatal(w.Body)
			}
			w = manualAction(s, "POST", "/v1/firesales", `{"account":"main","until":"15m"}`, "secret")
			want := 201
			if tc.name == "demo" {
				want = 409
			}
			if w.Code != want {
				t.Fatalf("start=%d %s", w.Code, w.Body)
			}
			if tc.name == "missing usage" {
				w = manualAction(s, "POST", "/v1/firesales", `{"account":"main","until":"weekly_reset"}`, "secret")
				if w.Code != 409 {
					t.Fatalf("until-reset=%d %s", w.Code, w.Body)
				}
			}
		})
	}
}

func TestManualFiresaleSchedulerSafety(t *testing.T) {
	s, db, snapshot := redemptionServer(t, "claude")
	provider := s.config.Providers["main"]
	provider.WindowWeeklyCost = .1
	s.config.Providers["main"] = provider
	s.config.ActivePolicy = "standard"
	trigger := .9
	s.config.Policies = map[string]config.Policy{"standard": {PaceGapTrigger: &trigger}}
	if err := db.CreateProfile(t.Context(), domain.ExecutionProfile{ID: "profile", ProviderAccountID: "main", HarnessType: "command", WorkspaceProvider: "existing-directory"}, s.now()); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(t.Context(), domain.Task{ID: "job", Name: "Job", ExecutionProfileID: "profile", Type: domain.OneOff, DispatchTier: domain.DispatchFiresale}, s.now()); err != nil {
		t.Fatal(err)
	}
	if w := manualAction(s, "POST", "/v1/firesales", `{"account":"main","until":"15m"}`, "secret"); w.Code != 201 {
		t.Fatalf("start=%d %s", w.Code, w.Body)
	}
	evaluate := func() schedulerResponse {
		t.Helper()
		w := manualAction(s, "POST", "/v1/scheduler/evaluate", `{"provider_account_id":"main"}`, "secret")
		var result schedulerResponse
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 {
			t.Fatalf("evaluate=%d %s err=%v", w.Code, w.Body, err)
		}
		return result
	}
	if result := evaluate(); result.SelectedTask == nil || result.Result.UnlockedTier != domain.DispatchFiresale {
		t.Fatalf("not unlocked: %+v", result)
	}
	if err := db.SetProviderPaused(t.Context(), "main", true); err != nil {
		t.Fatal(err)
	}
	if result := evaluate(); result.SelectedTask != nil || result.Result.Mode != decision.ModePaused {
		t.Fatalf("pause bypassed: %+v", result)
	}
	if err := db.SetProviderPaused(t.Context(), "main", false); err != nil {
		t.Fatal(err)
	}
	base, err := s.evaluateStoredProvider(t.Context(), "main", snapshot)
	if err != nil {
		t.Fatal(err)
	}
	profile := domain.ExecutionProfile{Model: "opus", BudgetModelGroup: "opus"}
	provider.ModelGroups = map[string]config.ModelGroup{"opus": {}}
	s.config.Providers["main"] = provider
	snapshot.Allowances = []decision.AllowanceWindow{{Key: "model:opus:weekly", SourceLabel: "Opus", Scope: "model", Role: "weekly", Remaining: 0, ResetsAt: snapshot.Weekly.ResetsAt, PeriodDurationSeconds: 604800}}
	if _, ok, reason := s.evaluateCandidateBudget("main", snapshot, base, profile); ok || !strings.Contains(reason, "exhausted") {
		t.Fatalf("budget bypassed: ok=%v reason=%s", ok, reason)
	}
	// Expired sales cannot force decisions, even before a separate monitor tick.
	now := s.now().Add(16 * time.Minute)
	s.now = func() time.Time { return now }
	snapshot.ObservedAt = now
	snapshot.Allowances = nil
	source := staticUsageSource{snapshots: map[string]decision.UsageSnapshot{"main": snapshot}}
	s.usageSources = usage.NewManager(source, source, s.now)
	if result := evaluate(); result.SelectedTask != nil || result.Result.Firesale {
		t.Fatalf("expired forced: %+v", result)
	}
}

func TestManualFiresaleDecisionSafety(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*decision.UsageSnapshot)
		want   decision.Decision
	}{
		{"reported", func(*decision.UsageSnapshot) {}, decision.Admit},
		{"not reported", func(s *decision.UsageSnapshot) { s.Weekly = decision.UsageWindow{} }, decision.Unknown},
		{"empty", func(s *decision.UsageSnapshot) { s.Weekly.Remaining = 0 }, decision.Wait},
		{"stale", func(s *decision.UsageSnapshot) { s.ObservedAt = s.ObservedAt.Add(-24 * time.Hour) }, decision.Unknown},
		{"reserve", func(s *decision.UsageSnapshot) {
			s.Short = &decision.UsageWindow{Remaining: .1, ResetsAt: s.ObservedAt.Add(time.Hour)}
		}, decision.Wait},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, snapshot := redemptionServer(t, "claude")
			provider := s.config.Providers["main"]
			provider.WindowWeeklyCost = .1
			s.config.Providers["main"] = provider
			s.config.ActivePolicy = "standard"
			trigger := .9
			s.config.Policies = map[string]config.Policy{"standard": {PaceGapTrigger: &trigger, RollingReserve: .2}}
			if _, _, err := db.StartManualFiresale(t.Context(), "main", s.now(), s.now().Add(time.Hour), "owner", nil); err != nil {
				t.Fatal(err)
			}
			tc.mutate(&snapshot)
			result, err := s.evaluateStoredProvider(t.Context(), "main", snapshot)
			if err != nil || result.Decision != tc.want {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if tc.want == decision.Admit && (!result.Firesale || result.UnlockedTier != domain.DispatchFiresale || result.FiresaleTrigger != "manual" || !result.EffectiveResetAt.Equal(snapshot.Weekly.ResetsAt)) {
				t.Fatalf("result=%+v", result)
			}
		})
	}
}

func TestManualFiresaleLifecycle(t *testing.T) {
	for _, reason := range []string{"deadline_passed", "completed", "remaining_only", "jitter", "no_baseline"} {
		t.Run(reason, func(t *testing.T) {
			s, db, snapshot := redemptionServer(t, "claude")
			n := &redemptionNotifier{}
			s.notifier = n
			baseline := &snapshot.Weekly.ResetsAt
			if reason == "no_baseline" {
				baseline = nil
			}
			if _, _, err := db.StartManualFiresale(t.Context(), "main", s.now(), s.now().Add(time.Hour), "owner", baseline); err != nil {
				t.Fatal(err)
			}
			now := s.now().Add(time.Minute)
			if reason == "deadline_passed" {
				now = now.Add(time.Hour)
			}
			s.now = func() time.Time { return now }
			snapshot.ObservedAt = now
			snapshot.Weekly.Remaining = .9
			if reason == "completed" || reason == "no_baseline" {
				snapshot.Weekly.ResetsAt = snapshot.Weekly.ResetsAt.Add(time.Hour)
			}
			if reason == "jitter" {
				snapshot.Weekly.ResetsAt = snapshot.Weekly.ResetsAt.Add(59 * time.Minute)
			}
			if err := db.SaveSnapshot(t.Context(), snapshot, nil); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := s.reconcileManualFiresales(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			want := reason == "deadline_passed" || reason == "completed"
			sales, err := db.ActiveManualFiresales(t.Context())
			if err != nil || (len(sales) == 0) != want {
				t.Fatalf("sales=%+v err=%v", sales, err)
			}
			if want {
				if len(n.events) != 1 || n.events[0].Type != domain.EventFiresaleEnded || n.events[0].Data["reason"] != reason || n.events[0].Data["trigger"] != "manual" {
					t.Fatalf("events=%+v", n.events)
				}
			} else if len(n.events) != 0 {
				t.Fatalf("events=%+v", n.events)
			}
		})
	}
}

// A seat that reports no weekly cap is listed as unavailable, and starting a
// firesale on it is refused with 409 unless it opted into session_only.
func TestManualFiresaleWeeklyUnavailableNeedsSessionOnly(t *testing.T) {
	for _, policy := range []string{"", "session_only"} {
		t.Run("policy="+policy, func(t *testing.T) {
			s, db, snapshot := redemptionServer(t, "claude")
			provider := s.config.Providers["main"]
			provider.WeeklyPolicy = policy
			s.config.Providers["main"] = provider
			snapshot.WeeklyUnavailable = true
			snapshot.Weekly = decision.UsageWindow{}
			snapshot.ObservedAt = snapshot.ObservedAt.Add(time.Second)
			snapshot.Short = &decision.UsageWindow{Remaining: .5, ResetsAt: snapshot.ObservedAt.Add(time.Hour)}
			if err := db.SaveSnapshot(t.Context(), snapshot, nil); err != nil {
				t.Fatal(err)
			}
			list := manualAction(s, "GET", "/v1/firesales", "", "secret")
			if list.Code != 200 {
				t.Fatalf("get=%d %s", list.Code, list.Body)
			}
			listed := strings.Contains(list.Body.String(), `"reason_unavailable":"weekly usage not reported"`)
			start := manualAction(s, "POST", "/v1/firesales", `{"account":"main","until":"15m"}`, "secret")
			if policy == "" {
				if !listed || start.Code != 409 {
					t.Fatalf("listed=%v start=%d %s", listed, start.Code, start.Body)
				}
				return
			}
			if listed || start.Code != 201 {
				t.Fatalf("listed=%v start=%d %s", listed, start.Code, start.Body)
			}
		})
	}
}

// The last snapshot can predate the weekly reset it names: the usage poll has
// not run since the window turned over. Reading the new window after the start
// is not a reset during the firesale, so it must not end it.
func TestManualFiresaleSurvivesResetThatPredatesIt(t *testing.T) {
	s, db, snapshot := redemptionServer(t, "claude")
	n := &redemptionNotifier{}
	s.notifier = n
	start := snapshot.Weekly.ResetsAt.Add(time.Minute)
	s.now = func() time.Time { return start }
	if w := manualAction(s, "POST", "/v1/firesales", `{"account":"main","until":"2h"}`, "secret"); w.Code != 201 {
		t.Fatalf("start=%d %s", w.Code, w.Body)
	}

	now := start.Add(time.Minute)
	s.now = func() time.Time { return now }
	snapshot.ObservedAt = now
	snapshot.Weekly = decision.UsageWindow{Remaining: 1, ResetsAt: snapshot.Weekly.ResetsAt.Add(7 * 24 * time.Hour)}
	if err := db.SaveSnapshot(t.Context(), snapshot, nil); err != nil {
		t.Fatal(err)
	}
	active, err := s.manualFiresaleActive(t.Context(), "main")
	if err != nil {
		t.Fatal(err)
	}
	if !active {
		t.Fatalf("firesale ended by a reset from before it started: events=%+v", n.events)
	}
}

// Manual notices are titled with the account label, so the window period
// must come from the provider kind: a labeled Cursor account is monthly.
func TestManualFiresaleNoticeNamesCursorsMonthlyWindowByKind(t *testing.T) {
	for kind, want := range map[string]string{"cursor": "the monthly window reset", "claude": "the weekly window reset"} {
		s, _, _ := redemptionServer(t, kind)
		p := s.config.Providers["main"]
		p.Label = map[string]string{"cursor": "Work", "claude": "Cursor"}[kind]
		s.config.Providers["main"] = p
		n := &redemptionNotifier{}
		s.notifier = n
		notice := s.newManualFiresaleNotice(store.ManualFiresale{ProviderAccountID: "main", Deadline: s.now()}, "completed")
		if err := s.deliverManualFiresaleNotices(t.Context(), []manualFiresaleNotice{notice}); err != nil {
			t.Fatal(err)
		}
		if len(n.events) != 1 || !strings.Contains(n.events[0].Message, want) || !strings.HasPrefix(n.events[0].Title, p.Label+" ") {
			t.Errorf("%s: events=%+v, want %q", kind, n.events, want)
		}
	}
}

// The kind is captured with the claim: an account disabled before delivery
// keeps its period even when its ID names another provider.
func TestManualFiresaleNoticeKeepsKindClaimedBeforeAccountRemoval(t *testing.T) {
	s, _, _ := redemptionServer(t, "claude")
	s.config.Providers["cursor"] = s.config.Providers["main"]
	n := &redemptionNotifier{}
	s.notifier = n
	notice := s.newManualFiresaleNotice(store.ManualFiresale{ProviderAccountID: "cursor", Deadline: s.now()}, "completed")
	delete(s.config.Providers, "cursor")
	if err := s.deliverManualFiresaleNotices(t.Context(), []manualFiresaleNotice{notice}); err != nil {
		t.Fatal(err)
	}
	if len(n.events) != 1 || !strings.Contains(n.events[0].Message, "the weekly window reset") {
		t.Errorf("events=%+v, want the weekly window reset", n.events)
	}
}

// An account disabled mid-reconciliation keeps the kind detected with it.
func TestManualFiresaleReconcileKeepsKindDetectedBeforeDisable(t *testing.T) {
	s, db, snapshot := redemptionServer(t, "claude")
	s.config.Providers["cursor"] = s.config.Providers["main"]
	n := &redemptionNotifier{}
	s.notifier, snapshot.Account = n, "cursor"
	if _, _, err := db.StartManualFiresale(t.Context(), "cursor", s.now(), s.now().Add(time.Hour), "owner", &snapshot.Weekly.ResetsAt); err != nil {
		t.Fatal(err)
	}
	now, calls := s.now().Add(time.Minute), 0
	snapshot.ObservedAt, snapshot.Weekly.ResetsAt = now, snapshot.Weekly.ResetsAt.Add(time.Hour)
	if err := db.SaveSnapshot(t.Context(), snapshot, nil); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { // disable "cursor" after the configuration is read
		if calls++; calls > 1 {
			s.live.Store(&config.Config{Providers: map[string]config.Provider{"main": s.config.Providers["main"]}})
		}
		return now
	}
	if err := s.reconcileManualFiresales(t.Context()); err != nil || len(n.events) != 1 || !strings.Contains(n.events[0].Message, "the weekly window reset") {
		t.Errorf("err=%v events=%+v, want the weekly window reset", err, n.events)
	}
}

// A phone may not see some accounts' readings. A sale that runs until the
// weekly reset would hand it that reset time as the deadline, so the phone has
// to name a duration instead; the computer still can use the reset.
func TestManualFiresaleUntilWeeklyResetNeedsAReadingThePhoneMaySee(t *testing.T) {
	for name, tc := range map[string]struct {
		provider  string
		appServer bool
		withheld  bool
	}{
		"claude":                 {provider: "claude", withheld: true},
		"codex legacy collector": {provider: "codex", withheld: true},
		"codex app server":       {provider: "codex", appServer: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, db, snapshot := redemptionServer(t, tc.provider)
			if tc.appServer {
				provider := s.config.Providers["main"]
				provider.CodexAppServer = true
				s.config.Providers["main"] = provider
				snapshot.CodexAppServer = true
				snapshot.ObservedAt = snapshot.ObservedAt.Add(time.Second)
				if err := db.SaveSnapshot(t.Context(), snapshot, nil); err != nil {
					t.Fatal(err)
				}
			}
			start := func(path, until string, want int) string {
				t.Helper()
				w := manualAction(s, "POST", path, `{"account":"main","until":"`+until+`"}`, "secret")
				if w.Code != want {
					t.Fatalf("%s until %s: %d %s", path, until, w.Code, w.Body.String())
				}
				return w.Body.String()
			}
			deadline := func(want time.Time) {
				t.Helper()
				sale, err := db.ActiveManualFiresaleFor(t.Context(), "main")
				if err != nil || !sale.Deadline.Equal(want) {
					t.Fatalf("sale=%+v err=%v, want deadline %s", sale, err, want)
				}
			}
			reset := snapshot.Weekly.ResetsAt

			if !tc.withheld {
				start("/v1/android/firesales", "weekly_reset", http.StatusCreated)
				deadline(reset)
				return
			}
			if body := start("/v1/android/firesales", "weekly_reset", http.StatusConflict); !strings.Contains(body, "choose a duration on mobile") {
				t.Fatalf("refusal: %s", body)
			}
			if _, err := db.ActiveManualFiresaleFor(t.Context(), "main"); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("refused request started a sale: %v", err)
			}
			start("/v1/android/firesales", "15m", http.StatusCreated)
			// Nor may the phone stretch a running sale out to the reset.
			start("/v1/android/firesales", "weekly_reset", http.StatusConflict)
			deadline(s.now().Add(15 * time.Minute))
			start("/v1/firesales", "weekly_reset", http.StatusOK)
			deadline(reset)
		})
	}
}
