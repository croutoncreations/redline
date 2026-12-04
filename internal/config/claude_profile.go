package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/croutoncreations/redline/internal/homepath"
)

// A Claude Code profile is a directory (CLAUDE_CONFIG_DIR) holding its own
// login. This file is how an account's claude_config_dir is read: which
// directory the account uses, its one spelling, how it is shown, and which
// settings it may be combined with.

// ClaudeProfileDir is the Claude Code profile directory the account reads, in
// its normalized spelling, or "" for the default login. Only a claude account
// has one, however its provider name is cased or padded.
func (p Provider) ClaudeProfileDir() string {
	if !strings.EqualFold(strings.TrimSpace(p.Provider), "claude") {
		return ""
	}
	return NormalizeClaudeConfigDir(p.ClaudeConfigDir)
}

// NormalizeClaudeConfigDir is the one spelling of a Claude Code profile
// directory: "~/" expanded and the path cleaned, so a trailing slash or a
// tilde cannot pass as a second login. Claude Code names the profile's
// keychain item from this same absolute path. "" stays "".
func NormalizeClaudeConfigDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return filepath.Clean(dir)
		}
		dir = filepath.Join(home, strings.TrimPrefix(dir, "~"))
	}
	return filepath.Clean(dir)
}

// DisplayClaudeConfigDir shows a profile directory, normalized, with the home
// folder as "~", so the user name on the Mac is not repeated on every surface.
func DisplayClaudeConfigDir(dir string) string {
	return homepath.Abbreviate(NormalizeClaudeConfigDir(dir))
}

// validateClaudeConfigDir checks a profile directory setting. A profile is a
// separate login, so it is read only by the native collector: OpenUsage and
// the "auto" fallback would read a different account (the default card) and
// show its numbers under this account's name.
func validateClaudeConfigDir(provider Provider) error {
	raw := strings.TrimSpace(provider.ClaudeConfigDir)
	if raw == "" {
		return nil
	}
	if !strings.EqualFold(strings.TrimSpace(provider.Provider), "claude") {
		return fmt.Errorf("claude_config_dir is only for claude accounts")
	}
	if source := strings.ToLower(strings.TrimSpace(provider.UsageSource)); source != "" && source != "native" {
		return fmt.Errorf("claude_config_dir reads the profile's own login, so usage_source must be native (or empty), not %q", source)
	}
	if strings.TrimSpace(provider.OpenUsageCard) != "" {
		return fmt.Errorf("claude_config_dir and openusage_card name two different sources; use one")
	}
	if strings.ContainsRune(raw, 0) || strings.ContainsAny(raw, "\r\n") {
		return fmt.Errorf("claude_config_dir must be a plain path")
	}
	dir := NormalizeClaudeConfigDir(raw)
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("claude_config_dir %q must be an absolute path or start with ~/", raw)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		// The default profile is the default login: no directory needed,
		// and naming it would read it twice under two names.
		if dir == filepath.Join(filepath.Clean(home), ".claude") {
			return fmt.Errorf("claude_config_dir %q is the default Claude Code profile; leave claude_config_dir empty for it", raw)
		}
	}
	return nil
}
