package ciworkflows

import (
	"strings"
	"testing"
)

// The advisory Claude review reads untrusted PR content with a token that can
// write PR comments. Pin its tool surface: read-only tools allowed, and shell,
// web, sub-agent and arbitrary file writes explicitly denied (an allow list
// alone only pre-approves tools; it does not remove the others).
func TestClaudeReviewToolSurface(t *testing.T) {
	wf := load(t, "claude-code-review.yml")
	var job struct {
		Permissions map[string]string `yaml:"permissions"`
		Steps       []struct {
			Uses string            `yaml:"uses"`
			With map[string]string `yaml:"with"`
		} `yaml:"steps"`
	}
	node := wf.Jobs["claude-review"]
	if err := node.Decode(&job); err != nil {
		t.Fatal(err)
	}
	if job.Permissions["contents"] != "read" || len(job.Permissions) != 3 {
		t.Fatalf("unexpected permissions: %v", job.Permissions)
	}
	found := false
	for _, step := range job.Steps {
		if !strings.HasPrefix(step.Uses, "anthropics/claude-code-action@") {
			continue
		}
		found = true
		args := step.With["claude_args"]
		// --tools is the positive whitelist of built-in tools; the deny list is a
		// backstop for anything a future CLI might still expose.
		if !strings.Contains(args, `--tools "Read,Glob,Grep,Edit"`) {
			t.Errorf("built-in tools must be whitelisted: %s", args)
		}
		if !strings.Contains(args, `--allowedTools "Read,Glob,Grep,Edit(./.claude-review/summary.md),mcp__github_inline_comment__create_inline_comment"`) {
			t.Errorf("allowed tools changed: %s", args)
		}
		for _, tool := range []string{"Bash", "Write", "NotebookEdit", "WebFetch", "WebSearch", "Task", "Agent", "Workflow", "Skill", "ToolSearch"} {
			if !strings.Contains(args, "--disallowedTools") || !strings.Contains(args[strings.Index(args, "--disallowedTools"):], tool) {
				t.Errorf("%s must be explicitly disallowed: %s", tool, args)
			}
		}
		if step.With["github_token"] != "${{ secrets.GITHUB_TOKEN }}" {
			t.Error("must use this job's read-only token, not the Claude App token")
		}
	}
	if !found {
		t.Fatal("claude-code-action step not found")
	}
}
