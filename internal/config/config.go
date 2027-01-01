package config

import (
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"gopkg.in/yaml.v3"
)

type Config struct {
	ListenAddress string `yaml:"-"`
	// SourcePath identifies the config actually loaded by this service, never a YAML-supplied path.
	SourcePath      string              `yaml:"-"`
	Database        string              `yaml:"database"`
	RunArtifactsDir string              `yaml:"run_artifacts_dir"`
	ActivePolicy    string              `yaml:"active_policy"`
	MaxSnapshotAge  string              `yaml:"max_snapshot_age"`
	Scheduler       Scheduler           `yaml:"scheduler"`
	API             API                 `yaml:"api"`
	UsageMonitor    UsageMonitor        `yaml:"usage_monitor"`
	ResetSignals    ResetSignals        `yaml:"reset_signals"`
	Notifications   Notifications       `yaml:"notifications"`
	Push            Push                `yaml:"push"`
	Providers       map[string]Provider `yaml:"providers"`
	Policies        map[string]Policy   `yaml:"policies"`
	Relay           RelayBootstrap      `yaml:"relay"`
	CursorUsage     CursorUsage         `yaml:"cursor_usage"`
	// AccountsFile holds accounts managed from Redline itself (CLI and API).
	// Empty means accounts.yaml beside the config file. The file holds no
	// credentials: only which account Redline meters and how to label it.
	AccountsFile string `yaml:"accounts_file"`
	APIToken     string `yaml:"-"`
	// ConfigPath is the file this configuration was loaded from, so the
	// managed accounts file can be resolved and rewritten beside it.
	ConfigPath string `yaml:"-"`
	// ManagedAccounts lists the provider IDs that came from the accounts file
	// rather than the config file; only those can be edited from Redline.
	ManagedAccounts map[string]bool `yaml:"-"`
	// DisabledAccounts lists managed accounts kept on file but switched off.
	// They are not scheduled, monitored, or shown as live accounts.
	DisabledAccounts map[string]ManagedAccount `yaml:"-"`
	// DemoScenario is set only by the isolated demo launcher. It is never loaded
	// from user configuration and lets clients clearly label synthetic data.
	DemoScenario string `yaml:"-"`
	// Warnings lists non-fatal problems found while loading, currently unknown
	// keys. A configuration written for a newer or different Redline build
	// should still start; the service logs these so the operator can see what
	// was ignored.
	Warnings []string `yaml:"-"`
}

type Notifications struct {
	Enabled bool     `yaml:"enabled"`
	Command string   `yaml:"command"`
	Timeout string   `yaml:"timeout"`
	Events  []string `yaml:"events"`
}

var knownNotificationEvents = map[string]bool{
	"primer.failed":   true,
	"reset.announced": true,
	"run.started":     true, "run.completed": true, "run.failed": true, "scheduler.error": true,
	"reset.expiring": true, "reset.redeemed": true, "reset.redeem_failed": true, "firesale.started": true, "firesale.ended": true,
	"account.needs_login": true, "account.session_key_needed": true,
}

func (c Config) NotificationTimeout() time.Duration {
	if c.Notifications.Timeout == "" {
		return 30 * time.Second
	}
	timeout, _ := time.ParseDuration(c.Notifications.Timeout)
	return timeout
}

func (c Config) NotificationEvents() map[string]bool {
	events := c.Notifications.Events
	if len(events) == 0 {
		// Keep the pre-firesale default so upgrading never sends new event
		// types to existing hooks. reset.* and firesale.* are opt-in.
		events = []string{"run.started", "run.completed", "run.failed", "scheduler.error"}
	}
	result := make(map[string]bool, len(events))
	for _, event := range events {
		result[event] = true
	}
	return result
}

// CursorUsage configures display-only tracking of Cursor's model pools and
// Grok Bot allowance. It never affects scheduling.
type CursorUsage struct {
	// Source is off (the default), openusage, native or auto. openusage reads
	// OpenUsage's cached Cursor card; native reads the signed-in Cursor app's
	// session without refreshing it; auto prefers fresh OpenUsage data and
	// falls back to native.
	Source       string `yaml:"source"`
	OpenUsageURL string `yaml:"openusage_url"`
	PollInterval string `yaml:"poll_interval"`
}

// EffectiveSource returns the Cursor tracking mode and whether the operator
// chose it.
func (c CursorUsage) EffectiveSource() (string, bool) {
	if source := strings.ToLower(strings.TrimSpace(c.Source)); source != "" {
		return source, true
	}
	return "off", false
}

func (c CursorUsage) Interval() (time.Duration, error) {
	if strings.TrimSpace(c.PollInterval) == "" {
		return 5 * time.Minute, nil
	}
	interval, err := positiveDuration("cursor_usage poll_interval", c.PollInterval)
	if err != nil {
		return 0, err
	}
	if interval < time.Minute {
		return 0, fmt.Errorf("cursor_usage poll_interval %q must be at least 1m", c.PollInterval)
	}
	return interval, nil
}

// CursorOpenUsageURL falls back to the first provider's OpenUsage URL and
// then to OpenUsage's conventional loopback address.
func (c Config) CursorOpenUsageURL() string {
	if url := strings.TrimSpace(c.CursorUsage.OpenUsageURL); url != "" {
		return url
	}
	ids := make([]string, 0, len(c.Providers))
	for id := range c.Providers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if url := strings.TrimSpace(c.Providers[id].OpenUsageURL); url != "" {
			return url
		}
	}
	return "http://127.0.0.1:6736"
}

type API struct {
	TrustedHosts  []string      `yaml:"trusted_hosts"`
	PairedDevices PairedDevices `yaml:"paired_devices"`
}

type PairedDevices struct {
	AllowResetRedemption bool `yaml:"allow_reset_redemption"`
}

// RelayBootstrap is the YAML-only input used when no managed relay state
// exists. Runtime mode, readiness, session, and dialability live in
// ResolvedRelay and must never be flattened back into this type.
type RelayBootstrap struct {
	Enabled   bool   `yaml:"enabled"`
	URL       string `yaml:"url"`
	IssuerURL string `yaml:"issuer_url"`
	// KeypairPath holds the desktop's Noise static identity, which every paired
	// phone trusts. Empty means a default beside the database.
	KeypairPath string `yaml:"keypair_path"`
}

