package homepath_test

import (
	"path/filepath"
	"testing"

	"github.com/croutoncreations/redline/internal/homepath"
)

func TestAbbreviateOnlyShortensPathsUnderHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for path, want := range map[string]string{
		filepath.Join(home, ".claude-cc-alpha"): "~/.claude-cc-alpha",
		home:                                    home,
		home + "-other":                         home + "-other",
		"/p/.claude-cc-alpha":                   "/p/.claude-cc-alpha",
		"":                                      "",
	} {
		if got := homepath.Abbreviate(path); got != want {
			t.Errorf("Abbreviate(%q) = %q, want %q", path, got, want)
		}
	}
}
