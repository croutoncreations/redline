package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
)

func TestLoadPairedDevicesResetRedemption(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.API.PairedDevices.AllowResetRedemption {
		t.Fatal("paired reset redemption must default off")
	}
	configured := strings.Replace(validConfig, "active_policy: standard", "active_policy: standard\napi:\n  paired_devices:\n    allow_reset_redemption: true", 1)
	cfg, err = config.Load(writeConfig(t, configured))
	if err != nil || !cfg.API.PairedDevices.AllowResetRedemption || len(cfg.Warnings) != 0 {
		t.Fatalf("paired config=%+v warnings=%v err=%v", cfg.API.PairedDevices, cfg.Warnings, err)
	}
}

func TestLoadParsesTrustedAPIHosts(t *testing.T) {
	configured := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
api:
  trusted_hosts:
    - macbook.example.ts.net`, 1)
	cfg, err := config.Load(writeConfig(t, configured))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.API.TrustedHosts) != 1 || cfg.API.TrustedHosts[0] != "macbook.example.ts.net" {
		t.Fatalf("trusted hosts = %#v", cfg.API.TrustedHosts)
	}
}

// The .ts.net restriction exists because Tailscale was the only transport, and
// a trusted host that anyone can resolve would otherwise be a way in. The relay
// adds a second transport, so the restriction has to relax -- but only for a
// user who has explicitly turned remote access on. Someone who never enables
// the relay must be left exactly where they were.
func TestNonTailscaleTrustedHostsRequireRemoteAccess(t *testing.T) {
	withRelay := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
api:
  trusted_hosts:
    - redline-relay.example.com
relay:
  enabled: true
  url: https://redline-relay.example.com`, 1)
	if _, err := config.Load(writeConfig(t, withRelay)); err != nil {
		t.Fatalf("a non-Tailscale host should be allowed once the relay is on: %v", err)
	}

	withoutRelay := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
api:
  trusted_hosts:
    - redline-relay.example.com`, 1)
	if _, err := config.Load(writeConfig(t, withoutRelay)); err == nil {
		t.Fatal("a non-Tailscale trusted host must be refused while remote access is off")
	}
}

// Relaxing the rule must not mean abandoning it: the host still has to be a
// plausible name, so a typo or an injected value is still caught.
func TestRelaxedTrustedHostsAreStillValidated(t *testing.T) {
	for _, host := range []string{
		"*.example.com", "user@example.com",
		"exa mple.com", "-example.com", ".example.com", "example..com",
		"192.0.2.1", "localhost", "http://example.com",
		// A port must be a port.
		"example.com:", "example.com:abc", "example.com:0", "example.com:70000",
		"example.com:443:8443",
	} {
		configured := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
api:
  trusted_hosts:
    - `+host+`
relay:
  enabled: true
  url: https://redline-relay.example.com`, 1)
		if _, err := config.Load(writeConfig(t, configured)); err == nil {
			t.Fatalf("accepted an invalid trusted host %q even with the relay on", host)
		}
	}
}