// Relay is a source-compatible name for the bootstrap-only configuration.
// New runtime code must depend on ResolvedRelay through RelayRuntime instead.
type Relay = RelayBootstrap

type Scheduler struct {
	Enabled      bool   `yaml:"enabled"`
	PollInterval string `yaml:"poll_interval"`
}

// ResetSignals configures public reset monitoring. Enabled, Notify and Firesale
// at this level are Codex's; PollInterval is shared.
type ResetSignals struct {
	Enabled      bool   `yaml:"enabled"`
	PollInterval string `yaml:"poll_interval"`
	Notify       *bool  `yaml:"notify"`
	Firesale     string `yaml:"firesale"`
	// Antigravity is off unless enabled itself, whatever Codex's setting is.
	Antigravity ProviderResetSignals `yaml:"antigravity"`
}

// ProviderResetSignals is one provider's own reset monitoring settings.
type ProviderResetSignals struct {
	Enabled  bool   `yaml:"enabled"`
	Notify   *bool  `yaml:"notify"`
	Firesale string `yaml:"firesale"`
}

// FiresaleMode is off, notify, or auto; notify by default when enabled.
func (p ProviderResetSignals) FiresaleMode() string {
	if !p.Enabled {
		return "off"
	}
	if p.Firesale == "" {
		return "notify"
	}
	return p.Firesale
}

// Notifies reports whether announcements alert; on by default when enabled.
func (p ProviderResetSignals) Notifies() bool {
	return p.Enabled && (p.Notify == nil || *p.Notify)
}

// ResetSignalsFor returns the settings for a provider type's resets. Providers
// without public reset tracking get the disabled zero value.
func (c Config) ResetSignalsFor(provider string) ProviderResetSignals {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "codex":
		return ProviderResetSignals{Enabled: c.ResetSignals.Enabled, Notify: c.ResetSignals.Notify, Firesale: c.ResetSignals.Firesale}
	case ProviderAntigravity:
		return c.ResetSignals.Antigravity
	}
	return ProviderResetSignals{}
}

// ResetSignalsEnabled reports whether any provider's resets are monitored.
func (c Config) ResetSignalsEnabled() bool {
	return c.ResetSignals.Enabled || c.ResetSignals.Antigravity.Enabled
}

// ResetSignalsFiresale is Codex's firesale mode.
func (c Config) ResetSignalsFiresale() string { return c.ResetSignalsFor("codex").FiresaleMode() }

// ResetSignalsNotify is whether Codex announcements alert.
func (c Config) ResetSignalsNotify() bool { return c.ResetSignalsFor("codex").Notifies() }

func (c Config) ResetSignalsInterval() (time.Duration, error) {
	if c.ResetSignals.PollInterval == "" {
		return 10 * time.Minute, nil
	}
	interval, err := positiveDuration("reset_signals poll_interval", c.ResetSignals.PollInterval)
	if err != nil {
		return 0, err
	}
	if interval < 5*time.Minute {
		return 0, fmt.Errorf("reset_signals poll_interval %q must be at least 5m", c.ResetSignals.PollInterval)
	}
	return interval, nil
}

type UsageMonitor struct {
	Enabled          bool   `yaml:"enabled"`
	PollInterval     string `yaml:"poll_interval"`
	GatepostDatabase string `yaml:"gatepost_database"`
	// KeepProfileLoginsFresh runs Claude Code under each Claude Code
	// profile account shortly before its login expires, so Claude Code
	// renews it. Nil (unset) is on; Redline itself never writes a login.
	KeepProfileLoginsFresh *bool `yaml:"keep_profile_logins_fresh"`
}

// KeepProfileLoginsFresh reports whether profile logins are renewed in the
// background. On unless set to false; not yet supported on Windows.
func (c Config) KeepProfileLoginsFresh() bool {
	if runtime.GOOS == "windows" {
		return false
	}
	return c.UsageMonitor.KeepProfileLoginsFresh == nil || *c.UsageMonitor.KeepProfileLoginsFresh
}

func (c Config) UsageMonitorInterval() (time.Duration, error) {
	if c.UsageMonitor.PollInterval == "" {
		return 5 * time.Minute, nil
	}
	return positiveDuration("usage_monitor poll_interval", c.UsageMonitor.PollInterval)
}

func (c Config) ArtifactsDirectory() string {
	if c.RunArtifactsDir == "" {
		return ".redline/runs"
	}
	return c.RunArtifactsDir
}

func (c Config) SchedulerInterval() (time.Duration, error) {
	if c.Scheduler.PollInterval == "" {
		return 5 * time.Minute, nil
	}
	return positiveDuration("scheduler poll_interval", c.Scheduler.PollInterval)
}

type Provider struct {
	MuseIdentity string `yaml:"muse_identity,omitempty" json:"-"`
	DuetIdentity string `yaml:"duet_identity,omitempty" json:"-"`
	WeeklyPolicy string `yaml:"weekly_policy"`
	// A pointer distinguishes an explicit zero from the conservative default.
	SessionReserve            *float64     `yaml:"session_reserve"`
	FiresaleMaxConcurrentRuns int          `yaml:"firesale_max_concurrent_runs"`
	BankedResets              BankedResets `yaml:"banked_resets"`
	Provider                  string       `yaml:"provider"`
	UsageSource               string       `yaml:"usage_source"`
	OpenUsageURL              string       `yaml:"openusage_url"`
	// OpenUsageCard selects one account card from OpenUsage's limits API,
	// for example "claude" or "claude@ab12cd34". OpenUsage gives each signed
	// in account and organization its own card; empty keeps the historical
	// behaviour of reading the bare provider card from /v1/usage.
	OpenUsageCard string `yaml:"openusage_card"`
	// Prefer the selected provider's local CLI telemetry for this account.
	CodexHome            string `yaml:"codex_home,omitempty" json:"-"`
	CodexAppServer       bool   `yaml:"codex_app_server,omitempty" json:"-"`
	ClaudeStatusLineFile string `yaml:"claude_status_line_file,omitempty" json:"-"`
	// ClaudeConfigDir names a Claude Code profile directory (what Claude
	// Code calls CLAUDE_CONFIG_DIR), for example ~/.claude-cc-work. The
	// account reads that profile's own login, read-only, and runs dispatched
	// on it start Claude Code with that directory. Empty is the default
	// login. Only for claude accounts, and only with the native source.
	ClaudeConfigDir string `yaml:"claude_config_dir"`
	// Label is a person-chosen name shown instead of the provider ID. It is
	// display text only and never an email or credential.
	Label             string                `yaml:"label"`
	WindowWeeklyCost  float64               `yaml:"window_weekly_cost"`
	Policy            string                `yaml:"policy"`
	MaxConcurrentRuns int                   `yaml:"max_concurrent_runs"`
	PoolConcurrency   map[string]int        `yaml:"pool_concurrency"`
	ModelGroups       map[string]ModelGroup `yaml:"model_groups"`
	// APICredits configures an API credits account; nil elsewhere.
	APICredits *APICredits `yaml:"api_credits,omitempty"`
	// AntigravityPool selects which Antigravity model group an antigravity
	// account tracks: gemini or partner (Claude and GPT models).
	AntigravityPool string `yaml:"antigravity_pool,omitempty"`
	// AgyPath is the Antigravity CLI to run; empty finds `agy` on PATH.
	AgyPath string `yaml:"agy_path,omitempty"`
}

