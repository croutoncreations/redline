package api

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/cursorusage"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/duet"
	"github.com/croutoncreations/redline/internal/nativeusage"
	"github.com/croutoncreations/redline/internal/primer"
	"github.com/croutoncreations/redline/internal/resetsignal"
	"github.com/croutoncreations/redline/internal/scheduler"
	"github.com/croutoncreations/redline/internal/store"
	"github.com/croutoncreations/redline/internal/usage"
)

//go:embed dashboard/*
var dashboardFiles embed.FS

type dashboardResponse struct {
	MacAlerts     bool                     `json:"mac_alerts,omitempty"`
	ResetSignal   *resetsignal.State       `json:"reset_signal,omitempty"`
	ListenAddress string                   `json:"listen_address,omitempty"`
	HostOS        string                   `json:"host_os"`
	ConfigPath    string                   `json:"config_path,omitempty"`
	GeneratedAt   time.Time                `json:"generated_at"`
	ActivePolicy  string                   `json:"active_policy"`
	Policies      map[string]config.Policy `json:"policies"`
	Health        domain.OperationalHealth `json:"health"`
	Scheduler     scheduler.Status         `json:"scheduler"`
	UsageMonitor  scheduler.Status         `json:"usage_monitor"`
	Providers     []dashboardProvider      `json:"providers"`
	Tasks         []dashboardTask          `json:"tasks"`
	Runs          []domain.Run             `json:"runs"`
	Attempts      []domain.DispatchAttempt `json:"attempts"`
	UnreadRuns    int                      `json:"unread_runs"`
	// CursorUsage is display-only. It is not a provider account and never
	// takes part in scheduling.
	CursorUsage *cursorusage.Report `json:"cursor_usage,omitempty"`
	Demo        *dashboardDemo      `json:"demo,omitempty"`
}

type dashboardDemo struct {
	Scenario  string `json:"scenario"`
	Synthetic bool   `json:"synthetic"`
}

type dashboardProvider struct {
	DisplayBalance string  `json:"display_balance,omitempty"`
	WeeklyPolicy   string  `json:"weekly_policy,omitempty"`
	SessionReserve float64 `json:"session_reserve,omitempty"`
	ID             string  `json:"id"`
	Provider       string  `json:"provider"`
	// Label is the owner's name for this account ("Personal", "Client"). It
	// is never an email; clients fall back to the ID when it is empty.
	Label string `json:"label,omitempty"`
	// OpenUsageCard is the OpenUsage card this account reads, when bound
	// to one. It is an opaque ID ("claude@ab12cd34"), not an identity.
	OpenUsageCard string `json:"openusage_card,omitempty"`
	// AntigravityPool is the Antigravity model group the account tracks:
	// gemini, or partner (Claude and GPT models). Empty for other providers.
	AntigravityPool string `json:"antigravity_pool,omitempty"`
	// RunLoginUnknown explains why work never dispatches to this account:
	// its runs would start as another login. Usage is still shown.
	RunLoginUnknown string `json:"run_login_unknown,omitempty"`
	// AccountStatus is one of ok, stale, no_data, signed_out, error. It
	// is derived from the fields below so every client words it the same.
	AccountStatus            string                  `json:"account_status"`
	Paused                   bool                    `json:"paused"`
	Snapshot                 *decision.UsageSnapshot `json:"snapshot,omitempty"`
	SnapshotStale            bool                    `json:"snapshot_stale"`
	Error                    string                  `json:"error,omitempty"`
	UsageSource              usage.Status            `json:"usage_source"`
	Policy                   string                  `json:"policy"`
	PolicySource             string                  `json:"policy_source"`
	DefaultPolicy            string                  `json:"default_policy"`
	MaxConcurrentRuns        int                     `json:"max_concurrent_runs"`
	DefaultMaxConcurrentRuns int                     `json:"default_max_concurrent_runs"`
	ConcurrencySource        string                  `json:"concurrency_source"`
	ActiveRuns               int                     `json:"active_runs"`
	PoolConcurrency          map[string]int          `json:"pool_concurrency,omitempty"`
	ActivePoolClaims         map[string]int          `json:"active_pool_claims,omitempty"`
	LatestDecision           *dashboardDecision      `json:"latest_decision,omitempty"`
	LatestDecisionAt         *time.Time              `json:"latest_decision_at,omitempty"`
	Primer                   *primer.Status          `json:"primer,omitempty"`
	PrimerError              string                  `json:"primer_error,omitempty"`
	// BankedResetSettings says what happens when a banked reset is about to
	// expire. Only on accounts that can hold banked resets.
	BankedResetSettings *bankedResetSettingsStatus `json:"banked_reset_settings,omitempty"`
	// Scheduling is the effective policy's thresholds, in the shape a meter
	// draws them: a floor on the 5-hour bar the scheduler never spends past,
	// and the weekly floors it waits for as the reset nears. The decision
	// alone said "waiting" and not where the line was.
	Scheduling *dashboardScheduling `json:"scheduling,omitempty"`
	// PendingReset is a publicly announced reset of this account's provider
	// with a deadline that has not landed yet. It is tracker evidence, not
	// proof this account will refill; usage telemetry stays the authority.
	PendingReset *dashboardPendingReset `json:"pending_reset,omitempty"`
}