// A trusted host may say which port the phone should use.
//
// Tailscale Serve commonly fronts on 8443 rather than 443, and the service is
// what composes the pairing code, so it has to know. Without this the CLI
// needed --port on every run and the menu bar quietly guessed 8443 -- a QR
// built for the wrong port is a phone that cannot connect with nothing on
// screen to say why. The host-matching side already ignored a port, so this
// only widens what the validator lets through.
func TestTrustedHostsMayCarryAPort(t *testing.T) {
	for _, host := range []string{
		"macbook.example.ts.net:8443",
		"macbook.example.ts.net:443",
		"macbook.example.ts.net",
	} {
		configured := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
api:
  trusted_hosts:
    - `+host, 1)
		cfg, err := config.Load(writeConfig(t, configured))
		if err != nil {
			t.Fatalf("refused trusted host %q: %v", host, err)
		}
		if len(cfg.API.TrustedHosts) != 1 || cfg.API.TrustedHosts[0] != host {
			t.Fatalf("trusted host %q was not kept verbatim: %v", host, cfg.API.TrustedHosts)
		}
	}
}

// Enabling the relay without a usable address, or with one that would expose
// the connection, must fail loudly at load rather than at first use.
func TestRelayURLIsValidated(t *testing.T) {
	for _, relayBlock := range []string{
		"relay:\n  enabled: true\n  url: http://relay.example.com",
		"relay:\n  enabled: true\n  url: ws://relay.example.com",
		"relay:\n  enabled: true\n  url: https://192.0.2.1",
		"relay:\n  enabled: true\n  url: https://relay",
		"relay:\n  enabled: true\n  url: not-a-url",
	} {
		configured := strings.Replace(validConfig, "active_policy: standard",
			"active_policy: standard\n"+strings.ReplaceAll(relayBlock, "\\n", "\n"), 1)
		if _, err := config.Load(writeConfig(t, configured)); err == nil {
			t.Fatalf("accepted a bad relay config:\n%s", relayBlock)
		}
	}
}

func TestLoadRejectsInvalidTrustedAPIHosts(t *testing.T) {
	for _, host := range []string{
		"https://macbook.example.ts.net", "*.example.ts.net", "",
		"mac book.example.ts.net", "user@example.ts.net", `macbook\\name.example.ts.net`,
		".example.ts.net", "macbook..example.ts.net", "example.ts.net.", "-macbook.example.ts.net",
		"100.101.102.103", "redline.example.com",
	} {
		t.Run(host, func(t *testing.T) {
			configured := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
api:
  trusted_hosts:
    - "`+host+`"`, 1)
			if _, err := config.Load(writeConfig(t, configured)); err == nil {
				t.Fatalf("expected trusted host %q to be rejected", host)
			}
		})
	}
}

func TestSchedulerIntervalDefaultsToFiveMinutes(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatal(err)
	}
	interval, err := cfg.SchedulerInterval()
	if err != nil {
		t.Fatal(err)
	}
	if interval != 5*time.Minute || cfg.Scheduler.Enabled {
		t.Fatalf("scheduler = %#v interval=%s", cfg.Scheduler, interval)
	}
}

func TestLoadTreatsUnknownKeysAsWarnings(t *testing.T) {
	configured := validConfig + `
future_section:
  enabled: true
  url: https://example.invalid
scheduler:
  enabled: false
  poll_interval: 5m
  future_option: 42
`
	cfg, err := config.Load(writeConfig(t, configured))
	if err != nil {
		t.Fatalf("unknown keys must not be fatal: %v", err)
	}
	if len(cfg.Warnings) != 2 {
		t.Fatalf("warnings = %q, want one per unknown key", cfg.Warnings)
	}
	joined := strings.Join(cfg.Warnings, "\n")
	for _, key := range []string{"future_section", "future_option"} {
		if !strings.Contains(joined, "field "+key+" not found") {
			t.Fatalf("warnings %q do not mention %q", cfg.Warnings, key)
		}
	}
	if cfg.ActivePolicy != "standard" || cfg.Scheduler.Enabled {
		t.Fatalf("known fields were not decoded alongside warnings: %#v", cfg)
	}
}

func TestLoadKeepsTypeErrorsFatal(t *testing.T) {
	configured := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
scheduler:
  enabled: definitely`, 1)
	_, err := config.Load(writeConfig(t, configured))
	if err == nil || !strings.Contains(err.Error(), "into bool") {
		t.Fatalf("type mismatch must stay fatal, got err=%v", err)
	}
}

func TestLoadKeepsMixedUnknownAndTypeErrorsFatal(t *testing.T) {
	configured := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
relay:
  enabled: true
scheduler:
  enabled: definitely`, 1)
	_, err := config.Load(writeConfig(t, configured))
	if err == nil || !strings.Contains(err.Error(), "into bool") {
		t.Fatalf("a type error alongside an unknown key must stay fatal, got err=%v", err)
	}
}

func TestLoadHasNoWarningsForCleanConfig(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Warnings) != 0 {
		t.Fatalf("unexpected warnings for a clean config: %q", cfg.Warnings)
	}
}

func TestLoadParsesAutomaticScheduler(t *testing.T) {
	configured := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
scheduler:
  enabled: true
  poll_interval: 90s`, 1)
	cfg, err := config.Load(writeConfig(t, configured))
	if err != nil {
		t.Fatal(err)
	}
	interval, err := cfg.SchedulerInterval()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Scheduler.Enabled || interval != 90*time.Second {
		t.Fatalf("scheduler = %#v interval=%s", cfg.Scheduler, interval)
	}
}

func TestLoadRejectsInvalidSchedulerInterval(t *testing.T) {
	configured := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
scheduler:
  enabled: true
  poll_interval: immediately`, 1)
	_, err := config.Load(writeConfig(t, configured))
	if err == nil {
		t.Fatal("expected invalid scheduler interval")
	}
	for _, want := range []string{"scheduler poll_interval", `"immediately"`} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
		}
	}
}

