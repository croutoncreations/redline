package ciworkflows

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// setup-node v5 prints DEP0040 and DEP0169 deprecation warnings from its own
// setup and cache-save steps, so keep the jobs that had them on v7.
func TestSetupNodeStaysOnV7(t *testing.T) {
	uses := regexp.MustCompile(`uses:\s*actions/setup-node@(\S+)`)
	for file, want := range map[string]int{"ci.yml": 2, "raycast.yml": 1} {
		data, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", file))
		if err != nil {
			t.Fatal(err)
		}
		found := uses.FindAllStringSubmatch(string(data), -1)
		if len(found) < want {
			t.Errorf("%s: found %d setup-node steps, want at least %d", file, len(found), want)
		}
		for _, match := range found {
			if match[1] != "v7" {
				t.Errorf("%s: setup-node@%s, want v7", file, match[1])
			}
		}
	}
}