type BankedResets struct {
	RemindBefore []string `yaml:"remind_before"`
	OnExpiry     string   `yaml:"on_expiry"`
	RedeemLead   string   `yaml:"redeem_lead"`
}

// IsZero tells the YAML encoder when banked_resets can be left out. An empty
// RemindBefore is a choice (no reminders) and nil is the default, so they must
// not be confused.
func (b BankedResets) IsZero() bool {
	return b.RemindBefore == nil && b.OnExpiry == "" && b.RedeemLead == ""
}

// MarshalYAML writes only what is set. By default a nil RemindBefore would be
// written as [], which turns reminders off.
func (b BankedResets) MarshalYAML() (any, error) {
	out := struct {
		RemindBefore *[]string `yaml:"remind_before,omitempty"`
		OnExpiry     string    `yaml:"on_expiry,omitempty"`
		RedeemLead   string    `yaml:"redeem_lead,omitempty"`
	}{OnExpiry: b.OnExpiry, RedeemLead: b.RedeemLead}
	if b.RemindBefore != nil {
		out.RemindBefore = &b.RemindBefore
	}
	return out, nil
}

func (p Provider) BankedResetRemindBefore() []time.Duration {
	if p.BankedResets.RemindBefore == nil {
		return []time.Duration{24 * time.Hour}
	}
	leads := make([]time.Duration, len(p.BankedResets.RemindBefore))
	for i, raw := range p.BankedResets.RemindBefore {
		leads[i], _ = time.ParseDuration(raw)
	}
	return leads
}

func (p Provider) BankedResetOnExpiry() string {
	if p.BankedResets.OnExpiry == "" {
		return "notify"
	}
	return p.BankedResets.OnExpiry
}

// ValidateBankedResets checks the banked_resets values. Settings saved from
// the dashboard use it too, so both routes accept the same values.
func (p Provider) ValidateBankedResets(usageMonitorEnabled bool) error {
	for i, raw := range p.BankedResets.RemindBefore {
		if _, err := positiveDuration(fmt.Sprintf("banked_resets remind_before[%d]", i), raw); err != nil {
			return err
		}
	}
	if raw := p.BankedResets.RedeemLead; raw != "" {
		if _, err := positiveDuration("banked_resets redeem_lead", raw); err != nil {
			return err
		}
	}
	switch p.BankedResetOnExpiry() {
	case "off", "notify", "redeem":
	default:
		return fmt.Errorf("banked_resets on_expiry %q must be off, notify, or redeem", p.BankedResetOnExpiry())
	}
	// Redeem mode replaces the redeem-now notification, so reject it where
	// automatic redemption could never run instead of silently missing expiry.
	if p.BankedResetOnExpiry() == "redeem" {
		if !usageMonitorEnabled {
			return fmt.Errorf("banked_resets on_expiry: redeem requires usage_monitor.enabled: true; use on_expiry: notify otherwise")
		}
		if p.EffectiveUsageSource() == "openusage" {
			return fmt.Errorf("banked_resets on_expiry: redeem needs native reset telemetry and is unavailable with usage_source: openusage; use on_expiry: notify")
		}
	}
	return nil
}

func (p Provider) BankedResetRedeemLead() time.Duration {
	if p.BankedResets.RedeemLead == "" {
		return time.Hour
	}
	lead, _ := time.ParseDuration(p.BankedResets.RedeemLead)
	return lead
}

// SessionOnlyApplies reports whether this account schedules on its 5-hour
// window alone: it opted in and its latest usage reports no weekly limit.
func (p Provider) SessionOnlyApplies(weeklyUnavailable bool) bool {
	return weeklyUnavailable && p.WeeklyPolicy == "session_only"
}

func (p Provider) EffectiveSessionReserve() float64 {
	if p.SessionReserve != nil {
		return *p.SessionReserve
	}
	if p.WeeklyPolicy == "session_only" {
		return 0.50
	}
	return 0
}

func (p Provider) validateWeeklyPolicy() error {
	if p.WeeklyPolicy != "" && p.WeeklyPolicy != "session_only" {
		return fmt.Errorf("weekly_policy %q must be empty or session_only", p.WeeklyPolicy)
	}
	if p.WeeklyPolicy == "session_only" && !strings.EqualFold(p.Provider, "claude") {
		return fmt.Errorf("weekly_policy session_only is only for claude accounts, but provider is %q", p.Provider)
	}
	if p.SessionReserve != nil {
		if p.WeeklyPolicy != "session_only" {
			return fmt.Errorf("session_reserve %v requires weekly_policy session_only, but weekly_policy is %q", *p.SessionReserve, p.WeeklyPolicy)
		}
		if err := fraction("session_reserve", *p.SessionReserve); err != nil {
			return err
		}
		if *p.SessionReserve == 1 {
			return fmt.Errorf("session_reserve must be less than 1, got %v", *p.SessionReserve)
		}
	}
	return nil
}

func (p Provider) EffectiveMaxConcurrentRuns() int {
	if p.MaxConcurrentRuns <= 0 {
		return 1
	}
	return p.MaxConcurrentRuns
}