func TestUsageMonitorDefaultsAndValidatesInterval(t *testing.T) {
	cfg := config.Config{UsageMonitor: config.UsageMonitor{}}
	if got, err := cfg.UsageMonitorInterval(); err != nil || got != 5*time.Minute {
		t.Fatalf("default interval=%s err=%v", got, err)
	}
	cfg.UsageMonitor.PollInterval = "nope"
	if _, err := cfg.UsageMonitorInterval(); err == nil {
		t.Fatal("expected invalid usage monitor interval")
	}
}

func TestUsageMonitorEnabledWithoutGatepostDatabase(t *testing.T) {
	configured := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
usage_monitor:
  enabled: true
  poll_interval: 5m`, 1)
	cfg, err := config.Load(writeConfig(t, configured))
	if err != nil {
		t.Fatalf("expected usage_monitor to be valid without gatepost_database: %v", err)
	}
	if cfg.UsageMonitor.GatepostDatabase != "" {
		t.Fatalf("gatepost_database = %q, want empty", cfg.UsageMonitor.GatepostDatabase)
	}
}

func TestNotificationsAreDisabledByDefault(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Notifications.Enabled || cfg.NotificationTimeout() != 30*time.Second {
		t.Fatalf("notifications = %#v timeout=%s", cfg.Notifications, cfg.NotificationTimeout())
	}
	if !cfg.NotificationEvents()[domain.EventRunStarted] {
		t.Fatalf("default events = %#v", cfg.NotificationEvents())
	}
}

func TestLoadParsesNotificationCommandAndEvents(t *testing.T) {
	configured := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
notifications:
  enabled: true
  command: ./scripts/notify
  timeout: 10s
  events: [run.completed, scheduler.error]`, 1)
	cfg, err := config.Load(writeConfig(t, configured))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Notifications.Enabled || cfg.Notifications.Command != "./scripts/notify" ||
		cfg.NotificationTimeout() != 10*time.Second || len(cfg.Notifications.Events) != 2 {
		t.Fatalf("notifications = %#v", cfg.Notifications)
	}
}

func TestEnabledNotificationsAllowRecordOnlyAndRequireKnownEvents(t *testing.T) {
	missingCommand := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
notifications:
  enabled: true
  events: [run.completed]`, 1)
	if _, err := config.Load(writeConfig(t, missingCommand)); err != nil {
		t.Fatalf("record-only notifications: %v", err)
	}
	unknownEvent := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
notifications:
  enabled: true
  command: notify
  events: [task.exploded]`, 1)
	if _, err := config.Load(writeConfig(t, unknownEvent)); err == nil {
		t.Fatal("expected unknown event error")
	}
}

func TestUnknownNotificationEventErrorListsEveryAcceptedEvent(t *testing.T) {
	unknownEvent := strings.Replace(validConfig, "active_policy: standard", `active_policy: standard
notifications:
  events: [account.needs_signin]`, 1)
	_, err := config.Load(writeConfig(t, unknownEvent))
	if err == nil {
		t.Fatal("expected unknown event error")
	}
	for _, event := range []string{
		domain.EventRunStarted, domain.EventRunCompleted, domain.EventRunFailed, domain.EventSchedulerError,
		domain.EventPrimerFailed, domain.EventResetAnnounced, domain.EventResetExpiring, domain.EventResetRedeemed,
		domain.EventResetRedeemFailed, domain.EventFiresaleStarted, domain.EventFiresaleEnded,
		domain.EventAccountNeedsLogin, domain.EventAccountSessionKeyNeeded,
	} {
		if !strings.Contains(err.Error(), event) {
			t.Errorf("error does not list accepted event %q: %v", event, err)
		}
	}
}

