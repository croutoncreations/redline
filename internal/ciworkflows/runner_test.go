package ciworkflows

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// Standard GitHub-hosted runners are free while Redline is public.
// Check expressions and matrix labels as well as literal runs-on values.
func TestNoBlacksmithRunnerLabels(t *testing.T) {
	entries, err := os.ReadDir(workflowDir)
	if err != nil {
		t.Fatal(err)
	}
	label := regexp.MustCompile(`(?i)blacksmith-[0-9]+vcpu-`)
	for _, entry := range entries {
		if ext := filepath.Ext(entry.Name()); ext != ".yml" && ext != ".yaml" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(workflowDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if label.Match(data) {
			t.Errorf("%s uses a Blacksmith label; use a standard GitHub-hosted runner", entry.Name())
		}
	}
}