// dashboardPendingReset is the anticipated reset an account card notes.
type dashboardPendingReset struct {
	// Kind is PROMISED or SCHEDULED; predictions and odds never appear here.
	Kind            string    `json:"kind"`
	ExpectedBy      time.Time `json:"expected_by"`
	WindowCertainty string    `json:"window_certainty,omitempty"`
	// Source is the announcing account's handle ("thsottiaux"), when known.
	Source          string   `json:"source,omitempty"`
	Feeds           []string `json:"feeds,omitempty"`
	URL             string   `json:"url,omitempty"`
	AnnouncementKey string   `json:"announcement_key"`
	// Firesale is true while this account runs a firesale for this reset.
	Firesale bool `json:"firesale"`
}

// pendingResetFor returns the timed, not-yet-landed announcement that applies
// to a provider account, or nil.
func pendingResetFor(state *resetsignal.State, id string, provider config.Provider, now time.Time) *dashboardPendingReset {
	state = state.For(resetSignalProvider(provider))
	if state == nil || !usableFiresaleAnnouncement(state.Announcement, now) || !resetAppliesTo(*state.Announcement, provider) {
		return nil
	}
	a := state.Announcement
	pending := &dashboardPendingReset{
		Kind: string(a.Kind), ExpectedBy: a.WindowEnd.UTC(), WindowCertainty: string(a.WindowCertainty),
		Source: a.Account, URL: a.URL, AnnouncementKey: a.Key, Feeds: slices.Clone(a.Feeds),
	}
	pending.Firesale = state.Firesale.Active && state.Firesale.AnnouncementKey == a.Key && slices.Contains(state.Firesale.Providers, id)
	return pending
}

// showStatusLine supplies a display-only reading before the first complete
// sample. It never replaces grant or model data and never enters the store.
func (item *dashboardProvider) showStatusLine(ctx context.Context, p config.Provider, source nativeusage.ClaudeStatusLine) {
	if item.Snapshot != nil || p.ClaudeStatusLineFile == "" {
		return
	}
	reading, _, err := source.Fetch(ctx, p)
	if err != nil {
		return
	}
	reading.Account = item.ID
	reading.SourceStale = true
	item.Snapshot = &reading
	item.SnapshotStale = true
	item.Error = "Claude Code status line only. Waiting for full usage before scheduling."
}

// accountStatus condenses one account's collection state into a word every
// client can render the same way. It never guesses: no snapshot is no_data,
// not ok.
func accountStatus(item dashboardProvider) string {
	switch {
	case item.UsageSource.Reason == usage.ReasonSignedOut:
		return "signed_out"
	case item.Snapshot == nil && item.UsageSource.LastError != "":
		return "error"
	case item.Snapshot == nil:
		return "no_data"
	case item.SnapshotStale:
		return "stale"
	default:
		return "ok"
	}
}

type dashboardScheduling struct {
	// RollingReserve is the reserve in force now, which every client draws as
	// the line Redline stops at: zero while it is released. ReserveReleased
	// says why. The configured value stays in the policy catalog.
	RollingReserve  float64                  `json:"rolling_reserve"`
	ReserveReleased decision.ReserveRelease  `json:"reserve_released,omitempty"`
	TriggerMargin   float64                  `json:"trigger_margin"`
	PaceGapTrigger  *float64                 `json:"pace_gap_trigger,omitempty"`
	PaceThresholds  []dashboardPaceThreshold `json:"pace_thresholds"`
}

// dashboardPaceThreshold carries the duration as seconds: a Go duration string
// would need parsing on two platforms, and a number reads the same everywhere.
type dashboardPaceThreshold struct {
	TimeRemainingSeconds int64   `json:"time_remaining_seconds"`
	MinWeeklyRemaining   float64 `json:"min_weekly_remaining"`
}