func TestLoadWarnsAboutMisspelledFields(t *testing.T) {
	// A typo in a known key is indistinguishable from a key from another
	// version, so it loads with a warning rather than failing. The typo'd
	// field keeps its zero value, which validation may still reject.
	path := writeConfig(t, strings.Replace(validConfig, "rolling_reserve", "rolling_resrve", 1))
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("misspelled key must load with a warning, got err=%v", err)
	}
	if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], "rolling_resrve") {
		t.Fatalf("warnings = %q, want one naming rolling_resrve", cfg.Warnings)
	}
}

func TestUsageSourceDefaultsToAutoAndAllowsNativeWithoutOpenUsageURL(t *testing.T) {
	configured := strings.Replace(validConfig, "    openusage_url: http://127.0.0.1:6736\n", "    usage_source: native\n", 1)
	cfg, err := config.Load(writeConfig(t, configured))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers["codex-main"].EffectiveUsageSource() != "native" ||
		(config.Provider{}).EffectiveUsageSource() != "auto" {
		t.Fatalf("providers=%#v", cfg.Providers)
	}
}

func TestExplicitOpenUsageSourceRequiresURL(t *testing.T) {
	configured := strings.Replace(validConfig, "    openusage_url: http://127.0.0.1:6736\n", "    usage_source: openusage\n", 1)
	if _, err := config.Load(writeConfig(t, configured)); err == nil {
		t.Fatal("expected explicit OpenUsage URL error")
	}
}

func TestLoadRejectsUnknownUsageSource(t *testing.T) {
	configured := strings.Replace(validConfig, "    openusage_url: http://127.0.0.1:6736", "    usage_source: random\n    openusage_url: http://127.0.0.1:6736", 1)
	if _, err := config.Load(writeConfig(t, configured)); err == nil {
		t.Fatal("expected invalid usage source error")
	}
}

func TestLoadRejectsInvalidFractions(t *testing.T) {
	path := writeConfig(t, strings.Replace(validConfig, "window_weekly_cost: 0.10", "window_weekly_cost: 1.10", 1))
	_, err := config.Load(path)
	if err == nil {
		t.Fatal("expected invalid-fraction error")
	}
	for _, want := range []string{path, "window_weekly_cost", "1.1"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
		}
	}
}

func TestSnapshotAgeDefaultsToFifteenMinutes(t *testing.T) {
	path := writeConfig(t, strings.Replace(validConfig, "max_snapshot_age: 15m\n", "", 1))
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.SnapshotAge()
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "15m0s" {
		t.Fatalf("age = %s", got)
	}
}

func TestLoadParsesPaceThresholds(t *testing.T) {
	withThreshold := strings.Replace(validConfig, "    rolling_reserve: 0.25", `    rolling_reserve: 0.25
    pace_thresholds:
      - time_remaining: 72h
        min_weekly_remaining: 0.50`, 1)
	cfg, err := config.Load(writeConfig(t, withThreshold))
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.Policies["standard"].DecisionThresholds()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].TimeRemaining.Hours() != 72 || got[0].MinWeeklyRemaining != 0.50 {
		t.Fatalf("thresholds = %#v", got)
	}
}

func TestLoadWarnsWhenPolicyCannotRunWeeklyOnlyAccounts(t *testing.T) {
	configured := validConfig + `  overflow-only:
    trigger_margin: 0.02
    rolling_reserve: 0.25
  gap-only:
    trigger_margin: 0.02
    rolling_reserve: 0.25
    pace_gap_trigger: 0.30
  weekly-only:
    trigger_margin: 0.02
    rolling_reserve: 0.25
    weekly_only_pace_thresholds:
      - { time_remaining: 6h, min_weekly_remaining: 0.05 }
`
	cfg, err := config.Load(writeConfig(t, configured))
	if err != nil {
		t.Fatalf("a policy without pace triggers must load, not fail: %v", err)
	}
	if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], `policy "overflow-only"`) ||
		!strings.Contains(cfg.Warnings[0], "five-hour window") {
		t.Fatalf("warnings = %q, want one for overflow-only", cfg.Warnings)
	}
	got, err := cfg.Policies["weekly-only"].WeeklyOnlyDecisionThresholds()
	if err != nil || len(got) != 1 || got[0].TimeRemaining != 6*time.Hour || got[0].MinWeeklyRemaining != .05 {
		t.Fatalf("weekly-only thresholds = %#v err=%v", got, err)
	}
}

