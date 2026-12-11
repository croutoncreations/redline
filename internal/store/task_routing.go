package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
)

func routingProfile(ctx context.Context, tx *sql.Tx, id string) (domain.ExecutionProfile, error) {
	var p domain.ExecutionProfile
	var args, harnessArgs string
	err := tx.QueryRowContext(ctx, `SELECT id, provider_account_id, agent_context_id, harness_type, workspace_provider, workspace_args_json, repository, base_branch, require_clean, cleanup_policy, prepare_command, finalize_command, on_usage_limit_command, retry_after_usage_limit,model,harness_args_json,harness_command,budget_model_group FROM execution_profiles WHERE id=?`, id).Scan(&p.ID, &p.ProviderAccountID, &p.AgentContextID, &p.HarnessType, &p.WorkspaceProvider, &args, &p.Repository, &p.BaseBranch, &p.RequireClean, &p.CleanupPolicy, &p.PrepareCommand, &p.FinalizeCommand, &p.OnUsageLimitCommand, &p.RetryAfterUsageLimit, &p.Model, &harnessArgs, &p.HarnessCommand, &p.BudgetModelGroup)
	if errors.Is(err, sql.ErrNoRows) {
		return p, fmt.Errorf("execution profile %q does not exist", id)
	}
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal([]byte(harnessArgs), &p.HarnessArgs); err != nil {
		return p, err
	}
	err = json.Unmarshal([]byte(args), &p.WorkspaceArgs)
	return p, err
}

func validateTaskRoutes(ctx context.Context, tx *sql.Tx, task domain.Task) error {
	primary, err := routingProfile(ctx, tx, task.ExecutionProfileID)
	if err != nil {
		return err
	}
	if err := validateSuggestionProfile(task, primary); err != nil {
		return err
	}
	if err := domain.ValidateSuggestionSchedule(task); err != nil {
		return err
	}
	var oldRepo, oldSchedule string
	err = tx.QueryRowContext(ctx, `SELECT p.repository,t.suggestion_schedule FROM tasks t JOIN execution_profiles p ON p.id=t.execution_profile_id WHERE t.id=? AND EXISTS (SELECT 1 FROM runs WHERE task_id=t.id)`, task.ID).Scan(&oldRepo, &oldSchedule)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		if (oldSchedule == "") != (task.SuggestionSchedule == "") {
			return fmt.Errorf("create a new job to change discovery identity after it has run")
		}
		if oldSchedule != "" && filepath.Clean(oldRepo) != filepath.Clean(primary.Repository) {
			return fmt.Errorf("create a new discovery job to change its repository after it has run")
		}
	}
	if len(task.FallbackExecutionProfileIDs) > 16 {
		return fmt.Errorf("at most 16 fallback profiles are allowed")
	}
	if len(task.FallbackExecutionProfileIDs) > 0 && task.RuntimeJobID != "" {
		return fmt.Errorf("remote runtime jobs cannot use fallback profiles")
	}
	seen := map[string]bool{primary.ID: true}
	for _, id := range task.FallbackExecutionProfileIDs {
		if id == "" || seen[id] {
			return fmt.Errorf("fallback profiles must be nonempty and distinct from the primary and each other")
		}
		seen[id] = true
		p, err := routingProfile(ctx, tx, id)
		if err != nil {
			return err
		}
		if err = domain.CompatibleExecutionProfiles(primary, p); err != nil {
			return fmt.Errorf("fallback profile %q: %w", id, err)
		}
	}
	var raw string
	err = tx.QueryRowContext(ctx, `SELECT continuation_json FROM tasks WHERE id=?`, task.ID).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if raw != "" && raw != "{}" {
		var c domain.Continuation
		if err = json.Unmarshal([]byte(raw), &c); err != nil {
			return err
		}
		if err = domain.CompatibleExecutionProfiles(c.Profile, primary); err != nil {
			return fmt.Errorf("preserved workspace: %w", err)
		}
	}
	return nil
}

// TaskAccountHold returns the account-wide hold protecting this task and every
// other queued task. Other approved accounts can continue with fresh telemetry.
// The task argument is retained for callers that explain a specific task wait.
func (d *DB) TaskAccountHold(ctx context.Context, taskID, providerID string) (notBefore, stoppedAt time.Time, err error) {
	var n, s string
	err = d.db.QueryRowContext(ctx, `SELECT not_before,stopped_at FROM provider_capacity_holds WHERE provider_account_id=?`, providerID).Scan(&n, &s)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, time.Time{}, nil
	}
	if err != nil {
		return
	}
	notBefore, err = parseStoredTime(n)
	if err != nil {
		return
	}
	stoppedAt, err = parseStoredTime(s)
	return
}

func eligibleProfile(task domain.Task, id string) bool {
	return id == task.ExecutionProfileID || slices.Contains(task.FallbackExecutionProfileIDs, id)
}

// RecordCapacityHold stops every queued task on an exhausted account, including
// accounts used by tasks that did not opt in to automatic continuation.
func (d *DB) RecordCapacityHold(ctx context.Context, provider string, until, stopped time.Time) error {
	_, err := d.db.ExecContext(ctx, `INSERT INTO provider_capacity_holds(provider_account_id,not_before,stopped_at) VALUES(?,?,?) ON CONFLICT(provider_account_id) DO UPDATE SET not_before=MAX(not_before,excluded.not_before),stopped_at=MAX(stopped_at,excluded.stopped_at)`, provider, formatTime(until), formatTime(stopped))
	return err
}