type dashboardDecision struct {
	Decision            decision.Decision       `json:"decision"`
	Mode                decision.Mode           `json:"mode"`
	Reason              string                  `json:"reason"`
	Overflow            float64                 `json:"overflow"`
	RollingDispatchable float64                 `json:"rolling_dispatchable"`
	ReserveReleased     decision.ReserveRelease `json:"reserve_released,omitempty"`
	PaceGap             float64                 `json:"pace_gap"`
	UnlockedTier        domain.DispatchTier     `json:"unlocked_tier,omitempty"`
	ProjectedTriggerAt  *time.Time              `json:"projected_trigger_at,omitempty"`
	ProjectionBasis     string                  `json:"projection_basis,omitempty"`
}

// dashboardTask intentionally excludes prompts and harness commands. The dashboard is
// operational telemetry, not a second task-definition API.
type dashboardTask struct {
	ID                  string              `json:"id"`
	Name                string              `json:"name"`
	Priority            int                 `json:"priority"`
	Type                domain.TaskType     `json:"type"`
	State               domain.TaskState    `json:"state"`
	Enabled             bool                `json:"enabled"`
	ExecutionProfileID  string              `json:"execution_profile_id"`
	ProviderAccountID   string              `json:"provider_account_id"`
	HarnessType         string              `json:"harness_type"`
	Model               string              `json:"model,omitempty"`
	WorkspaceProvider   string              `json:"workspace_provider"`
	MinInterval         time.Duration       `json:"min_interval"`
	FiresaleMinInterval time.Duration       `json:"firesale_min_interval"`
	RequireRepoChange   bool                `json:"require_repo_change"`
	DispatchTier        domain.DispatchTier `json:"dispatch_tier"`
	LastStartedAt       *time.Time          `json:"last_started_at,omitempty"`
	LastCompletedAt     *time.Time          `json:"last_completed_at,omitempty"`
	// RetryNotBefore and ResumeRunID describe a task waiting out a usage limit.
	RetryNotBefore *time.Time `json:"retry_not_before,omitempty"`
	ResumeRunID    string     `json:"resume_run_id,omitempty"`
}

// resumeRunForDisplay is the kept run the next run will continue, or empty
// when it will start afresh.
func resumeRunForDisplay(task domain.Task) string {
	if task.ResumeFresh != "" {
		return ""
	}
	return task.ResumeRunID
}

func (s *Server) dashboardPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/m" {
		s.serveDashboardFile(w, "dashboard/mobile.html", "text/html; charset=utf-8")
		return
	}
	s.serveDashboardFile(w, "dashboard/index.html", "text/html; charset=utf-8")
}