func TestLoadRejectsInvalidWeeklyOnlyPaceThreshold(t *testing.T) {
	configured := strings.Replace(validConfig, "time_remaining: 6h", "time_remaining: 0s", 1)
	if _, err := config.Load(writeConfig(t, configured)); err == nil || !strings.Contains(err.Error(), "weekly_only_pace_thresholds[0]") {
		t.Fatalf("err = %v, want weekly_only_pace_thresholds error", err)
	}
}

// The shipped example config must load cleanly, with no policy warnings, and
// give the late policy weekly-only thresholds that scale with time left.
func TestExampleConfigLateWeeklyOnlyThresholds(t *testing.T) {
	cfg, err := config.Load(filepath.Join("..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Warnings) != 0 {
		t.Fatalf("example config warnings = %q", cfg.Warnings)
	}
	late, err := cfg.Policies["late"].WeeklyOnlyDecisionThresholds()
	if err != nil || len(late) == 0 {
		t.Fatalf("late weekly-only thresholds = %#v err=%v", late, err)
	}
	week := (7 * 24 * time.Hour).Seconds()
	for i, threshold := range late {
		ratio := threshold.MinWeeklyRemaining / (threshold.TimeRemaining.Seconds() / week)
		if ratio < 1 || ratio > 2 {
			t.Fatalf("threshold %d %#v asks for %.2fx the share of the week left; keep it between 1x and 2x", i, threshold, ratio)
		}
		if i > 0 && (threshold.TimeRemaining >= late[i-1].TimeRemaining || threshold.MinWeeklyRemaining >= late[i-1].MinWeeklyRemaining) {
			t.Fatalf("thresholds must narrow toward the reset: %#v", late)
		}
	}
	for name, policy := range cfg.Policies {
		if name != "late" && len(policy.WeeklyOnlyPaceThresholds) != 0 {
			t.Fatalf("only late needs weekly-only thresholds; %q has %#v", name, policy.WeeklyOnlyPaceThresholds)
		}
	}
}

func TestLoadParsesPolicyPaceGapTrigger(t *testing.T) {
	withTrigger := strings.Replace(validConfig, "    rolling_reserve: 0.25", `    rolling_reserve: 0.25
    pace_gap_trigger: 0.30`, 1)
	cfg, err := config.Load(writeConfig(t, withTrigger))
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.Policies["standard"].PaceGapTrigger
	if got == nil || *got != 0.30 {
		t.Fatalf("pace gap trigger = %#v", got)
	}
}

func TestLoadRejectsInvalidPolicyPaceGapTrigger(t *testing.T) {
	withTrigger := strings.Replace(validConfig, "    rolling_reserve: 0.25", `    rolling_reserve: 0.25
    pace_gap_trigger: 1.10`, 1)
	if _, err := config.Load(writeConfig(t, withTrigger)); err == nil {
		t.Fatal("expected invalid pace gap trigger error")
	}
}

func TestLoadRejectsInvalidPaceThreshold(t *testing.T) {
	withThreshold := strings.Replace(validConfig, "    rolling_reserve: 0.25", `    rolling_reserve: 0.25
    pace_thresholds:
      - time_remaining: 72h
        min_weekly_remaining: 0.50
      - time_remaining: never
        min_weekly_remaining: 0.50`, 1)
	_, err := config.Load(writeConfig(t, withThreshold))
	if err == nil {
		t.Fatal("expected invalid pace threshold error")
	}
	for _, want := range []string{`policy "standard"`, "pace_thresholds[1] time_remaining", `"never"`} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
		}
	}
}

func TestClaudeModelRoutingDistinguishesFableFromAccountOnlyModels(t *testing.T) {
	provider := config.Provider{Provider: "claude"}
	for _, model := range []string{"fable", "claude-fable-5", "claude-fable-latest"} {
		group, routing, err := provider.ResolveModelGroup(model, "")
		if err != nil || group != "fable" || routing != "alias" {
			t.Fatalf("model %q group=%q routing=%q err=%v", model, group, routing, err)
		}
	}
	for _, model := range []string{"haiku", "sonnet", "opus", "claude-opus-4-8"} {
		group, routing, err := provider.ResolveModelGroup(model, "")
		if err != nil || group != "" || routing != "account_only_unmatched" {
			t.Fatalf("model %q group=%q routing=%q err=%v", model, group, routing, err)
		}
	}
}