func (p Provider) IsMuse() bool { return strings.EqualFold(strings.TrimSpace(p.Provider), "muse") }

func (p Provider) IsDuet() bool { return strings.EqualFold(strings.TrimSpace(p.Provider), "duet") }

func (p Provider) EffectiveUsageSource() string {
	if source := strings.ToLower(strings.TrimSpace(p.UsageSource)); source != "" {
		return source
	}
	// A Claude Code profile is read only from its own login: "auto" would
	// try OpenUsage's default card first, which is a different account.
	if p.CodexAppServer || p.ClaudeStatusLineFile != "" || strings.TrimSpace(p.ClaudeConfigDir) != "" {
		return "native"
	}
	// API credits come only from the vendor's console; OpenUsage has none.
	// Antigravity comes only from the agy CLI; OpenUsage has no card for it.
	if p.IsMuse() || p.IsDuet() || p.IsAPICredits() || p.IsAntigravity() {
		return "native"
	}
	return "auto"
}

type ModelGroup struct {
	Aliases []string `yaml:"aliases"`
	// RequiredAllowanceRoles declares which model-scoped budgets a task in
	// this group consumes. Empty preserves the historical weekly-only shape.
	RequiredAllowanceRoles []string `yaml:"required_allowance_roles,omitempty"`
}

func (p Provider) EffectiveModelGroups() map[string]ModelGroup {
	groups := make(map[string]ModelGroup, len(p.ModelGroups)+1)
	for name, group := range p.ModelGroups {
		groups[strings.ToLower(strings.TrimSpace(name))] = group
	}
	if strings.EqualFold(p.Provider, "claude") {
		if _, ok := groups["fable"]; !ok {
			groups["fable"] = ModelGroup{
				Aliases:                []string{"fable", "claude-fable-5", "claude-fable-latest"},
				RequiredAllowanceRoles: []string{"weekly"},
			}
		}
	}
	// Spark is a distinct Codex product with its own short and weekly
	// allowances. Recognise the provider's model name without requiring every
	// installation to duplicate this stable mapping in YAML; an explicit
	// model_groups.spark still wins above, just as it does for Fable.
	// Cursor meters its subscription as two monthly pools: Cursor's own
	// models (Auto and Composer) and everything else ("Other Models", the API
	// pool). A task draws from exactly one, so each is a model group with a
	// monthly allowance. On-demand spend is never a group: it is not quota.
	if strings.EqualFold(p.Provider, "cursor") {
		if _, ok := groups[CursorModelsGroup]; !ok {
			groups[CursorModelsGroup] = ModelGroup{Aliases: []string{"auto"}, RequiredAllowanceRoles: []string{"monthly"}}
		}
		if _, ok := groups[CursorOtherModelsGroup]; !ok {
			groups[CursorOtherModelsGroup] = ModelGroup{RequiredAllowanceRoles: []string{"monthly"}}
		}
	}
	if strings.EqualFold(p.Provider, "codex") {
		if _, ok := groups["spark"]; !ok {
			groups["spark"] = ModelGroup{
				Aliases:                []string{"spark", "gpt-5.3-codex-spark"},
				RequiredAllowanceRoles: []string{"short", "weekly"},
			}
		}
	}
	for name, group := range groups {
		if len(group.RequiredAllowanceRoles) == 0 {
			group.RequiredAllowanceRoles = []string{"weekly"}
		}
		normalizedRoles := make([]string, len(group.RequiredAllowanceRoles))
		for i, role := range group.RequiredAllowanceRoles {
			normalizedRoles[i] = strings.ToLower(strings.TrimSpace(role))
		}
		group.RequiredAllowanceRoles = normalizedRoles
		groups[name] = group
	}
	return groups
}

func (p Provider) ResolveModelGroup(model, explicit string) (group, routing string, err error) {
	groups := p.EffectiveModelGroups()
	if configured := strings.ToLower(strings.TrimSpace(explicit)); configured != "" {
		if _, ok := groups[configured]; !ok {
			return "", "", fmt.Errorf("budget model group %q is not configured", explicit)
		}
		return configured, "explicit", nil
	}
	normalizedModel := strings.ToLower(strings.TrimSpace(model))
	if slash := strings.LastIndex(normalizedModel, "/"); slash >= 0 {
		normalizedModel = normalizedModel[slash+1:]
	}
	for name, configured := range groups {
		for _, alias := range configured.Aliases {
			if normalizedModel == strings.ToLower(strings.TrimSpace(alias)) {
				return name, "alias", nil
			}
		}
	}
	if strings.EqualFold(p.Provider, "cursor") {
		// Every Cursor model draws from one of the two pools; there is no
		// account-only route. Auto and Composer use Cursor's own pool, and
		// any other model (Claude, GPT, Gemini, Grok...) the API pool.
		if normalizedModel == "" || normalizedModel == "default" || strings.HasPrefix(normalizedModel, "composer") {
			return CursorModelsGroup, "cursor_pool", nil
		}
		return CursorOtherModelsGroup, "cursor_pool", nil
	}
	// Fable releases and dated IDs (claude-fable-5-2, claude-fable-5-20260701)
	// all draw on the Fable pool. An ID missing from the aliases must not skip
	// that pool and run on shared allowance alone.
	if strings.EqualFold(p.Provider, "claude") && strings.HasPrefix(normalizedModel, "claude-fable-") {
		return "fable", "model_family", nil
	}
	return "", "account_only_unmatched", nil
}

// Cursor's two monthly subscription pools, as model groups.
const (
	CursorModelsGroup      = "cursor_models"
	CursorOtherModelsGroup = "other_models"
)