func (s *Server) dashboardAsset(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("asset") {
	case "blend.css":
		s.serveDashboardFile(w, "dashboard/blend.css", "text/css; charset=utf-8")
	case "blend.js", "capacity.js":
		s.serveDashboardFile(w, "dashboard/"+r.PathValue("asset"), "text/javascript; charset=utf-8")
	case "dashboard.css":
		s.serveDashboardFile(w, "dashboard/dashboard.css", "text/css; charset=utf-8")
	case "dashboard.js":
		s.serveDashboardFile(w, "dashboard/dashboard.js", "text/javascript; charset=utf-8")
	case "efficiency.css":
		s.serveDashboardFile(w, "dashboard/efficiency.css", "text/css; charset=utf-8")
	case "efficiency.js":
		s.serveDashboardFile(w, "dashboard/efficiency.js", "text/javascript; charset=utf-8")
	case "speedometer.svg":
		s.serveDashboardFile(w, "dashboard/speedometer.svg", "image/svg+xml")
	case "claude.svg":
		s.serveDashboardFile(w, "dashboard/claude.svg", "image/svg+xml")
	case "codex.svg":
		s.serveDashboardFile(w, "dashboard/codex.svg", "image/svg+xml")
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) pairingPage(w http.ResponseWriter, _ *http.Request) {
	s.serveDashboardFile(w, "dashboard/pair.html", "text/html; charset=utf-8")
}

func (s *Server) mobileServiceWorker(w http.ResponseWriter, _ *http.Request) {
	s.serveDashboardFile(w, "dashboard/sw.js", "text/javascript; charset=utf-8")
}

func (s *Server) mobileDashboardAsset(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("asset") {
	case "mobile.css":
		s.serveDashboardFile(w, "dashboard/mobile.css", "text/css; charset=utf-8")
	case "mobile.js":
		s.serveDashboardFile(w, "dashboard/mobile.js", "text/javascript; charset=utf-8")
	case "pair.js":
		s.serveDashboardFile(w, "dashboard/pair.js", "text/javascript; charset=utf-8")
	case "manifest.webmanifest":
		s.serveDashboardFile(w, "dashboard/manifest.webmanifest", "application/manifest+json")
	case "icon-192.png":
		s.serveDashboardFile(w, "dashboard/icon-192.png", "image/png")
	case "icon-512.png":
		s.serveDashboardFile(w, "dashboard/icon-512.png", "image/png")
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) serveDashboardFile(w http.ResponseWriter, name, contentType string) {
	contents, err := dashboardFiles.ReadFile(name)
	if err != nil {
		http.Error(w, "dashboard asset unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(contents)
}

// A phone's dashboard is a usage feed. Other reads (jobs, activity, and
// notifications) go through their own scoped routes. Apply this allowlist
// even to an unqualified dashboard request and to every stream subscription.
func dashboardRequestFields(r *http.Request) (map[string]bool, error) {
	fields, err := parseDashboardFields(r.URL.Query().Get("fields"))
	if err != nil || !mobileScoped(r.Context()) {
		return fields, err
	}
	selected := make(map[string]bool)
	for _, key := range []string{"providers", "cursor_usage", "scheduler", "health", "demo", "host_os"} {
		if fields == nil || fields[key] {
			selected[key] = true
		}
	}
	return selected, nil
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	fields, err := dashboardRequestFields(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	result, err := s.dashboardDataForFields(r.Context(), fields)
	if err != nil {
		writeError(w, err)
		return
	}
	if fields != nil {
		writeJSON(w, http.StatusOK, s.dashboardFieldsFor(r, result, fields))
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// dashboardFields are the selectable top-level members of the read model.
//
// Enumerated rather than derived by reflection so an unknown name is an error
// the caller sees immediately, instead of a silent empty response.
var dashboardFields = map[string]bool{
	"active_policy":  true,
	"policies":       true,
	"health":         true,
	"scheduler":      true,
	"usage_monitor":  true,
	"providers":      true,
	"tasks":          true,
	"runs":           true,
	"attempts":       true,
	"unread_runs":    true,
	"demo":           true,
	"cursor_usage":   true,
	"reset_signal":   true,
	"host_os":        true,
	"mac_alerts":     true,
	"listen_address": true,
	"config_path":    true,
}

// parseDashboardFields reads the fields selector, returning nil when the caller
// did not ask for one.
func parseDashboardFields(raw string) (map[string]bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	selected := make(map[string]bool)
	for _, name := range strings.Split(raw, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if !dashboardFields[name] {
			return nil, fmt.Errorf("unknown dashboard field %q", name)
		}
		selected[name] = true
	}
	if len(selected) == 0 {
		return nil, errors.New("fields must name at least one member")
	}
	return selected, nil
}

// selectDashboardFields returns only the requested members.
//
// The read model carries every run and task, which is the bulk of its weight.
// A phone renders a few kilobytes of it, so letting the caller ask for what it
// needs avoids sending tens of times more data than it will use -- which
// matters on mobile data and matters more through a relay.
//
// generated_at is always included: without it a client cannot tell one snapshot
// from another, so every response would look equally current.
func selectDashboardFields(result dashboardResponse, fields map[string]bool) map[string]any {
	selected := map[string]any{"generated_at": result.GeneratedAt}
	for name := range fields {
		switch name {
		case "active_policy":
			selected[name] = result.ActivePolicy
		case "policies":
			selected[name] = result.Policies
		case "health":
			selected[name] = result.Health
		case "scheduler":
			selected[name] = result.Scheduler
		case "usage_monitor":
			selected[name] = result.UsageMonitor
		case "providers":
			selected[name] = result.Providers
		case "tasks":
			selected[name] = result.Tasks
		case "runs":
			selected[name] = result.Runs
		case "attempts":
			selected[name] = result.Attempts
		case "unread_runs":
			selected[name] = result.UnreadRuns
		case "cursor_usage":
			// Omitted when Cursor usage is off, like the unfiltered response.
			if result.CursorUsage != nil {
				selected[name] = result.CursorUsage
			}
		case "reset_signal":
			// Omitted when reset-signal monitoring is off, like the unfiltered response.
			if result.ResetSignal != nil {
				selected[name] = result.ResetSignal
			}
		case "mac_alerts":
			if result.MacAlerts {
				selected[name] = true
			}
		case "host_os":
			selected[name] = result.HostOS
		case "listen_address":
			if result.ListenAddress != "" {
				selected[name] = result.ListenAddress
			}
		case "config_path":
			if result.ConfigPath != "" {
				selected[name] = result.ConfigPath
			}
		case "demo":
			// Only present in a demo build, and omitted rather than sent as
			// null so the shape matches the unfiltered response.
			if result.Demo != nil {
				selected[name] = result.Demo
			}
		}
	}
	return selected
}

func (s *Server) dashboardEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, problem{Error: "streaming is unavailable"})
		return
	}
	// The stream is where trimming compounds: it re-sends the whole read model
	// every few seconds, so a client that renders only providers should not
	// receive every run each time.
	fields, fieldsErr := dashboardRequestFields(r)
	if fieldsErr != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: fieldsErr.Error()})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	principal := requestPrincipal(r)
	send := func() error {
		// The stream outlives the request-time check: re-validate a device
		// session before every event so revocation or rotation ends it.
		if principal.deviceID != "" && !s.deviceSessionActive(r.Context(), principal.token) {
			return errDeviceRevoked
		}
		result, err := s.dashboardDataForFields(r.Context(), fields)
		if err != nil {
			return err
		}
		var body any = result
		if fields != nil {
			body = s.dashboardFieldsFor(r, result, fields)
		}
		payload, err := json.Marshal(body)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: dashboard\ndata: %s\n\n", payload); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}
	if err := send(); err != nil {
		return
	}
	interval := s.dashboardStreamInterval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if err := send(); err != nil {
				return
			}
		}
	}
}

func (s *Server) buildDashboard(ctx context.Context, fields map[string]bool) (dashboardResponse, error) {
	maxSnapshotAge, err := s.cfg().SnapshotAge()
	if err != nil {
		return dashboardResponse{}, err
	}
	result := dashboardResponse{
		ConfigPath: s.cfg().SourcePath, ListenAddress: s.cfg().ListenAddress, HostOS: runtime.GOOS,
		MacAlerts:   macAlertsAvailable || s.macAlertSettings.demo != nil,
		GeneratedAt: s.now(), ActivePolicy: s.cfg().ActivePolicy,
		Policies:  s.cfg().Policies,
		Scheduler: s.scheduler.Status(), UsageMonitor: s.usageMonitor.Status(),
		Providers: make([]dashboardProvider, 0, len(s.cfg().Providers)),
		Tasks:     make([]dashboardTask, 0), Runs: make([]domain.Run, 0), Attempts: make([]domain.DispatchAttempt, 0),
	}
	scoped := mobileScoped(ctx)
	if scoped {
		// Per-provider scheduler entries can carry private decisions and errors.
		result.Scheduler = scheduler.Status{Enabled: result.Scheduler.Enabled}
	}
	if s.cfg().ResetSignalsEnabled() {
		state := s.ResetSignalState()
		result.ResetSignal = &state
	}
	if s.cfg().DemoScenario != "" {
		result.Demo = &dashboardDemo{Scenario: s.cfg().DemoScenario, Synthetic: true}
		if result.Scheduler.Enabled && result.Scheduler.NextCycleAt == nil {
			interval, _ := s.cfg().SchedulerInterval()
			next := s.now().UTC().Add(interval)
			result.Scheduler.NextCycleAt = &next
		}
	}
	if len(fields) == 1 && fields["demo"] {
		return result, nil
	}
	result.Health, err = s.cachedDashboardHealth(ctx)
	if err != nil {
		return dashboardResponse{}, err
	}

	providers := s.cfg().Providers
	providerIDs := make([]string, 0, len(providers))
	for id := range providers {
		providerIDs = append(providerIDs, id)
	}
	sort.Strings(providerIDs)
	for _, id := range providerIDs {
		configured := providers[id]
		if scoped && desktopOnlyUsage(configured) {
			// Build a new card from the profile's local report only. Never reuse a
			// stored snapshot, collector error, banked reset, or scheduling state.
			if androidScoped(ctx) && strings.EqualFold(configured.Provider, "claude") {
				card := dashboardProvider{ID: id, Provider: configured.Provider, Label: configured.Label, AccountStatus: "no_data", Error: "Enable the Claude Code status line on your computer to see usage."}
				card.Paused, err = s.store.ProviderPaused(ctx, id)
				if err != nil {
					return dashboardResponse{}, err
				}
				if configured.ClaudeStatusLineFile != "" {
					source := nativeusage.ClaudeStatusLine{Now: s.now, MaxAge: maxSnapshotAge}
					if reading, _, e := source.Fetch(ctx, configured); e == nil {
						reading.Account = id
						card.Snapshot = &reading
						card.UsageSource = usage.Status{Active: source.Name()}
						card.Error = ""
						card.AccountStatus = accountStatus(card)
					} else {
						card.Error = "Waiting for a fresh Claude Code status line on your computer."
					}
				}
				result.Providers = append(result.Providers, card)
				continue
			}
			if strings.EqualFold(configured.Provider, "claude") && configured.ClaudeStatusLineFile != "" {
				source := nativeusage.ClaudeStatusLine{Now: s.now, MaxAge: maxSnapshotAge}
				if reading, _, readErr := source.Fetch(ctx, configured); readErr == nil {
					reading.Account = id
					result.Providers = append(result.Providers, dashboardProvider{
						ID: id, Provider: "claude", Label: configured.Label,
						Snapshot: &reading, SnapshotStale: true, AccountStatus: "stale",
						UsageSource: usage.Status{Active: source.Name()},
						Error:       "Claude Code status line only. View only on iPhone.",
					})
				}
			}
			continue
		}
		if configured.IsDuet() && duet.Expired(s.now()) {
			continue
		}
		item := dashboardProvider{ID: id, Provider: configured.Provider, UsageSource: s.usageSources.Status(id),
			Label: configured.Label, OpenUsageCard: configured.OpenUsageCard, RunLoginUnknown: config.RunLoginUnknown(configured),
			WeeklyPolicy: configured.WeeklyPolicy, SessionReserve: configured.EffectiveSessionReserve(),
			AntigravityPool: configured.EffectiveAntigravityPool()}
		selection, selectionErr := s.effectiveProviderPolicy(ctx, id)
		// A removed policy holds only this account. The dashboard stays up,
		// because it is where the override gets changed.
		policyMissing := errors.Is(selectionErr, errPolicyNotConfigured)
		if selectionErr != nil && !policyMissing {
			return dashboardResponse{}, selectionErr
		}
		item.Policy, item.PolicySource = selection.Policy, selection.Source
		if thresholds, thresholdsErr := selection.Definition.DecisionThresholds(); thresholdsErr == nil && !policyMissing {
			scheduling := &dashboardScheduling{
				RollingReserve: selection.Definition.RollingReserve,
				TriggerMargin:  selection.Definition.TriggerMargin,
				PaceGapTrigger: selection.Definition.PaceGapTrigger,
				PaceThresholds: make([]dashboardPaceThreshold, 0, len(thresholds)),
			}
			for _, threshold := range thresholds {
				scheduling.PaceThresholds = append(scheduling.PaceThresholds, dashboardPaceThreshold{
					TimeRemainingSeconds: int64(threshold.TimeRemaining / time.Second),
					MinWeeklyRemaining:   threshold.MinWeeklyRemaining,
				})
			}
			item.Scheduling = scheduling
		}
		item.DefaultPolicy = configured.Policy
		if item.DefaultPolicy == "" {
			item.DefaultPolicy = s.cfg().ActivePolicy
		}
		concurrency, concurrencyErr := s.effectiveProviderConcurrency(ctx, id)
		if concurrencyErr != nil {
			return dashboardResponse{}, concurrencyErr
		}
		item.MaxConcurrentRuns = concurrency.MaxConcurrentRuns
		item.DefaultMaxConcurrentRuns = concurrency.DefaultMaxConcurrentRuns
		item.ConcurrencySource = concurrency.Source
		item.PoolConcurrency = configured.PoolConcurrency
		item.ActiveRuns, err = s.store.ActiveRunCount(ctx, id)
		if err != nil {
			return dashboardResponse{}, err
		}
		if len(configured.PoolConcurrency) > 0 {
			item.ActivePoolClaims = make(map[string]int, len(configured.PoolConcurrency))
			for pool := range configured.PoolConcurrency {
				item.ActivePoolClaims[pool], err = s.store.ActivePoolClaimCount(ctx, id, pool)
				if err != nil {
					return dashboardResponse{}, err
				}
			}
		}
		item.Paused, err = s.store.ProviderPaused(ctx, id)
		if err != nil {
			return dashboardResponse{}, err
		}
		snapshot, _, snapshotErr := s.store.LatestSnapshotFromSource(ctx, id, configured.Provider, item.UsageSource.Active)
		if scoped && snapshotErr != nil && !errors.Is(snapshotErr, store.ErrNotFound) {
			return dashboardResponse{}, snapshotErr
		}
		if scoped && strings.EqualFold(configured.Provider, "codex") && s.cfg().DemoScenario == "" {
			// Never send private collector errors or a previously cached native reading.
			item.UsageSource = usage.Status{Active: item.UsageSource.Active}
			if !mobileReadingAllowed(configured, snapshot) {
				item.Error = "Enable Codex App Server on your computer to see usage."
				if configured.CodexAppServer {
					item.Error = "Waiting for a Codex App Server reading."
				} else if configured.EffectiveUsageSource() == "openusage" || item.UsageSource.Active == "openusage" {
					item.Error = "Waiting for an OpenUsage reading."
				}
				item.AccountStatus = "no_data"
				item.PendingReset = pendingResetFor(result.ResetSignal, id, configured, s.now())
				result.Providers = append(result.Providers, item)
				continue
			}
			if !snapshot.CodexAppServer {
				snapshot.BankedResets = nil
				snapshot.BankedResetDetails = nil
				snapshot.BankedResetsExpireAt = nil
				snapshot.BankedResetsExpiries = nil
			}
		}
		if snapshotErr != nil {
			if errors.Is(snapshotErr, store.ErrNotFound) {
				item.Error = "No usage snapshot has been collected yet."
				item.showStatusLine(ctx, configured, nativeusage.ClaudeStatusLine{Now: s.now, MaxAge: maxSnapshotAge})
			} else {
				item.Error = snapshotErr.Error()
			}
		} else {
			item.Snapshot = &snapshot
			if configured.SessionOnlyApplies(snapshot.WeeklyUnavailable) && item.Scheduling != nil {
				item.Scheduling.RollingReserve = configured.EffectiveSessionReserve()
				item.Scheduling.PaceGapTrigger = nil
				item.Scheduling.PaceThresholds = []dashboardPaceThreshold{}
			}
			age := s.now().Sub(snapshot.ObservedAt)
			// A Cursor account whose CLI and app disagree is not scheduled
			// from the moment that is found, so its last numbers are not
			// current for this account even while they are young.
			if age > maxSnapshotAge || age < 0 || item.UsageSource.Reason == cursorusage.ReasonAccountMismatch {
				item.SnapshotStale = true
				item.Error = staleUsageError(item.UsageSource.LastError)
			} else if snapshot.SourceStale {
				// OpenUsage itself says this card's numbers are old (e.g.
				// updates blocked upstream), however recently we asked.
				item.SnapshotStale = true
				item.Error = "OpenUsage reports this account's usage as out of date."
				if configured.CodexAppServer {
					item.Error = "Codex App Server did not confirm available usage. Check the active workspace and limits."
				}
			}
			// Old numbers release nothing, as in the scheduler.
			if leads, leadsErr := selection.Definition.DecisionReleaseLeads(); leadsErr == nil && item.Scheduling != nil && !item.SnapshotStale {
				reserve := leads.AccountReserve(snapshot, s.now(), item.Scheduling.RollingReserve)
				item.Scheduling.RollingReserve, item.Scheduling.ReserveReleased = reserve.Effective, reserve.Released
			}
		}
		if !scoped && primer.Supported(s.primer.Kind(id)) {
			// The primer is optional; a problem reading it must not blank
			// the whole dashboard.
			if status, primerErr := s.primer.Status(ctx, id); primerErr != nil {
				log.Printf("dashboard: window primer status for %s: %v", id, primerErr)
				item.PrimerError = primerErr.Error()
			} else {
				item.Primer = &status
			}
		}
		if !scoped && supportsBankedResets(configured) {
			settings, settingsErr := s.bankedResetSettingsStatus(ctx, id)
			if settingsErr != nil {
				return dashboardResponse{}, settingsErr
			}
			item.BankedResetSettings = &settings
		}
		attempts, attemptsErr := s.store.ListDispatchAttempts(ctx, id, 8)
		if attemptsErr != nil {
			return dashboardResponse{}, attemptsErr
		}
		result.Attempts = append(result.Attempts, attempts...)
		decisions, decisionsErr := s.store.ListSchedulerDecisions(ctx, id, 1)
		if decisionsErr != nil {
			return dashboardResponse{}, decisionsErr
		}
		if len(decisions) > 0 && !policyMissing {
			var latest decisionResponse
			if unmarshalErr := json.Unmarshal(decisions[0].DecisionJSON, &latest); unmarshalErr == nil {
				item.LatestDecision = &dashboardDecision{
					Decision: latest.Result.Decision, Mode: latest.Result.Mode, Reason: latest.Result.Reason,
					Overflow: latest.Result.Overflow, RollingDispatchable: latest.Result.RollingDispatchable,
					ReserveReleased: latest.Result.ReserveReleased,
					PaceGap:         latest.Result.PaceGap, UnlockedTier: latest.Result.UnlockedTier,
				}
				if !item.SnapshotStale {
					projected, projectionErr := s.projectedTrigger(ctx, id, snapshot, selection)
					if projectionErr == nil {
						item.LatestDecision.ProjectedTriggerAt = projected
						item.LatestDecision.ProjectionBasis = "Assumes weekly usage stays unchanged."
					}
				}
				createdAt := decisions[0].CreatedAt
				item.LatestDecisionAt = &createdAt
			}
		}
		// The hold replaces any recorded decision, and stands where none was
		// recorded: the native apps show latest_decision without reading
		// run_login_unknown. It is not a dated check, so it has no time.
		if item.RunLoginUnknown != "" {
			item.LatestDecision = &dashboardDecision{
				Decision: decision.Wait, Mode: decision.ModeLoginUnknown, Reason: item.RunLoginUnknown,
			}
			item.LatestDecisionAt = nil
		}
		if policyMissing {
			item.Error = fmt.Sprintf("Dispatch held: %v. Choose another dispatch policy.", selectionErr)
		}
		item.PendingReset = pendingResetFor(result.ResetSignal, id, configured, s.now())
		item.AccountStatus = accountStatus(item)
		if configured.IsDuet() && item.Snapshot != nil && !item.SnapshotStale {
			item.DisplayBalance = duet.Balance(*item.Snapshot)
			// Preserve custom labels. Existing Android builds only show the label.
			if item.DisplayBalance != "" && (item.Label == "" || item.Label == "Claude Duet") {
				item.Label = "Duet " + item.DisplayBalance
			}
		}
		result.Providers = append(result.Providers, item)
	}
	orderDashboardProviders(result.Providers, s.now())
	sort.Slice(result.Attempts, func(i, j int) bool { return result.Attempts[i].CompletedAt.After(result.Attempts[j].CompletedAt) })

	// Skip the per-job profile lookups and history reads for lightweight clients.
	if fields == nil || fields["tasks"] {
		tasks, err := s.store.ListTasks(ctx)
		if err != nil {
			return dashboardResponse{}, err
		}
		for _, task := range tasks {
			profile, profileErr := s.store.GetProfile(ctx, task.ExecutionProfileID)
			if profileErr != nil {
				return dashboardResponse{}, profileErr
			}
			result.Tasks = append(result.Tasks, dashboardTask{
				ID: task.ID, Name: task.Name, Priority: task.Priority, Type: task.Type, State: task.State, Enabled: task.Enabled,
				ExecutionProfileID: task.ExecutionProfileID, ProviderAccountID: profile.ProviderAccountID,
				HarnessType: profile.HarnessType, Model: profile.Model, WorkspaceProvider: profile.WorkspaceProvider,
				MinInterval: task.MinInterval, FiresaleMinInterval: task.FiresaleMinInterval, RequireRepoChange: task.RequireRepoChange,
				DispatchTier:  task.DispatchTier,
				LastStartedAt: task.LastStartedAt, LastCompletedAt: task.LastCompletedAt,
				RetryNotBefore: task.RetryNotBefore, ResumeRunID: resumeRunForDisplay(task),
			})
		}
	}
	if fields == nil || fields["runs"] {
		result.Runs, err = s.store.ListRuns(ctx, 20)
		if err != nil {
			return dashboardResponse{}, err
		}
	}
	if fields == nil || fields["unread_runs"] {
		result.UnreadRuns, err = s.store.UnreadRunActivityCount(ctx)
		if err != nil {
			return dashboardResponse{}, err
		}
	}
	if fields == nil || fields["cursor_usage"] {
		result.CursorUsage = s.cursorUsageSnapshot()
	}
	return result, nil
}

func (s *Server) projectedTrigger(
	ctx context.Context,
	providerID string,
	snapshot decision.UsageSnapshot,
	selection providerPolicySelection,
) (*time.Time, error) {
	input, err := s.providerDecisionInputWithCalibration(ctx, providerID, snapshot, selection, s.cachedDashboardCalibration)
	if err != nil {
		return nil, err
	}
	pollInterval, err := s.cfg().SchedulerInterval()
	if err != nil {
		return nil, err
	}
	return decision.ProjectTriggerAt(input, pollInterval), nil
}

const staleUsageMessage = "Usage data is stale; scheduling is paused until a fresh snapshot is available."

// staleUsageError is the error every surface shows for a stale provider. When
// collection is failing for a reason it can name -- Claude Code signed out,
// a rate limit -- that reason follows, since "stale" alone sends people
// looking in the wrong place. The collector's own "snapshot is stale" adds
// nothing to the message it would follow, so it is left off.
func staleUsageError(sourceError string) string {
	reason := strings.TrimSpace(sourceError)
	if reason == "" || strings.HasSuffix(reason, "usage snapshot is stale") {
		return staleUsageMessage
	}
	return staleUsageMessage + " " + upperFirst(reason)
}

func upperFirst(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	if size == 0 {
		return text
	}
	return string(unicode.ToUpper(first)) + text[size:]
}

func (s *Server) dashboardFieldsFor(r *http.Request, result dashboardResponse, fields map[string]bool) map[string]any {
	selected := selectDashboardFields(result, fields)
	if iosScoped(r) && fields["scheduler"] && !s.iosGlobalScheduling(r.Context()) {
		delete(selected, "scheduler")
	}
	return selected
}
