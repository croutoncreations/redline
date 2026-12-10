package store

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/croutoncreations/redline/internal/domain"
)

// Reused by candidate filtering and transactional admission. Unknown states and
// missing queued tasks block; the empty resolution policy means completed.
const suggestionReadySQL = `(t.suggestion_schedule != 'after_resolved' OR t.continuation_json != '{}' OR NOT EXISTS (
 SELECT 1 FROM followups f LEFT JOIN tasks queued ON queued.id=f.queued_task_id
 WHERE f.task_id=t.id AND NOT (
  f.state IN ('dismissed','expired') OR
  (f.state='queued' AND (t.suggestion_resolution='queued' OR COALESCE(queued.state,'')='completed'))
 )))`

func validateSuggestionProfile(t domain.Task, p domain.ExecutionProfile) error {
	if t.SuggestionSchedule == "" {
		return nil
	}
	if p.Repository == "" || p.AgentContextID != "" || p.HarnessType == "hermes" || t.RuntimeJobID != "" {
		return fmt.Errorf("suggestion discovery requires a local repository profile")
	}
	if p.WorkspaceProvider != "git-worktree" && p.WorkspaceProvider != "devx" && p.WorkspaceProvider != "existing-directory" {
		return fmt.Errorf("suggestion discovery requires a local managed or existing directory workspace")
	}
	if p.PrepareCommand != "" || p.FinalizeCommand != "" || p.OnUsageLimitCommand != "" {
		return fmt.Errorf("suggestion discovery requires a profile without lifecycle commands")
	}
	return nil
}

func checkSuggestionReady(ctx context.Context, tx *sql.Tx, task domain.Task) error {
	if task.SuggestionSchedule != "after_resolved" || task.Continuation != nil {
		return nil
	}
	var ready bool
	if err := tx.QueryRowContext(ctx, `SELECT `+suggestionReadySQL+` FROM tasks t WHERE t.id=?`, task.ID).Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return fmt.Errorf("%w: previous suggestions must be resolved before another discovery run", ErrConflict)
	}
	return nil
}

// SuggestionReady provides the same fail-closed gate for scheduler explanations.
func (d *DB) SuggestionReady(ctx context.Context, taskID string) (bool, error) {
	var ready bool
	err := d.db.QueryRowContext(ctx, `SELECT `+suggestionReadySQL+` FROM tasks t WHERE t.id=?`, taskID).Scan(&ready)
	return ready, err
}