type Policy struct {
	FiresaleTrigger *float64        `yaml:"firesale_trigger,omitempty" json:"firesale_trigger,omitempty"`
	TriggerMargin   float64         `yaml:"trigger_margin" json:"trigger_margin"`
	RollingReserve  float64         `yaml:"rolling_reserve" json:"rolling_reserve"`
	PaceGapTrigger  *float64        `yaml:"pace_gap_trigger,omitempty" json:"pace_gap_trigger,omitempty"`
	PaceThresholds  []PaceThreshold `yaml:"pace_thresholds" json:"pace_thresholds"`
	// WeeklyOnlyPaceThresholds add thresholds that apply only while an
	// account reports no five-hour window (for example a verified Claude Ultra
	// account), where the weekly reset is the only clock and no slot overflow
	// can release leftover allowance.
	WeeklyOnlyPaceThresholds []PaceThreshold `yaml:"weekly_only_pace_thresholds,omitempty" json:"weekly_only_pace_thresholds,omitempty"`
	// How long before each reset the reserve is released, because what is left
	// is lost anyway. Empty means the default hour; "0" keeps the reserve (and,
	// for the week, the pace rules) to the end. See ReserveReleaseLeads.
	ReserveReleaseBefore5hReset     string `yaml:"reserve_release_before_5h_reset,omitempty" json:"reserve_release_before_5h_reset,omitempty"`
	ReserveReleaseBeforeWeeklyReset string `yaml:"reserve_release_before_weekly_reset,omitempty" json:"reserve_release_before_weekly_reset,omitempty"`
}

type PaceThreshold struct {
	TimeRemaining      string  `yaml:"time_remaining" json:"time_remaining"`
	MinWeeklyRemaining float64 `yaml:"min_weekly_remaining" json:"min_weekly_remaining"`
}

// validTrustedHost reports whether host may be trusted by the API.
//
// The .ts.net requirement predates the relay, when Tailscale was the only way
// in and a publicly resolvable trusted host would have been an opening. With
// the relay enabled a non-Tailscale name is legitimate, so the suffix rule
// relaxes -- but only then, and nothing else about the check relaxes with it: a
// bare IP, a wildcard, a port, or a malformed label is still refused either
// way, so turning the relay on cannot be used to smuggle in a host that was
// never a valid name to begin with.
func validTrustedHost(host string, relayEnabled bool) bool {
	if host == "" || strings.TrimSpace(host) != host {
		return false
	}
	// An entry may name the port a phone should use ("name.ts.net:8443"),
	// which is how a Tailscale Serve front end off 443 is written down. The
	// service composes the pairing code and has to know; the request-matching
	// side already ignored a port here. Split before the host checks so a
	// port cannot smuggle a bad host past them.
	//
	// net.SplitHostPort rather than a hand-rolled split on the last colon:
	// the pairing package splits entries the same way, and the two must agree
	// on what an entry means or the validator admits what the composer cannot
	// read. It also handles a bracketed IPv6 literal, which then fails the IP
	// check below for the right reason.
	if strings.Contains(host, ":") {
		bare, portText, err := net.SplitHostPort(host)
		if err != nil {
			return false
		}
		port, err := strconv.Atoi(portText)
		if err != nil || port < 1 || port > 65535 {
			return false
		}
		host = bare
	}
	if net.ParseIP(host) != nil {
		return false
	}
	if !relayEnabled && !strings.HasSuffix(strings.ToLower(host), ".ts.net") {
		return false
	}
	// A name with no dot is a bare label, not a fully qualified host.
	if relayEnabled && !strings.Contains(host, ".") {
		return false
	}
	if len(host) > 253 || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, character := range label {
			if (character < 'a' || character > 'z') && (character < 'A' || character > 'Z') &&
				(character < '0' || character > '9') && character != '-' {
				return false
			}
		}
	}
	return true
}

func Load(path string) (Config, error) { return load(path, true) }

// LoadForService structurally decodes relay bootstrap fields but defers their
// semantic effect until managed state has been resolved. This prevents stale,
// losing YAML from either weakening trusted-host validation or stopping a
// service whose authoritative managed state is valid.
func LoadForService(path string) (Config, error) { return load(path, false) }

func load(path string, validateBootstrapRelay bool) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	return loadData(path, data, validateBootstrapRelay)
}

// loadData is load for contents already read from path.
func loadData(path string, data []byte, validateBootstrapRelay bool) (Config, error) {
	cfg, warnings, err := decode(data)
	if err != nil {
		return Config{}, fmt.Errorf("decode config %s: %w", path, err)
	}
	cfg.SourcePath, err = filepath.Abs(path)
	if err != nil {
		return Config{}, fmt.Errorf("resolve config path %s: %w", path, err)
	}
	cfg.Warnings = warnings
	cfg.ConfigPath = path
	if err := cfg.mergeManagedAccounts(); err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	if err := cfg.validate(validateBootstrapRelay); err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	cfg.Warnings = append(cfg.Warnings, cfg.policyWarnings()...)
	return cfg, nil
}

// decode parses YAML strictly first. When the only problems are unknown keys,
// it re-parses leniently and reports those keys as warnings instead of
// failing, so a config carrying keys from another Redline version still loads.
// Type mismatches, malformed YAML, and every other decode error remain fatal.
func decode(data []byte) (Config, []string, error) {
	var cfg Config
	strict := yaml.NewDecoder(strings.NewReader(string(data)))
	strict.KnownFields(true)
	err := strict.Decode(&cfg)
	if err == nil {
		return cfg, nil, nil
	}
	if retired := retiredRelayFields(err); len(retired) > 0 {
		return Config{}, nil, retiredRelayFieldsError(retired)
	}
	unknown, onlyUnknown := unknownFieldMessages(err)
	if !onlyUnknown {
		return Config{}, nil, err
	}
	cfg = Config{}
	lenient := yaml.NewDecoder(strings.NewReader(string(data)))
	if err := lenient.Decode(&cfg); err != nil {
		return Config{}, nil, err
	}
	return cfg, unknown, nil
}

// unknownFieldMessages inspects a yaml.v3 decode error. It returns one message
// per unknown-field problem and whether *every* problem was of that kind.
func unknownFieldMessages(err error) ([]string, bool) {
	var typeErr *yaml.TypeError
	if !errors.As(err, &typeErr) {
		return nil, false
	}
	messages := make([]string, 0, len(typeErr.Errors))
	for _, problem := range typeErr.Errors {
		// yaml.v3 phrases these as: line N: field foo not found in type config.Config
		if !strings.Contains(problem, " not found in type ") {
			return nil, false
		}
		messages = append(messages, "ignoring unknown key: "+problem)
	}
	return messages, len(messages) > 0
}

