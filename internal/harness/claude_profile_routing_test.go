package harness_test

import (
	"strings"
	"testing"
)

// A profile account's run must spend that profile's subscription. Every
// cloud switch moves Claude Code's billing elsewhere, and custom headers can
// sign it in as someone else, so none may be inherited from the service.
func TestClaudeRunOnAProfileAccountDropsEveryInheritedCloudRoute(t *testing.T) {
	for _, name := range []string{
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
		"CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_MANTLE", "ANTHROPIC_CUSTOM_HEADERS",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "1")
			for _, entry := range claudeRunEnvironment(t, "/Users/someone/.claude-cc-alpha") {
				if strings.HasPrefix(entry, name+"=") {
					t.Fatalf("a profile run kept the inherited %s", name)
				}
			}
		})
	}
}

// The default login keeps the service's own setup: an operator who runs
// Claude Code on a cloud provider must not lose it.
func TestClaudeRunOnTheDefaultAccountKeepsTheServicesCloudRoute(t *testing.T) {
	t.Setenv("CLAUDE_CODE_USE_FOUNDRY", "1")
	for _, entry := range claudeRunEnvironment(t, "") {
		if entry == "CLAUDE_CODE_USE_FOUNDRY=1" {
			return
		}
	}
	t.Fatal("a default-login run lost CLAUDE_CODE_USE_FOUNDRY")
}