// Spark has its own short and weekly allowances. A profile naming the Spark
// model must route through that budget group without every user having to
// repeat a model_groups stanza; otherwise Redline can see the allowance but
// will never protect it.
func TestCodexModelRoutingRecognisesSparkByDefault(t *testing.T) {
	provider := config.Provider{Provider: "codex"}
	for _, model := range []string{"spark", "gpt-5.3-codex-spark", "openai-codex/gpt-5.3-codex-spark"} {
		group, routing, err := provider.ResolveModelGroup(model, "")
		if err != nil || group != "spark" || routing != "alias" {
			t.Fatalf("model %q group=%q routing=%q err=%v", model, group, routing, err)
		}
	}
}

func TestClaudeModelRoutingAcceptsProviderQualifiedPiModel(t *testing.T) {
	provider := config.Provider{Provider: "claude"}
	group, routing, err := provider.ResolveModelGroup("anthropic-cli/claude-fable-5", "")
	if err != nil {
		t.Fatal(err)
	}
	if group != "fable" || routing != "alias" {
		t.Fatalf("group=%q routing=%q", group, routing)
	}
}

// A Fable ID that no alias names still belongs to the Fable pool, unless the
// configuration gives that ID to another group.
func TestClaudeModelRoutingKeepsUnlistedFableIDsInTheFableGroup(t *testing.T) {
	provider := config.Provider{Provider: "claude"}
	for _, model := range []string{"claude-fable-5-2", "Claude-Fable-5-20260701", "claude-fable-5[1m]"} {
		group, routing, err := provider.ResolveModelGroup(model, "")
		if err != nil || group != "fable" || routing != "model_family" {
			t.Fatalf("model %q group=%q routing=%q err=%v", model, group, routing, err)
		}
	}
	provider.ModelGroups = map[string]config.ModelGroup{"next": {Aliases: []string{"claude-fable-6"}}}
	group, routing, err := provider.ResolveModelGroup("claude-fable-6", "")
	if err != nil || group != "next" || routing != "alias" {
		t.Fatalf("configured alias: group=%q routing=%q err=%v", group, routing, err)
	}
}

func TestExplicitBudgetModelGroupMustExist(t *testing.T) {
	provider := config.Provider{Provider: "claude"}
	if _, _, err := provider.ResolveModelGroup("custom", "missing"); err == nil {
		t.Fatal("expected unknown explicit model group error")
	}
}

func TestEffectiveModelGroupsCanonicalizesRequiredAllowanceRoles(t *testing.T) {
	provider := config.Provider{Provider: "codex", ModelGroups: map[string]config.ModelGroup{
		"spark": {Aliases: []string{"spark"}, RequiredAllowanceRoles: []string{" Short ", "WEEKLY"}},
	}}
	roles := provider.EffectiveModelGroups()["spark"].RequiredAllowanceRoles
	if strings.Join(roles, ",") != "short,weekly" {
		t.Fatalf("roles = %#v, want canonical roles", roles)
	}
	if got := provider.ModelGroups["spark"].RequiredAllowanceRoles[0]; got != " Short " {
		t.Fatalf("read-like accessor mutated source configuration to %q", got)
	}
}

func TestLoadRejectsUnknownRequiredAllowanceRole(t *testing.T) {
	configured := strings.Replace(validConfig, "    window_weekly_cost: 0.10", `    window_weekly_cost: 0.10
    model_groups:
      spark:
        aliases: [spark]
        required_allowance_roles: [short, yearly]`, 1)
	if _, err := config.Load(writeConfig(t, configured)); err == nil || !strings.Contains(err.Error(), "yearly") {
		t.Fatalf("expected unknown allowance role error, got %v", err)
	}
}

func TestLoadRejectsAliasesSharedAcrossModelGroups(t *testing.T) {
	configured := strings.Replace(validConfig, "    window_weekly_cost: 0.10", `    window_weekly_cost: 0.10
    model_groups:
      first: { aliases: [same] }
      second: { aliases: [SAME] }`, 1)
	if _, err := config.Load(writeConfig(t, configured)); err == nil {
		t.Fatal("expected duplicate model alias error")
	}
}