// retiredRelayFields lists relay secrets that earlier builds read from YAML
// but that now live only in managed state or the Keychain. They stay fatal
// rather than becoming unknown-key warnings: a license key or session pasted
// into YAML is a secret on disk in the wrong place, and silently ignoring it
// would hide that.
func retiredRelayFields(err error) []string {
	var typeErr *yaml.TypeError
	if !errors.As(err, &typeErr) {
		return nil
	}
	var retired []string
	for _, problem := range typeErr.Errors {
		if !strings.HasSuffix(problem, " not found in type config.RelayBootstrap") {
			continue
		}
		for _, field := range []string{"license_key", "entitlement_token", "session_id"} {
			if strings.Contains(problem, " field "+field+" not found ") && !slices.Contains(retired, field) {
				retired = append(retired, field)
			}
		}
	}
	return retired
}

// retiredRelayFieldsError says what to do, not just what failed to parse:
// the raw yaml error ("field session_id not found in type
// config.RelayBootstrap") reads like a typo, not a moved setting.
func retiredRelayFieldsError(fields []string) error {
	keys := make([]string, len(fields))
	for i, field := range fields {
		keys[i] = "relay." + field
	}
	verb, pronoun := "are", "them"
	if len(keys) == 1 {
		verb, pronoun = "is", "it"
	}
	return fmt.Errorf("%s %s no longer read from redline.yaml; remove %s. "+
		"Redline now keeps the relay session in relay-state.json beside the database, "+
		"and hosted relay access comes from a license key: run `redline relay activate <key>` "+
		"or use Pair a Device, then re-pair phones",
		strings.Join(keys, ", "), verb, pronoun)
}

// ValidateEffectiveRelay applies security decisions only to the authoritative
// resolved mode. In particular, losing YAML cannot relax trusted hosts.
func ValidateEffectiveRelay(cfg Config, resolved ResolvedRelay) error {
	return validateEffectiveTrustedHosts(cfg.API.TrustedHosts, resolved.Mode != RelayModeOff)
}

func validateEffectiveTrustedHosts(hosts []string, remoteAccess bool) error {
	for index, host := range hosts {
		if validTrustedHost(host, remoteAccess) {
			continue
		}
		if remoteAccess {
			return fmt.Errorf("api trusted_hosts[%d] %q must be a fully qualified domain name", index, host)
		}
		return fmt.Errorf("api trusted_hosts[%d] %q must be a fully qualified Tailscale MagicDNS name ending in .ts.net", index, host)
	}
	return nil
}

// validateAccountFields checks the fields an account carries that describe
// where its usage is read and how it is shown: its provider, profile
// directory, usage source, OpenUsage card and label. It applies to enabled
// and disabled accounts alike.
func validateAccountFields(name string, provider Provider) error {
	if provider.Provider == "" {
		return fmt.Errorf("provider %q requires provider", name)
	}
	// Checked first: a profile directory explains its own source rules
	// better than the generic source errors below.
	if err := validateClaudeConfigDir(provider); err != nil {
		return fmt.Errorf("provider %q: %w", name, err)
	}
	if err := provider.validateWeeklyPolicy(); err != nil {
		return fmt.Errorf("provider %q: %w", name, err)
	}
	if err := validateAPICredits(provider); err != nil {
		return fmt.Errorf("provider %q: %w", name, err)
	}
	if err := validateAntigravity(provider); err != nil {
		return fmt.Errorf("provider %q: %w", name, err)
	}
	source := provider.EffectiveUsageSource()
	if dir := provider.CodexHome; dir != "" && (!provider.CodexAppServer || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir) {
		return fmt.Errorf("provider %q: codex_home requires an absolute, clean path and codex_app_server", name)
	}
	if provider.CodexAppServer && RunLoginUnknown(provider) != "" {
		return fmt.Errorf("provider %q: select a Codex login with codex_home instead of a separate OpenUsage card", name)
	}
	if provider.CodexAppServer && (!strings.EqualFold(provider.Provider, "codex") || source != "native") {
		return fmt.Errorf("provider %q: codex_app_server requires codex with native usage", name)
	}
	if path := provider.ClaudeStatusLineFile; path != "" && (!strings.EqualFold(provider.Provider, "claude") || source != "native" || !filepath.IsAbs(path)) {
		return fmt.Errorf("provider %q: claude_status_line_file requires an absolute path and claude with native usage", name)
	}
	if provider.IsMuse() && (provider.MuseIdentity == "" || source != "native" || provider.OpenUsageURL != "" || provider.OpenUsageCard != "" || provider.EffectiveMaxConcurrentRuns() != 1 || provider.FiresaleMaxConcurrentRuns > 1) {
		return fmt.Errorf("Muse requires one linked native login and one concurrent run. Use redline account add ID --provider muse --muse-beta")
	}
	if provider.IsDuet() && (provider.DuetIdentity == "" || source != "native" || provider.OpenUsageURL != "" || provider.EffectiveMaxConcurrentRuns() != 1 || provider.FiresaleMaxConcurrentRuns > 1) {
		return fmt.Errorf("Duet requires one native login and one concurrent run. Use redline account add ID --provider duet --duet-beta")
	}
	if source != "auto" && source != "openusage" && source != "native" {
		return fmt.Errorf("provider %q usage_source %q must be auto, openusage, or native", name, provider.UsageSource)
	}
	if source == "openusage" && strings.TrimSpace(provider.OpenUsageURL) == "" {
		return fmt.Errorf("provider %q usage_source is openusage but openusage_url is empty", name)
	}
	if card := strings.TrimSpace(provider.OpenUsageCard); card != "" {
		if !validOpenUsageCard(provider.Provider, card) {
			return fmt.Errorf("provider %q: openusage_card %q must be %q or %q followed by an OpenUsage account suffix",
				name, card, strings.ToLower(provider.Provider), strings.ToLower(provider.Provider)+"@…")
		}
		if source == "native" {
			return fmt.Errorf("provider %q: openusage_card needs usage_source openusage or auto, not native", name)
		}
	}
	if err := validateLabel(provider.Label); err != nil {
		return fmt.Errorf("provider %q: %w", name, err)
	}
	return nil
}

