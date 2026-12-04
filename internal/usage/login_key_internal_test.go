package usage

import (
	"testing"

	"github.com/croutoncreations/redline/internal/config"
)

// Each Claude Code profile has its own lockout; every other account of a
// provider shares the default login's.
func TestNativeLoginKeyNamesTheLoginAFetchUses(t *testing.T) {
	for _, test := range []struct {
		provider config.Provider
		want     string
	}{
		{config.Provider{Provider: "claude"}, "claude"},
		{config.Provider{Provider: " Claude ", ClaudeConfigDir: "/p/.claude-cc-alpha/"}, "claude@profile:/p/.claude-cc-alpha"},
		{config.Provider{Provider: "codex", ClaudeConfigDir: "/p/.claude-cc-alpha"}, "codex"},
	} {
		if got := nativeLoginKey(test.provider); got != test.want {
			t.Errorf("nativeLoginKey(%+v) = %q, want %q", test.provider, got, test.want)
		}
	}
}