func TestLoadAcceptsProviderSpecificPolicy(t *testing.T) {
	configured := strings.Replace(validConfig, "    window_weekly_cost: 0.10", `    window_weekly_cost: 0.10
    policy: early`, 1)
	configured = strings.Replace(configured, "policies:\n  standard:", `policies:
  early:
    trigger_margin: 0.01
    rolling_reserve: 0.10
  standard:`, 1)
	cfg, err := config.Load(writeConfig(t, configured))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers["codex-main"].Policy != "early" {
		t.Fatalf("provider = %#v", cfg.Providers["codex-main"])
	}
}

func TestLoadRejectsUnknownProviderSpecificPolicy(t *testing.T) {
	configured := strings.Replace(validConfig, "    window_weekly_cost: 0.10", `    window_weekly_cost: 0.10
    policy: missing`, 1)
	if _, err := config.Load(writeConfig(t, configured)); err == nil ||
		!strings.Contains(err.Error(), `policy "missing" is not defined`) {
		t.Fatalf("error = %v", err)
	}
}

func TestProviderConcurrencyDefaultsAndValidation(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatal(err)
	}
	provider := cfg.Providers["codex-main"]
	if provider.EffectiveMaxConcurrentRuns() != 1 || len(provider.PoolConcurrency) != 0 {
		t.Fatalf("provider = %#v", provider)
	}

	configured := strings.Replace(validConfig, "    window_weekly_cost: 0.10", `    window_weekly_cost: 0.10
    max_concurrent_runs: 3
    pool_concurrency:
      weekly: 2
      model:fable:weekly: 1`, 1)
	cfg, err = config.Load(writeConfig(t, configured))
	if err != nil {
		t.Fatal(err)
	}
	provider = cfg.Providers["codex-main"]
	if provider.EffectiveMaxConcurrentRuns() != 3 || provider.PoolConcurrency["weekly"] != 2 ||
		provider.PoolConcurrency["model:fable:weekly"] != 1 {
		t.Fatalf("provider = %#v", provider)
	}

	for _, invalid := range []string{
		"    max_concurrent_runs: -1\n",
		"    pool_concurrency: {weekly: 0}\n",
		"    pool_concurrency: {'': 1}\n",
	} {
		candidate := strings.Replace(validConfig, "    window_weekly_cost: 0.10\n",
			"    window_weekly_cost: 0.10\n"+invalid, 1)
		if _, err := config.Load(writeConfig(t, candidate)); err == nil {
			t.Fatalf("expected invalid concurrency error for %q", invalid)
		}
	}
}

func TestLoadValidationErrorsIncludeConfigPath(t *testing.T) {
	path := writeConfig(t, strings.Replace(validConfig, "database: redline.db\n", "", 1))
	_, err := config.Load(path)
	if err == nil {
		t.Fatal("expected missing-database error")
	}
	if !strings.Contains(err.Error(), path) {
		t.Fatalf("error = %q, want it to contain config path %q", err.Error(), path)
	}
}

func TestLoadRejectsNegativeMaxConcurrentRuns(t *testing.T) {
	configured := strings.Replace(validConfig, "    window_weekly_cost: 0.10", `    window_weekly_cost: 0.10
    max_concurrent_runs: -2`, 1)
	_, err := config.Load(writeConfig(t, configured))
	if err == nil {
		t.Fatal("expected negative max_concurrent_runs error")
	}
	for _, want := range []string{`provider "codex-main"`, "max_concurrent_runs", "-2"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
		}
	}
}

const validConfig = `
database: redline.db
active_policy: standard
max_snapshot_age: 15m
providers:
  codex-main:
    provider: codex
    openusage_url: http://127.0.0.1:6736
    window_weekly_cost: 0.10
policies:
  standard:
    trigger_margin: 0.02
    rolling_reserve: 0.25
    weekly_only_pace_thresholds:
      - { time_remaining: 6h, min_weekly_remaining: 0.05 }
`

