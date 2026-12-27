package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/resetreminder"
	"github.com/croutoncreations/redline/internal/store"
)

// Where an account's banked-reset settings come from.
const (
	bankedResetsFromOverride = "override"
	bankedResetsFromConfig   = "config"
	bankedResetsFromDefault  = "default"
)

type bankedResetValues struct {
	OnExpiry     string   `json:"on_expiry"`
	RedeemLead   string   `json:"redeem_lead"`
	RemindBefore []string `json:"remind_before"`
	Source       string   `json:"source"`
}

type bankedResetSettingsStatus struct {
	ProviderAccountID string `json:"provider_account_id"`
	bankedResetValues
	// Configured is what applies once the override is cleared.
	Configured bankedResetValues `json:"configured"`
	// AutomaticUnavailableReason is empty when automatic use can run.
	AutomaticAvailable         bool   `json:"automatic_available"`
	AutomaticUnavailableReason string `json:"automatic_unavailable_reason,omitempty"`
	// RemindersEnabled is false when reset.expiring notifications are off,
	// so choosing reminders would send nothing.
	RemindersEnabled bool `json:"reminders_enabled"`
}

// supportsBankedResets matches the providers redemption supports.
func supportsBankedResets(provider config.Provider) bool {
	name := strings.ToLower(strings.TrimSpace(provider.Provider))
	return name == "claude" || name == "codex"
}

// effectiveBankedResets returns provider with the account's saved override, if
// any, in place of the config file's banked_resets, and where the values came
// from. Redemption, reminders and scheduling must all read them through here.
// An override saved for another login location is ignored: an account that reuses an ID
// must not inherit permission to spend resets.
func (s *Server) effectiveBankedResets(ctx context.Context, providerID string, provider config.Provider) (config.Provider, string, error) {
	saved, err := s.store.BankedResetSettings(ctx, providerID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && saved.Login != config.MeteringIdentity(provider)) {
		configured := provider.BankedResets
		if configured.OnExpiry == "" && configured.RedeemLead == "" && configured.RemindBefore == nil {
			return provider, bankedResetsFromDefault, nil
		}
		return provider, bankedResetsFromConfig, nil
	}
	if err != nil {
		return config.Provider{}, "", err
	}
	provider.BankedResets = config.BankedResets{
		OnExpiry: saved.OnExpiry, RedeemLead: saved.RedeemLead, RemindBefore: saved.RemindBefore,
	}
	return provider, bankedResetsFromOverride, nil
}

func describeBankedResets(provider config.Provider, source string) bankedResetValues {
	values := bankedResetValues{
		OnExpiry: provider.BankedResetOnExpiry(), Source: source,
		RedeemLead: resetreminder.FormatDuration(provider.BankedResetRedeemLead()), RemindBefore: []string{},
	}
	for _, lead := range provider.BankedResetRemindBefore() {
		values.RemindBefore = append(values.RemindBefore, resetreminder.FormatDuration(lead))
	}
	return values
}

// automaticRedemptionUnavailable explains why automatic redemption can never
// run for an account, or returns "". Demo mode never redeems anything, but it
// shows the setting as a normal setup would, so its idle monitor is ignored.
func (s *Server) automaticRedemptionUnavailable(provider config.Provider) string {
	if !s.cfg().UsageMonitor.Enabled && !s.redemptionDisabled {
		return "The usage monitor is off. Set usage_monitor.enabled: true in the config file and restart Redline."
	}
	if provider.EffectiveUsageSource() == "openusage" {
		return "This account's usage comes from OpenUsage, which doesn't identify individual resets."
	}
	if err := s.redemptionAccountError(provider); err != nil {
		return strings.TrimPrefix(err.Error(), store.ErrConflict.Error()+": ")
	}
	return ""
}

func (s *Server) resetRemindersEnabled() bool {
	return s.cfg().Notifications.Enabled && s.cfg().NotificationEvents()[domain.EventResetExpiring]
}

func (s *Server) bankedResetSettingsStatus(ctx context.Context, providerID string) (bankedResetSettingsStatus, error) {
	configured := s.cfg().Providers[providerID]
	effective, source, err := s.effectiveBankedResets(ctx, providerID, configured)
	if err != nil {
		return bankedResetSettingsStatus{}, err
	}
	fallback := bankedResetsFromConfig
	if b := configured.BankedResets; b.OnExpiry == "" && b.RedeemLead == "" && b.RemindBefore == nil {
		fallback = bankedResetsFromDefault
	}
	reason := s.automaticRedemptionUnavailable(configured)
	return bankedResetSettingsStatus{
		ProviderAccountID: providerID, bankedResetValues: describeBankedResets(effective, source),
		Configured:         describeBankedResets(configured, fallback),
		AutomaticAvailable: reason == "", AutomaticUnavailableReason: reason,
		RemindersEnabled: s.resetRemindersEnabled(),
	}, nil
}

// mayChangeBankedResetSettings guards the settings as strictly as redemption
// itself, since turning on automatic use spends resets later. The dashboard
// opened on this machine holds a device session, but one made with the owner
// token, so it counts; a paired device needs allow_reset_redemption. The
// marked session is the credential. The loopback check only keeps it from
// being used through a trusted host; relayed requests also arrive on loopback.
func (s *Server) mayChangeBankedResetSettings(r *http.Request) (bool, error) {
	// Demo mode has no API token and never redeems.
	if s.redemptionDisabled {
		return true, nil
	}
	p := requestPrincipal(r)
	if p.owner {
		return true, nil
	}
	if !p.valid() {
		return false, nil
	}
	if s.cfg().API.PairedDevices.AllowResetRedemption {
		return true, nil
	}
	if p.deviceID == "" || !loopbackHost(r.Host) {
		return false, nil
	}
	return s.store.IsLocalDashboardSession(r.Context(), p.deviceID)
}

