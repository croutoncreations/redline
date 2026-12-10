package domain

import (
	"fmt"
	"path/filepath"
	"slices"
)

// CompatibleExecutionProfiles allows explicit harness/model/account changes but
// never changes the workspace or the commands that own its lifecycle.
func CompatibleExecutionProfiles(a, b ExecutionProfile) error {
	if a.OnUsageLimitCommand != "" || b.OnUsageLimitCommand != "" {
		return fmt.Errorf("automatic routing cannot be combined with an on_usage_limit_command")
	}
	if a.AgentContextID != "" || b.AgentContextID != "" {
		return fmt.Errorf("automatic handoff requires local profiles without a remote agent context")
	}
	if a.HarnessType == "hermes" || b.HarnessType == "hermes" {
		return fmt.Errorf("automatic handoff does not support remote harnesses")
	}
	if a.WorkspaceProvider != b.WorkspaceProvider || filepath.Clean(a.Repository) != filepath.Clean(b.Repository) || a.BaseBranch != b.BaseBranch || !slices.Equal(a.WorkspaceArgs, b.WorkspaceArgs) || a.RequireClean != b.RequireClean || a.CleanupPolicy != b.CleanupPolicy || a.PrepareCommand != b.PrepareCommand || a.FinalizeCommand != b.FinalizeCommand || a.OnUsageLimitCommand != b.OnUsageLimitCommand || a.RetryAfterUsageLimit != b.RetryAfterUsageLimit {
		return fmt.Errorf("profiles must share repository, base branch, workspace settings and lifecycle settings")
	}
	return nil
}