func (cfg *Config) validate(validateBootstrapRelay bool) error {
	if cfg.Database == "" {
		return fmt.Errorf("database is required: set database to the SQLite file path")
	}
	if cfg.ActivePolicy == "" {
		return fmt.Errorf("active_policy is required: set it to one of the policies defined under policies")
	}
	if _, ok := cfg.Policies[cfg.ActivePolicy]; !ok {
		return fmt.Errorf("active_policy %q is not defined under policies (defined: %s)", cfg.ActivePolicy, sortedKeys(cfg.Policies))
	}
	if len(cfg.Providers) == 0 {
		return fmt.Errorf("at least one provider is required: keep one account on, or add an entry under providers")
	}
	if validateBootstrapRelay {
		bootstrap, err := ResolveRelayBootstrap(cfg.Relay)
		if err != nil {
			return err
		}
		if err := validateEffectiveTrustedHosts(cfg.API.TrustedHosts, bootstrap.Mode != RelayModeOff); err != nil {
			return err
		}
	}
	for index, host := range cfg.API.TrustedHosts {
		cfg.API.TrustedHosts[index] = strings.ToLower(host)
	}
	// A disabled account is kept on file and still listed, labelled, to
	// paired phones, so it must meet the same field rules as an enabled one
	// (no email as a label, a valid source and card). Otherwise disabling
	// an account would be a way to store what the rules refuse.
	disabled := make([]string, 0, len(cfg.DisabledAccounts))
	for name := range cfg.DisabledAccounts {
		disabled = append(disabled, name)
	}
	sort.Strings(disabled)
	for _, name := range disabled {
		if err := validateAccountFields(name, cfg.DisabledAccounts[name].ProviderConfig()); err != nil {
			return err
		}
	}
	for name, provider := range cfg.Providers {
		if err := validateAccountFields(name, provider); err != nil {
			return err
		}
		if err := fraction("window_weekly_cost", provider.WindowWeeklyCost); err != nil {
			return fmt.Errorf("provider %q: %w", name, err)
		}
		if provider.WindowWeeklyCost == 0 {
			return fmt.Errorf("provider %q: window_weekly_cost must be greater than zero, got 0", name)
		}
		if provider.Policy != "" {
			if _, ok := cfg.Policies[provider.Policy]; !ok {
				return fmt.Errorf("provider %q: policy %q is not defined under policies", name, provider.Policy)
			}
		}
		if err := provider.ValidateBankedResets(cfg.UsageMonitor.Enabled); err != nil {
			return fmt.Errorf("provider %q: %w", name, err)
		}
		if provider.FiresaleMaxConcurrentRuns < 0 {
			return fmt.Errorf("provider %q: firesale_max_concurrent_runs must not be negative", name)
		}
		if provider.MaxConcurrentRuns < 0 {
			return fmt.Errorf("provider %q: max_concurrent_runs must not be negative, got %d", name, provider.MaxConcurrentRuns)
		}
		for pool, limit := range provider.PoolConcurrency {
			if strings.TrimSpace(pool) == "" {
				return fmt.Errorf("provider %q: pool_concurrency has an empty key", name)
			}
			if limit <= 0 {
				return fmt.Errorf("provider %q: pool_concurrency %q must be greater than zero, got %d", name, pool, limit)
			}
		}
		aliases := make(map[string]string)
		for groupName, group := range provider.EffectiveModelGroups() {
			if groupName == "" {
				return fmt.Errorf("provider %q: model_groups has an empty group name", name)
			}
			roles := make(map[string]bool, len(group.RequiredAllowanceRoles))
			for _, role := range group.RequiredAllowanceRoles {
				role = strings.ToLower(strings.TrimSpace(role))
				if role != "short" && role != "weekly" && role != "monthly" {
					return fmt.Errorf("provider %q model group %q: unknown required allowance role %q", name, groupName, role)
				}
				if roles[role] {
					return fmt.Errorf("provider %q model group %q: duplicate required allowance role %q", name, groupName, role)
				}
				roles[role] = true
			}
			for _, alias := range group.Aliases {
				normalized := strings.ToLower(strings.TrimSpace(alias))
				if normalized == "" {
					return fmt.Errorf("provider %q model group %q: has an empty alias", name, groupName)
				}
				if existing, ok := aliases[normalized]; ok && existing != groupName {
					return fmt.Errorf("provider %q: model alias %q belongs to both %q and %q", name, alias, existing, groupName)
				}
				aliases[normalized] = groupName
			}
		}
	}
	managed := cfg.ManagedAccounts
	if managed == nil {
		managed = map[string]bool{}
	}
	identityWarnings, err := accountIdentityConflicts(cfg.Providers, managed)
	if err != nil {
		return err
	}
	cfg.Warnings = append(cfg.Warnings, identityWarnings...)
	cfg.Warnings = append(cfg.Warnings, loginUnknownWarnings(cfg.Providers)...)
	for name, policy := range cfg.Policies {
		if err := fraction("trigger_margin", policy.TriggerMargin); err != nil {
			return fmt.Errorf("policy %q: %w", name, err)
		}
		if err := fraction("rolling_reserve", policy.RollingReserve); err != nil {
			return fmt.Errorf("policy %q: %w", name, err)
		}
		if _, _, err := policy.ReserveReleaseLeads(); err != nil {
			return fmt.Errorf("policy %q: %w", name, err)
		}
		if policy.FiresaleTrigger != nil {
			if err := fraction("firesale_trigger", *policy.FiresaleTrigger); err != nil {
				return fmt.Errorf("policy %q: %w", name, err)
			}
		}
		if policy.PaceGapTrigger != nil {
			if err := fraction("pace_gap_trigger", *policy.PaceGapTrigger); err != nil {
				return fmt.Errorf("policy %q: %w", name, err)
			}
		}
		if _, err := policy.DecisionThresholds(); err != nil {
			return fmt.Errorf("policy %q: %w", name, err)
		}
		if _, err := policy.WeeklyOnlyDecisionThresholds(); err != nil {
			return fmt.Errorf("policy %q: %w", name, err)
		}
	}
	if _, err := cfg.SnapshotAge(); err != nil {
		return err
	}
	if _, err := cfg.SchedulerInterval(); err != nil {
		return err
	}
	if _, err := cfg.ResetSignalsInterval(); err != nil {
		return err
	}
	for _, block := range []struct{ provider, name string }{{"codex", "reset_signals"}, {ProviderAntigravity, "reset_signals.antigravity"}} {
		signals := cfg.ResetSignalsFor(block.provider)
		switch signals.Firesale {
		case "", "off":
		case "notify", "auto":
			if !signals.Enabled {
				return fmt.Errorf("%s firesale %q requires %s.enabled: true", block.name, signals.Firesale, block.name)
			}
		default:
			return fmt.Errorf("%s firesale %q must be off, notify, or auto", block.name, signals.Firesale)
		}
	}
	if _, err := cfg.UsageMonitorInterval(); err != nil {
		return err
	}
	switch source, _ := cfg.CursorUsage.EffectiveSource(); source {
	case "off", "openusage", "native", "auto":
	default:
		return fmt.Errorf("cursor_usage source %q must be off, openusage, native, or auto", cfg.CursorUsage.Source)
	}
	if _, err := cfg.CursorUsage.Interval(); err != nil {
		return err
	}
	if cfg.Notifications.Timeout != "" {
		if _, err := positiveDuration("notifications timeout", cfg.Notifications.Timeout); err != nil {
			return err
		}
	}
	for _, event := range cfg.Notifications.Events {
		if !knownNotificationEvents[event] {
			return fmt.Errorf("notifications event %q is not recognized (want one of %s)", event, sortedKeys(knownNotificationEvents))
		}
	}
	return cfg.Push.Validate()
}