const bankedResetSettingsForbidden = "changing banked reset settings requires the dashboard on the computer running Redline, " +
	"opened from the Mac app or with `redline dashboard`; paired devices need api.paired_devices.allow_reset_redemption: true"

// bankedResetAccount writes an error and returns false unless the request
// names a configured account that can hold banked resets.
func (s *Server) bankedResetAccount(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("provider")
	provider, ok := s.cfg().Providers[id]
	if !ok {
		writeJSON(w, http.StatusNotFound, problem{Error: "provider is not configured"})
		return "", false
	}
	if !supportsBankedResets(provider) {
		writeJSON(w, http.StatusBadRequest, problem{Error: "banked resets are only supported for Claude and Codex accounts"})
		return "", false
	}
	return id, true
}

func (s *Server) writeBankedResetSettings(w http.ResponseWriter, r *http.Request, id string) {
	status, err := s.bankedResetSettingsStatus(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	editable, err := s.mayChangeBankedResetSettings(r)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		bankedResetSettingsStatus
		Editable bool `json:"editable"`
	}{status, editable})
}

func (s *Server) bankedResetSettings(w http.ResponseWriter, r *http.Request) {
	if id, ok := s.bankedResetAccount(w, r); ok {
		s.writeBankedResetSettings(w, r, id)
	}
}

// authorizeBankedResetChange writes 403 and returns false for a caller that
// may not change these settings.
func (s *Server) authorizeBankedResetChange(w http.ResponseWriter, r *http.Request) bool {
	allowed, err := s.mayChangeBankedResetSettings(r)
	if err != nil {
		writeError(w, err)
		return false
	}
	if !allowed {
		writeJSON(w, http.StatusForbidden, problem{Error: bankedResetSettingsForbidden})
	}
	return allowed
}

func (s *Server) updateBankedResetSettings(w http.ResponseWriter, r *http.Request) {
	before := s.live.Load()
	if !s.authorizeBankedResetChange(w, r) {
		return
	}
	id, ok := s.bankedResetAccount(w, r)
	if !ok {
		return
	}
	var body struct {
		OnExpiry     string    `json:"on_expiry"`
		RedeemLead   string    `json:"redeem_lead"`
		RemindBefore *[]string `json:"remind_before"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if body.OnExpiry == "" || body.RedeemLead == "" || body.RemindBefore == nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: "on_expiry, redeem_lead and remind_before are required"})
		return
	}
	// Serialize the write with removal, but never hold the lock while
	// reading a request body. The ID could now name a new account.
	accountsMu.Lock()
	defer accountsMu.Unlock()
	if before != s.live.Load() {
		writeJSON(w, http.StatusConflict, problem{Error: "accounts changed, reload and try again"})
		return
	}
	provider := s.cfg().Providers[id]
	if body.OnExpiry == "redeem" {
		if reason := s.automaticRedemptionUnavailable(provider); reason != "" {
			writeJSON(w, http.StatusConflict, problem{Error: "automatic use is unavailable for this account: " + reason})
			return
		}
	}
	provider.BankedResets = config.BankedResets{
		OnExpiry: body.OnExpiry, RedeemLead: daysToHours(body.RedeemLead), RemindBefore: make([]string, 0, len(*body.RemindBefore)),
	}
	for _, lead := range *body.RemindBefore {
		provider.BankedResets.RemindBefore = append(provider.BankedResets.RemindBefore, daysToHours(lead))
	}
	if err := provider.ValidateBankedResets(s.cfg().UsageMonitor.Enabled || s.redemptionDisabled); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	values := describeBankedResets(provider, bankedResetsFromOverride)
	if err := s.store.SaveBankedResetSettings(r.Context(), store.BankedResetSettings{
		ProviderAccountID: id, Login: config.MeteringIdentity(provider), OnExpiry: values.OnExpiry, RedeemLead: values.RedeemLead,
		RemindBefore: values.RemindBefore, UpdatedAt: s.now(),
	}); err != nil {
		writeError(w, err)
		return
	}
	s.writeBankedResetSettings(w, r, id)
}

func (s *Server) clearBankedResetSettings(w http.ResponseWriter, r *http.Request) {
	accountsMu.Lock()
	defer accountsMu.Unlock()
	if !s.authorizeBankedResetChange(w, r) {
		return
	}
	id, ok := s.bankedResetAccount(w, r)
	if !ok {
		return
	}
	if err := s.store.ClearBankedResetSettings(r.Context(), id); err != nil {
		writeError(w, err)
		return
	}
	s.writeBankedResetSettings(w, r, id)
}

// daysToHours rewrites "2d", which job intervals accept, as "48h". Anything
// else is returned as is for the config rules to judge.
func daysToHours(raw string) string {
	raw = strings.TrimSpace(raw)
	if !strings.HasSuffix(raw, "d") {
		return raw
	}
	duration, err := parseDuration(raw)
	if err != nil {
		return raw
	}
	return resetreminder.FormatDuration(duration)
}