func writeConfig(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCursorUsageDefaultsOffAndInheritsOpenUsageURL(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatal(err)
	}
	if source, explicit := cfg.CursorUsage.EffectiveSource(); source != "off" || explicit {
		t.Fatalf("source=%q explicit=%v", source, explicit)
	}
	if got := cfg.CursorOpenUsageURL(); got != "http://127.0.0.1:6736" {
		t.Fatalf("openusage url = %q", got)
	}
	configured, err := config.Load(writeConfig(t, validConfig+`cursor_usage:
  source: Auto
  openusage_url: http://127.0.0.1:7000
  poll_interval: 10m
`))
	if err != nil {
		t.Fatal(err)
	}
	interval, _ := configured.CursorUsage.Interval()
	if source, explicit := configured.CursorUsage.EffectiveSource(); source != "auto" || !explicit ||
		configured.CursorOpenUsageURL() != "http://127.0.0.1:7000" || interval != 10*time.Minute {
		t.Fatalf("cursor usage = %#v", configured.CursorUsage)
	}
}

func TestCursorUsageRejectsInvalidSettings(t *testing.T) {
	for name, extra := range map[string]string{
		"unknown source":   "cursor_usage:\n  source: scrape\n",
		"too frequent":     "cursor_usage:\n  source: native\n  poll_interval: 10s\n",
		"invalid interval": "cursor_usage:\n  poll_interval: soon\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := config.Load(writeConfig(t, validConfig+extra)); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}

// A Cursor account is scheduled from its two monthly subscription pools.
// Every model draws from one: Auto and Composer from Cursor's own pool,
// anything else from Other Models. There is no account-only route.
func TestCursorProviderRoutesEveryModelToAMonthlyPool(t *testing.T) {
	configured := strings.Replace(validConfig, "providers:\n", "providers:\n  cursor-main:\n    provider: cursor\n    window_weekly_cost: 0.10\n", 1)
	cfg, err := config.Load(writeConfig(t, configured))
	if err != nil {
		t.Fatal(err)
	}
	cursor := cfg.Providers["cursor-main"]
	for model, want := range map[string]string{
		"": config.CursorModelsGroup, "auto": config.CursorModelsGroup, "default": config.CursorModelsGroup,
		"composer-2.5": config.CursorModelsGroup, "composer-2.5-fast": config.CursorModelsGroup,
		"claude-opus-5-5-high": config.CursorOtherModelsGroup, "gpt-5.6-sol-high": config.CursorOtherModelsGroup,
		"grok-4.7-high": config.CursorOtherModelsGroup,
	} {
		group, _, err := cursor.ResolveModelGroup(model, "")
		if err != nil || group != want {
			t.Errorf("model %q -> %q, %v; want %q", model, group, err, want)
		}
	}
	for _, group := range []string{config.CursorModelsGroup, config.CursorOtherModelsGroup} {
		if roles := cursor.EffectiveModelGroups()[group].RequiredAllowanceRoles; len(roles) != 1 || roles[0] != "monthly" {
			t.Errorf("%s roles = %v, want [monthly]", group, roles)
		}
	}
}

func TestExampleConfigKeepsCursorTrackingOff(t *testing.T) {
	cfg, err := config.Load(filepath.Join("..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if source, _ := cfg.CursorUsage.EffectiveSource(); source != "off" {
		t.Fatalf("example config must not read Cursor by default, source=%q", source)
	}
}

func TestLoadRecordsActualConfigurationPathForSetupInstructions(t *testing.T) {
	path := writeConfig(t, validConfig)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SourcePath != expected || cfg.ListenAddress != "" {
		t.Fatalf("source=%q listen=%q", cfg.SourcePath, cfg.ListenAddress)
	}
}

func TestLoadErrorsNameTheOffendingValue(t *testing.T) {
	cases := []struct {
		name, old, new string
		want           []string
	}{
		{"unknown active policy", "active_policy: standard", "active_policy: nope", []string{`active_policy "nope"`, "defined: standard"}},
		{"reset signals interval", "active_policy: standard", "active_policy: standard\nreset_signals:\n  poll_interval: 1m", []string{`poll_interval "1m"`, "at least 5m"}},
		{"reset signals bad duration", "active_policy: standard", "active_policy: standard\nreset_signals:\n  poll_interval: soon", []string{`poll_interval "soon"`, "not a valid duration"}},
		{"firesale mode", "active_policy: standard", "active_policy: standard\nreset_signals:\n  enabled: true\n  firesale: bogus", []string{`firesale "bogus"`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(writeConfig(t, strings.Replace(validConfig, tc.old, tc.new, 1)))
			if err == nil {
				t.Fatal("expected error")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q missing %q", err, want)
				}
			}
		})
	}
}