const (
	defaultReserveReleaseLead   = time.Hour
	maxWeeklyReserveReleaseLead = 24 * time.Hour
)

// ReserveReleaseLeads is how long before the 5-hour and the weekly reset the
// reserve is released. Policies written before these settings existed get the
// default, so an absent value is an hour and only an explicit 0 is off.
func (p Policy) ReserveReleaseLeads() (short, weekly time.Duration, err error) {
	short, err = reserveReleaseLead("reserve_release_before_5h_reset", p.ReserveReleaseBefore5hReset, decision.ShortWindowDuration)
	if err != nil {
		return 0, 0, err
	}
	weekly, err = reserveReleaseLead("reserve_release_before_weekly_reset", p.ReserveReleaseBeforeWeeklyReset, maxWeeklyReserveReleaseLead)
	if err != nil {
		return 0, 0, err
	}
	return short, weekly, nil
}

func reserveReleaseLead(name, raw string, limit time.Duration) (time.Duration, error) {
	if raw == "" {
		return defaultReserveReleaseLead, nil
	}
	lead, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s %q is not a valid duration: %w", name, raw, err)
	}
	if lead < 0 || lead > limit {
		return 0, fmt.Errorf("%s %q must be between 0 and %v", name, raw, limit)
	}
	return lead, nil
}

// DecisionReleaseLeads is ReserveReleaseLeads as decision inputs take it.
func (p Policy) DecisionReleaseLeads() (decision.ReleaseLeads, error) {
	short, weekly, err := p.ReserveReleaseLeads()
	return decision.ReleaseLeads{ReleaseBeforeShortReset: short, ReleaseBeforeWeeklyReset: weekly}, err
}

func (p Policy) DecisionThresholds() ([]decision.PaceThreshold, error) {
	return decisionThresholds("pace_thresholds", p.PaceThresholds)
}

// WeeklyOnlyDecisionThresholds parses weekly_only_pace_thresholds.
func (p Policy) WeeklyOnlyDecisionThresholds() ([]decision.PaceThreshold, error) {
	return decisionThresholds("weekly_only_pace_thresholds", p.WeeklyOnlyPaceThresholds)
}

// policyWarnings reports policies that can barely admit work for an account
// without a five-hour window: outside an announcement firesale and the last
// stretch of the week (reserve_release_before_weekly_reset), with no pace
// trigger of any kind, such an account's decision is UNKNOWN. Not an error, because the policy still
// works for accounts that report a five-hour window (slot overflow).
func (cfg Config) policyWarnings() []string {
	names := make([]string, 0, len(cfg.Policies))
	for name := range cfg.Policies {
		names = append(names, name)
	}
	sort.Strings(names)
	var warnings []string
	for _, name := range names {
		policy := cfg.Policies[name]
		if policy.PaceGapTrigger == nil && len(policy.PaceThresholds) == 0 && len(policy.WeeklyOnlyPaceThresholds) == 0 {
			warnings = append(warnings, fmt.Sprintf("policy %q has no pace_gap_trigger, pace_thresholds, or weekly_only_pace_thresholds; accounts without a five-hour window (such as verified Claude Ultra or Codex without its short limit) will only run work just before the weekly reset or during a reset-announcement firesale", name))
		}
	}
	return warnings
}

func decisionThresholds(field string, configured []PaceThreshold) ([]decision.PaceThreshold, error) {
	thresholds := make([]decision.PaceThreshold, 0, len(configured))
	for index, configured := range configured {
		duration, err := positiveDuration(fmt.Sprintf("%s[%d] time_remaining", field, index), configured.TimeRemaining)
		if err != nil {
			return nil, err
		}
		if err := fraction(fmt.Sprintf("%s[%d] min_weekly_remaining", field, index), configured.MinWeeklyRemaining); err != nil {
			return nil, err
		}
		thresholds = append(thresholds, decision.PaceThreshold{
			TimeRemaining:      duration,
			MinWeeklyRemaining: configured.MinWeeklyRemaining,
		})
	}
	return thresholds, nil
}

func (c Config) SnapshotAge() (time.Duration, error) {
	if c.MaxSnapshotAge == "" {
		return 15 * time.Minute, nil
	}
	return positiveDuration("max_snapshot_age", c.MaxSnapshotAge)
}

// positiveDuration parses raw as a time.Duration for the named config field,
// distinguishing an unparseable value from a parsed-but-non-positive one so
// the error always shows what was actually configured.
func positiveDuration(name, raw string) (time.Duration, error) {
	duration, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s %q is not a valid duration: %w", name, raw, err)
	}
	if duration <= 0 {
		return 0, fmt.Errorf("%s %q must be positive", name, raw)
	}
	return duration, nil
}

func fraction(name string, value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1 {
		return fmt.Errorf("%s must be between 0 and 1, got %v", name, value)
	}
	return nil
}

func sortedKeys[V any](m map[string]V) string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return "none"
	}
	return strings.Join(keys, ", ")
}
