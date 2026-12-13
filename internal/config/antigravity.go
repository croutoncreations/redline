package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ProviderAntigravity is Google Antigravity (a Google AI Ultra or Pro plan),
// read and run through Google's own `agy` CLI on the machine where it is
// signed in. Redline never handles a Google token and never calls
// Antigravity's endpoints itself.
const ProviderAntigravity = "antigravity"

// Antigravity meters its plan as separate model groups, each with its own
// weekly and 5-hour windows. A Redline account tracks exactly one of them,
// so the scheduler decides per group.
const (
	// AntigravityPoolGemini is "Gemini Models": Gemini 4 Neon, Carbon and
	// Hydrogen, and the Orchestrator models.
	AntigravityPoolGemini = "gemini"
	// AntigravityPoolPartner is "Claude and GPT models".
	AntigravityPoolPartner = "partner"
)

// IsAntigravity reports a provider: antigravity account.
func (p Provider) IsAntigravity() bool {
	return strings.EqualFold(strings.TrimSpace(p.Provider), ProviderAntigravity)
}

// EffectiveAntigravityPool is the account's normalized pool, or "".
func (p Provider) EffectiveAntigravityPool() string {
	return strings.ToLower(strings.TrimSpace(p.AntigravityPool))
}

// AntigravityModelPool is the pool an `agy` model id draws on, by its family
// prefix, or "" for any other id. Ids are as `agy models` lists them:
// gemini-4-neon-high, gemini-pro-orchestrator, claude-opus-5-5-medium. A
// misspelled id in the right family passes here, but agy itself refuses an
// id it does not know (the run fails with "invalid model selection") rather
// than falling back to its default, and the harness checks the model agy
// reports it started with.
func AntigravityModelPool(model string) string {
	id := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(id, "gemini-"):
		return AntigravityPoolGemini
	case strings.HasPrefix(id, "claude-"), strings.HasPrefix(id, "gpt-"):
		return AntigravityPoolPartner
	}
	return ""
}

// AgyBinary is the configured `agy` path with a leading ~ expanded, or ""
// when the CLI is to be found on PATH.
func (p Provider) AgyBinary() string {
	path := strings.TrimSpace(p.AgyPath)
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			path = filepath.Join(home, strings.TrimPrefix(path, "~"))
		}
	}
	if path == "" {
		return ""
	}
	return filepath.Clean(path)
}

// validateAntigravity checks the Antigravity-only settings, and that an
// Antigravity account carries none of the settings that name another source
// of usage: there is one source, the signed-in `agy` CLI.
func validateAntigravity(provider Provider) error {
	if !provider.IsAntigravity() {
		if strings.TrimSpace(provider.AntigravityPool) != "" {
			return fmt.Errorf("antigravity_pool is only for antigravity accounts")
		}
		if strings.TrimSpace(provider.AgyPath) != "" {
			return fmt.Errorf("agy_path is only for antigravity accounts")
		}
		return nil
	}
	// Stored snapshots and every client match the provider name exactly.
	if provider.Provider != ProviderAntigravity {
		return fmt.Errorf("provider must be written %q", ProviderAntigravity)
	}
	switch provider.EffectiveAntigravityPool() {
	case AntigravityPoolGemini, AntigravityPoolPartner:
	case "":
		return fmt.Errorf("antigravity accounts require antigravity_pool: %s or %s", AntigravityPoolGemini, AntigravityPoolPartner)
	default:
		return fmt.Errorf("antigravity_pool %q must be %s or %s", provider.AntigravityPool, AntigravityPoolGemini, AntigravityPoolPartner)
	}
	if source := strings.ToLower(strings.TrimSpace(provider.UsageSource)); source != "" && source != "native" {
		return fmt.Errorf("antigravity usage is read only from the agy CLI, so usage_source must be native (or empty), not %q", source)
	}
	if strings.TrimSpace(provider.OpenUsageCard) != "" {
		return fmt.Errorf("openusage_card is not supported for antigravity accounts; OpenUsage has no Antigravity card")
	}
	if raw := strings.TrimSpace(provider.AgyPath); raw != "" {
		if strings.ContainsRune(raw, 0) || strings.ContainsAny(raw, "\r\n") {
			return fmt.Errorf("agy_path must be a plain path")
		}
		if !filepath.IsAbs(provider.AgyBinary()) {
			return fmt.Errorf("agy_path %q must be an absolute path or start with ~/", raw)
		}
	}
	return nil
}
