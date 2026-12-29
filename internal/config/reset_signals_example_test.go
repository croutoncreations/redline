package config_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/config"
)

// loadUncommented loads config.example.yaml with its reset_signals block
// uncommented and then edited, as someone following the example would.
func loadUncommented(t *testing.T, edit func(string) string) (config.Config, error) {
	t.Helper()
	raw, err := os.ReadFile("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	before, rest, found := strings.Cut(string(raw), "# reset_signals:\n")
	block, after, ended := strings.Cut(rest, "\n\n")
	if !found || !ended {
		t.Fatal("example has no commented reset_signals block")
	}
	block = regexp.MustCompile(`(?m)^# ?`).ReplaceAllString(block, "")
	return config.Load(writeConfig(t, before+"reset_signals:\n"+edit(block)+"\n\n"+after))
}

func TestExampleResetSignalsBlockLoadsOnceUncommented(t *testing.T) {
	enableCodex := func(block string) string {
		return strings.Replace(block, "  enabled: false", "  enabled: true", 1)
	}
	enableAntigravity := func(block string) string {
		return strings.Replace(block, "\n    enabled: false", "\n    enabled: true", 1)
	}
	showFiresale := func(block string) string { return strings.ReplaceAll(block, "# firesale: notify", "firesale: notify") }
	for name, tc := range map[string]struct {
		edit               func(string) string
		codex, antigravity string
	}{
		"as written":          {func(block string) string { return block }, "off", "off"},
		"codex enabled":       {enableCodex, "notify", "off"},
		"antigravity enabled": {enableAntigravity, "off", "notify"},
		"everything uncommented and enabled": {func(block string) string {
			return showFiresale(enableAntigravity(enableCodex(block)))
		}, "notify", "notify"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := loadUncommented(t, tc.edit)
			if err != nil {
				t.Fatal(err)
			}
			if len(cfg.Warnings) > 0 || cfg.ResetSignalsFiresale() != tc.codex || cfg.ResetSignalsFor("antigravity").FiresaleMode() != tc.antigravity {
				t.Fatalf("settings=%+v warnings=%v", cfg.ResetSignals, cfg.Warnings)
			}
		})
	}
}

// The documented snippets must load as written too.
func TestDocumentedResetSignalsSnippetsLoad(t *testing.T) {
	raw, err := os.ReadFile("../../docs/reset-signal-preview.md")
	if err != nil {
		t.Fatal(err)
	}
	snippets := regexp.MustCompile("(?s)```yaml\n(reset_signals:.*?)```").FindAllStringSubmatch(string(raw), -1)
	if len(snippets) < 2 {
		t.Fatalf("found %d reset_signals snippets, want Codex's and Antigravity's", len(snippets))
	}
	for _, snippet := range snippets {
		cfg, err := config.Load(writeConfig(t, validConfig+"\n"+snippet[1]))
		if err != nil || len(cfg.Warnings) > 0 || !cfg.ResetSignalsEnabled() {
			t.Errorf("snippet does not load: err=%v warnings=%v\n%s", err, cfg.Warnings, snippet[1])
		}
	}
}
