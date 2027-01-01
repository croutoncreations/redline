package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func (d *DB) CreateProfile(ctx context.Context, p domain.ExecutionProfile, now time.Time) error {
	if err := validateProfile(p); err != nil {
		return err
	}
	argsJSON, err := json.Marshal(p.HarnessArgs)
	if err != nil {
		return fmt.Errorf("encode harness arguments: %w", err)
	}
	workspaceArgsJSON, err := json.Marshal(p.WorkspaceArgs)
	if err != nil {
		return fmt.Errorf("encode workspace arguments: %w", err)
	}
	_, err = d.db.ExecContext(ctx, `INSERT INTO execution_profiles (
id, provider_account_id, agent_context_id, harness_type, model, harness_command, harness_args_json,
budget_model_group, workspace_provider, workspace_args_json, repository, base_branch, require_clean, cleanup_policy,
prepare_command, finalize_command, on_usage_limit_command, retry_after_usage_limit, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.ProviderAccountID, p.AgentContextID, p.HarnessType, p.Model, p.HarnessCommand, string(argsJSON),
		p.BudgetModelGroup, p.WorkspaceProvider, string(workspaceArgsJSON), p.Repository, p.BaseBranch, p.RequireClean, p.CleanupPolicy,
		p.PrepareCommand, p.FinalizeCommand, p.OnUsageLimitCommand, p.RetryAfterUsageLimit, formatTime(now),
	)
	if err != nil {
		return createError("execution profile", p.ID, err)
	}
	return nil
}

// createError reports a taken ID as a conflict rather than a storage failure.
func createError(kind, id string, err error) error {
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY {
		return fmt.Errorf("%w: %s %q already exists", ErrConflict, kind, id)
	}
	return fmt.Errorf("create %s: %w", kind, err)
}

func (d *DB) UpdateProfile(ctx context.Context, p domain.ExecutionProfile) error {
	if err := validateProfile(p); err != nil {
		return err
	}
	argsJSON, err := json.Marshal(p.HarnessArgs)
	if err != nil {
		return fmt.Errorf("encode harness arguments: %w", err)
	}
	workspaceArgsJSON, err := json.Marshal(p.WorkspaceArgs)
	if err != nil {
		return fmt.Errorf("encode workspace arguments: %w", err)
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin execution profile update: %w", err)
	}
	defer tx.Rollback()
	var running int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE execution_profile_id = ? AND state = 'running'`, p.ID).Scan(&running); err != nil {
		return fmt.Errorf("check execution profile use: %w", err)
	}
	if running > 0 {
		return fmt.Errorf("%w: execution profile %q is used by a running task", ErrConflict, p.ID)
	}
	// A kept workspace was prepared under the old settings (branch, hooks,
	// repository); continuing it or cleaning it up under new ones is unsafe.
	// Saving the same settings again changes nothing, so this compares them,
	// before they are overwritten. No list is stored as "null" or "[]", and an
	// unset model and "default" launch the same way.
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET resume_fresh = 'profile'
WHERE execution_profile_id = ? AND resume_run_id <> '' AND NOT EXISTS (
SELECT 1 FROM execution_profiles WHERE id = ? AND
provider_account_id = ? AND agent_context_id = ? AND harness_type = ? AND
COALESCE(NULLIF(model, 'default'), '') = COALESCE(NULLIF(?, 'default'), '') AND harness_command = ? AND
COALESCE(NULLIF(harness_args_json, 'null'), '[]') = COALESCE(NULLIF(?, 'null'), '[]') AND
budget_model_group = ? AND workspace_provider = ? AND
COALESCE(NULLIF(workspace_args_json, 'null'), '[]') = COALESCE(NULLIF(?, 'null'), '[]') AND
repository = ? AND base_branch = ? AND require_clean = ? AND cleanup_policy = ? AND
prepare_command = ? AND finalize_command = ? AND on_usage_limit_command = ? AND retry_after_usage_limit = ?)`,
		p.ID, p.ID, p.ProviderAccountID, p.AgentContextID, p.HarnessType, p.Model, p.HarnessCommand, string(argsJSON),
		p.BudgetModelGroup, p.WorkspaceProvider, string(workspaceArgsJSON), p.Repository, p.BaseBranch, p.RequireClean,
		p.CleanupPolicy, p.PrepareCommand, p.FinalizeCommand, p.OnUsageLimitCommand, p.RetryAfterUsageLimit); err != nil {
		return fmt.Errorf("mark waiting tasks fresh: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE execution_profiles SET
provider_account_id = ?, agent_context_id = ?, harness_type = ?, model = ?, harness_command = ?, harness_args_json = ?,
budget_model_group = ?, workspace_provider = ?, workspace_args_json = ?, repository = ?, base_branch = ?,
require_clean = ?, cleanup_policy = ?, prepare_command = ?, finalize_command = ?, on_usage_limit_command = ?,
retry_after_usage_limit = ? WHERE id = ?`,
		p.ProviderAccountID, p.AgentContextID, p.HarnessType, p.Model, p.HarnessCommand, string(argsJSON), p.BudgetModelGroup,
		p.WorkspaceProvider, string(workspaceArgsJSON), p.Repository, p.BaseBranch, p.RequireClean,
		p.CleanupPolicy, p.PrepareCommand, p.FinalizeCommand, p.OnUsageLimitCommand, p.RetryAfterUsageLimit, p.ID)
	if err != nil {
		return fmt.Errorf("update execution profile: %w", err)
	}
	if rows, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("read execution profile update result: %w", err)
	} else if rows == 0 {
		return fmt.Errorf("%w: execution profile %q", ErrNotFound, p.ID)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit execution profile update: %w", err)
	}
	return nil
}

func (d *DB) DeleteProfile(ctx context.Context, id string) error {
	if id == "" {
		return fmt.Errorf("execution profile id is required")
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin execution profile deletion: %w", err)
	}
	defer tx.Rollback()
	var references int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE execution_profile_id = ?`, id).Scan(&references); err != nil {
		return fmt.Errorf("check execution profile references: %w", err)
	}
	if references > 0 {
		return fmt.Errorf("%w: execution profile %q has tasks; reassign or delete them first", ErrConflict, id)
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM execution_profiles WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete execution profile: %w", err)
	}
	if rows, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("read execution profile deletion result: %w", err)
	} else if rows == 0 {
		return fmt.Errorf("%w: execution profile %q", ErrNotFound, id)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit execution profile deletion: %w", err)
	}
	return nil
}

func validateProfile(p domain.ExecutionProfile) error {
	if p.ID == "" || p.ProviderAccountID == "" || p.HarnessType == "" || p.WorkspaceProvider == "" {
		return fmt.Errorf("profile id, provider account, harness, and workspace provider are required")
	}
	return nil
}

func (d *DB) ListProfiles(ctx context.Context) ([]domain.ExecutionProfile, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT id, provider_account_id, agent_context_id, harness_type, model,
harness_command, harness_args_json, budget_model_group, workspace_provider, workspace_args_json, repository, base_branch,
require_clean, cleanup_policy, prepare_command, finalize_command, on_usage_limit_command, retry_after_usage_limit, created_at
FROM execution_profiles ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list execution profiles: %w", err)
	}
	defer rows.Close()
	profiles := make([]domain.ExecutionProfile, 0)
	for rows.Next() {
		var p domain.ExecutionProfile
		var created, argsJSON, workspaceArgsJSON string
		if err := rows.Scan(&p.ID, &p.ProviderAccountID, &p.AgentContextID, &p.HarnessType, &p.Model,
			&p.HarnessCommand, &argsJSON, &p.BudgetModelGroup, &p.WorkspaceProvider, &workspaceArgsJSON, &p.Repository, &p.BaseBranch,
			&p.RequireClean, &p.CleanupPolicy, &p.PrepareCommand, &p.FinalizeCommand, &p.OnUsageLimitCommand,
			&p.RetryAfterUsageLimit, &created); err != nil {
			return nil, fmt.Errorf("scan execution profile: %w", err)
		}
		if err := json.Unmarshal([]byte(argsJSON), &p.HarnessArgs); err != nil {
			return nil, fmt.Errorf("decode harness arguments: %w", err)
		}
		if err := json.Unmarshal([]byte(workspaceArgsJSON), &p.WorkspaceArgs); err != nil {
			return nil, fmt.Errorf("decode workspace arguments: %w", err)
		}
		p.CreatedAt, err = parseStoredTime(created)
		if err != nil {
			return nil, err
		}
		profiles = append(profiles, p)
	}
	return profiles, rows.Err()
}

func (d *DB) GetProfile(ctx context.Context, id string) (domain.ExecutionProfile, error) {
	profiles, err := d.ListProfiles(ctx)
	if err != nil {
		return domain.ExecutionProfile{}, err
	}
	for _, profile := range profiles {
		if profile.ID == id {
			return profile, nil
		}
	}
	return domain.ExecutionProfile{}, ErrNotFound
}

func (d *DB) CreateTask(ctx context.Context, task domain.Task, now time.Time) error {
	if task.DispatchTier == "" {
		task.DispatchTier = domain.DispatchBehind
	}
	if err := validateTaskDefinition(task); err != nil {
		return err
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin task creation: %w", err)
	}
	defer tx.Rollback()
	var sequence int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(queue_sequence), 0) + 1 FROM tasks`).Scan(&sequence); err != nil {
		return fmt.Errorf("allocate queue sequence: %w", err)
	}
	state := task.State
	if state == "" {
		state = domain.Queued
	}
	enabled := state != domain.Disabled
	_, err = tx.ExecContext(ctx, `INSERT INTO tasks (
id, name, prompt, prompt_file, priority, queue_sequence, execution_profile_id,
runtime_job_id, task_type, min_interval_ns, firesale_min_interval_ns, dispatch_tier, require_repo_change, enabled, state,
last_started_at, last_completed_at, last_successful_source_revision, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		task.ID, task.Name, task.Prompt, task.PromptFile, task.Priority, sequence,
		task.ExecutionProfileID, task.RuntimeJobID, task.Type, int64(task.MinInterval), int64(task.FiresaleMinInterval), task.DispatchTier, task.RequireRepoChange,
		enabled, state, nullableTime(task.LastStartedAt), nullableTime(task.LastCompletedAt),
		task.LastSuccessfulSourceRevision, formatTime(now), formatTime(now),
	)
	if err != nil {
		return createError("task", task.ID, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit task creation: %w", err)
	}
	return nil
}

func (d *DB) UpdateTask(ctx context.Context, task domain.Task, now time.Time) error {
	if task.DispatchTier == "" {
		task.DispatchTier = domain.DispatchBehind
	}
	if err := validateTaskDefinition(task); err != nil {
		return err
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin task update: %w", err)
	}
	defer tx.Rollback()
	var state domain.TaskState
	var previous domain.Task
	if err := tx.QueryRowContext(ctx, `SELECT state, prompt, prompt_file, execution_profile_id FROM tasks WHERE id = ?`, task.ID).
		Scan(&state, &previous.Prompt, &previous.PromptFile, &previous.ExecutionProfileID); errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: task %q", ErrNotFound, task.ID)
	} else if err != nil {
		return fmt.Errorf("read task state: %w", err)
	}
	if state == domain.Running {
		return fmt.Errorf("%w: running task %q cannot be edited", ErrConflict, task.ID)
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET name = ?, prompt = ?, prompt_file = ?, priority = ?,
execution_profile_id = ?, runtime_job_id = ?, task_type = ?, min_interval_ns = ?, firesale_min_interval_ns = ?, dispatch_tier = ?, require_repo_change = ?, updated_at = ?
WHERE id = ?`, task.Name, task.Prompt, task.PromptFile, task.Priority, task.ExecutionProfileID,
		task.RuntimeJobID, task.Type, int64(task.MinInterval), int64(task.FiresaleMinInterval), task.DispatchTier, task.RequireRepoChange, formatTime(now), task.ID)
	if err != nil {
		return fmt.Errorf("update task: %w", err)
	}
	if rows, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("read task update result: %w", err)
	} else if rows == 0 {
		return fmt.Errorf("%w: task %q", ErrNotFound, task.ID)
	}
	// A kept session belongs to the old prompt and profile; after either
	// changes, the next run starts afresh. A profile change wins: the kept
	// workspace's lifecycle settings are then no longer known.
	fresh := ""
	switch {
	case previous.ExecutionProfileID != task.ExecutionProfileID:
		fresh = domain.ResumeFreshProfile
	case previous.Prompt != task.Prompt || previous.PromptFile != task.PromptFile:
		fresh = domain.ResumeFreshPrompt
	}
	if fresh != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET resume_fresh = ?
WHERE id = ? AND resume_run_id <> '' AND resume_fresh <> 'profile'`, fresh, task.ID); err != nil {
			return fmt.Errorf("mark task resume fresh: %w", err)
		}
	}
	// A recurring task is never left completed. One that is disabled stays so
	// until enable queues it, so changing the type back cannot run a succeeded
	// one-off again.
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET state = 'queued'
WHERE id = ? AND enabled = 1 AND state = 'completed' AND task_type = 'recurring'`, task.ID); err != nil {
		return fmt.Errorf("queue task made recurring: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit task update: %w", err)
	}
	return nil
}

func (d *DB) DeleteTask(ctx context.Context, id string) error {
	if id == "" {
		return fmt.Errorf("task id is required")
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin task deletion: %w", err)
	}
	defer tx.Rollback()
	var state domain.TaskState
	if err := tx.QueryRowContext(ctx, `SELECT state FROM tasks WHERE id = ?`, id).Scan(&state); errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: task %q", ErrNotFound, id)
	} else if err != nil {
		return fmt.Errorf("read task state: %w", err)
	}
	if state == domain.Running {
		return fmt.Errorf("%w: running task %q cannot be deleted", ErrConflict, id)
	}
	var references int
	if err := tx.QueryRowContext(ctx, `SELECT
(SELECT COUNT(*) FROM runs WHERE task_id = ?) +
(SELECT COUNT(*) FROM scheduler_decisions WHERE selected_task_id = ?) +
(SELECT COUNT(*) FROM dispatch_attempts WHERE selected_task_id = ?) +
(SELECT COUNT(*) FROM dispatch_attempts WHERE requested_task_id = ?)`, id, id, id, id).Scan(&references); err != nil {
		return fmt.Errorf("check task history: %w", err)
	}
	if references > 0 {
		return fmt.Errorf("%w: task %q has run or scheduler history; disable it instead", ErrConflict, id)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete task: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit task deletion: %w", err)
	}
	return nil
}

func validateTaskDefinition(task domain.Task) error {
	if task.ID == "" || task.Name == "" || task.ExecutionProfileID == "" {
		return fmt.Errorf("task id, name, and execution profile are required")
	}
	if task.Type != domain.OneOff && task.Type != domain.Recurring {
		return fmt.Errorf("task type must be one_off or recurring")
	}
	if task.MinInterval < 0 {
		return fmt.Errorf("minimum interval cannot be negative")
	}
	if task.FiresaleMinInterval < 0 {
		return fmt.Errorf("firesale minimum interval cannot be negative")
	}
	if task.DispatchTier != domain.DispatchBehind && task.DispatchTier != domain.DispatchWellBehind && task.DispatchTier != domain.DispatchExpiring && task.DispatchTier != domain.DispatchFiresale {
		return fmt.Errorf("dispatch tier must be behind, well_behind, expiring, or firesale")
	}
	return nil
}

func (d *DB) GetTask(ctx context.Context, id string) (domain.Task, error) {
	row := d.db.QueryRowContext(ctx, taskSelect+` WHERE t.id = ?`, id)
	return scanTask(row)
}

func (d *DB) SetTaskControl(ctx context.Context, id, action string, now time.Time) error {
	return d.setTaskControl(ctx, id, action, now, nil, "", "")
}

// ResumeAndRetryTask unpauses account and retries the task, or changes nothing.
// It refuses when the task no longer uses account, because the caller agreed to
// resume that account only. A non-nil profile is checked as in
// SetTaskControlForProfile.
func (d *DB) ResumeAndRetryTask(ctx context.Context, id, account string, now time.Time, profile *domain.ExecutionProfile, resumeID string) error {
	return d.setTaskControl(ctx, id, "retry", now, profile, resumeID, account)
}

// SetTaskControlForProfile checks the reviewed routing fields in the same
// transaction as the mutation. A profile or continuation can be reassigned
// between the client's authorization check and the control request.
func (d *DB) SetTaskControlForProfile(ctx context.Context, id, action string, now time.Time, profile domain.ExecutionProfile, resumeID string) error {
	return d.setTaskControl(ctx, id, action, now, &profile, resumeID, "")
}

func (d *DB) setTaskControl(ctx context.Context, id, action string, now time.Time, profile *domain.ExecutionProfile, resumeID, resumeAccount string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin task control: %w", err)
	}
	defer tx.Rollback()
	if profile != nil {
		args, err := json.Marshal(profile.HarnessArgs)
		if err != nil {
			return err
		}
		var matched int
		err = tx.QueryRowContext(ctx, `SELECT 1 FROM tasks t JOIN execution_profiles p ON p.id=t.execution_profile_id
WHERE t.id=? AND t.runtime_job_id='' AND t.resume_run_id=? AND p.id=? AND p.provider_account_id=? AND p.harness_type=?
AND p.model=? AND p.harness_command=? AND p.prepare_command=? AND p.finalize_command=? AND p.on_usage_limit_command=?
AND COALESCE(NULLIF(p.harness_args_json,'null'),'[]')=COALESCE(NULLIF(?,'null'),'[]')`,
			id, resumeID, profile.ID, profile.ProviderAccountID, profile.HarnessType, profile.Model, profile.HarnessCommand, profile.PrepareCommand, profile.FinalizeCommand, profile.OnUsageLimitCommand, string(args)).Scan(&matched)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("check task control binding: %w", err)
		}
	}
	if resumeAccount != "" {
		var current string
		err := tx.QueryRowContext(ctx, `SELECT p.provider_account_id FROM tasks t
JOIN execution_profiles p ON p.id = t.execution_profile_id WHERE t.id = ?`, id).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: task %q", ErrNotFound, id)
		}
		if err != nil {
			return fmt.Errorf("read task account: %w", err)
		}
		if current != resumeAccount {
			return fmt.Errorf("%w: task %q now uses account %s, not %s", ErrConflict, id, current, resumeAccount)
		}
		// Rolled back below if the task's state refuses the retry.
		if _, err := tx.ExecContext(ctx, setProviderPausedSQL, resumeAccount, false); err != nil {
			return fmt.Errorf("resume task account: %w", err)
		}
	}
	var result sql.Result
	switch action {
	case "disable":
		// A disabled task is not dispatched, so nothing would take over a
		// kept workspace: leave it for manual recovery.
		if _, err = tx.ExecContext(ctx, preserveKeptWorkspace+` AND (SELECT state FROM tasks WHERE id = ?) != 'running'`, id, id); err != nil {
			break
		}
		// A succeeded one-off keeps its completed state: enable queues any
		// 'disabled' task, which would run the job a second time.
		result, err = tx.ExecContext(ctx, `UPDATE tasks SET enabled = 0,
state = CASE WHEN state = 'completed' AND task_type = 'one_off' THEN state ELSE 'disabled' END, `+clearResume+`, updated_at = ?
WHERE id = ? AND state != 'running'`, formatTime(now), id)
	case "enable":
		// A recurring task is never left completed: one made recurring after
		// its one-off run succeeded is queued here.
		result, err = tx.ExecContext(ctx, `UPDATE tasks SET enabled = 1,
state = CASE WHEN state = 'disabled' OR (state = 'completed' AND task_type = 'recurring') THEN 'queued' ELSE state END, updated_at = ?
WHERE id = ?`, formatTime(now), id)
	case "retry":
		if _, err = tx.ExecContext(ctx, preserveKeptWorkspace, id); err != nil {
			break
		}
		var sequence int64
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(queue_sequence), 0) + 1 FROM tasks`).Scan(&sequence); err == nil {
			result, err = tx.ExecContext(ctx, `UPDATE tasks SET enabled = 1, state = 'queued', `+clearResume+`,
queue_sequence = ?, updated_at = ? WHERE id = ? AND (state = 'failed' OR (state = 'queued' AND retry_not_before IS NOT NULL))`, sequence, formatTime(now), id)
		}
	default:
		return fmt.Errorf("unknown task control %q", action)
	}
	if err != nil {
		return fmt.Errorf("control task: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read task control result: %w", err)
	}
	if rows == 0 {
		// The task is missing, or it exists and its state refuses the control.
		var state domain.TaskState
		if err := tx.QueryRowContext(ctx, `SELECT state FROM tasks WHERE id = ?`, id).Scan(&state); errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: task %q", ErrNotFound, id)
		} else if err != nil {
			return fmt.Errorf("read task state: %w", err)
		}
		return fmt.Errorf("%w: cannot %s %s task %q", ErrConflict, action, state, id)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit task control: %w", err)
	}
	return nil
}

const setProviderPausedSQL = `INSERT INTO provider_controls(provider_account_id, paused, updated_at)
VALUES (?, ?, CURRENT_TIMESTAMP)
ON CONFLICT(provider_account_id) DO UPDATE SET paused = excluded.paused, updated_at = CURRENT_TIMESTAMP`

func (d *DB) SetProviderPaused(ctx context.Context, provider string, paused bool) error {
	_, err := d.db.ExecContext(ctx, setProviderPausedSQL,
		provider, paused)
	if err != nil {
		return fmt.Errorf("set provider pause state: %w", err)
	}
	return nil
}

func (d *DB) ProviderPaused(ctx context.Context, provider string) (bool, error) {
	var paused bool
	err := d.db.QueryRowContext(ctx, `SELECT paused FROM provider_controls WHERE provider_account_id = ?`, provider).Scan(&paused)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read provider pause state: %w", err)
	}
	return paused, nil
}

func (d *DB) SetProviderPolicy(ctx context.Context, provider, policy string) error {
	_, err := d.db.ExecContext(ctx, `INSERT INTO provider_controls(provider_account_id, paused, policy_name, updated_at)
VALUES (?, 0, ?, CURRENT_TIMESTAMP)
ON CONFLICT(provider_account_id) DO UPDATE SET policy_name = excluded.policy_name, updated_at = CURRENT_TIMESTAMP`,
		provider, policy)
	if err != nil {
		return fmt.Errorf("set provider policy: %w", err)
	}
	return nil
}

func (d *DB) ProviderPolicy(ctx context.Context, provider string) (string, error) {
	var policy string
	err := d.db.QueryRowContext(ctx, `SELECT policy_name FROM provider_controls WHERE provider_account_id = ?`, provider).Scan(&policy)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read provider policy: %w", err)
	}
	return policy, nil
}

func (d *DB) SetProviderMaxConcurrentRuns(ctx context.Context, provider string, limit int) error {
	if limit < 0 {
		return fmt.Errorf("provider max concurrent runs cannot be negative")
	}
	_, err := d.db.ExecContext(ctx, `INSERT INTO provider_controls(
provider_account_id, paused, max_concurrent_runs, updated_at
) VALUES (?, 0, ?, CURRENT_TIMESTAMP)
ON CONFLICT(provider_account_id) DO UPDATE SET
max_concurrent_runs = excluded.max_concurrent_runs, updated_at = CURRENT_TIMESTAMP`,
		provider, limit)
	if err != nil {
		return fmt.Errorf("set provider max concurrent runs: %w", err)
	}
	return nil
}

func (d *DB) ProviderMaxConcurrentRuns(ctx context.Context, provider string) (int, error) {
	var limit int
	err := d.db.QueryRowContext(ctx, `SELECT max_concurrent_runs FROM provider_controls
WHERE provider_account_id = ?`, provider).Scan(&limit)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read provider max concurrent runs: %w", err)
	}
	return limit, nil
}

func (d *DB) ListTasks(ctx context.Context) ([]domain.Task, error) {
	rows, err := d.db.QueryContext(ctx, taskSelect+` ORDER BY t.priority DESC, t.queue_sequence ASC`)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	defer rows.Close()
	tasks := make([]domain.Task, 0)
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

// DispatchCandidates returns queued tasks in selection order before dynamic
// eligibility gates such as cooldowns and repository revisions are applied.
// Keeping those candidates visible lets the scheduler explain every skip.
func (d *DB) DispatchCandidates(
	ctx context.Context,
	providerAccountID string,
) ([]domain.Task, error) {
	rows, err := d.db.QueryContext(ctx, taskSelect+`
JOIN execution_profiles p ON p.id = t.execution_profile_id
WHERE p.provider_account_id = ? AND t.enabled = 1 AND t.state = 'queued'
ORDER BY t.priority DESC, t.queue_sequence ASC`, providerAccountID)
	if err != nil {
		return nil, fmt.Errorf("query dispatch candidates: %w", err)
	}
	defer rows.Close()
	tasks := make([]domain.Task, 0)
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("scan dispatch candidates: %w", err)
	}
	return tasks, nil
}

func (d *DB) RecordSchedulerDecision(
	ctx context.Context,
	record domain.SchedulerDecision,
	now time.Time,
) (int64, error) {
	var selected any
	if record.SelectedTaskID != "" {
		selected = record.SelectedTaskID
	}
	result, err := d.db.ExecContext(ctx, `INSERT INTO scheduler_decisions (
provider_account_id, decision_json, selected_task_id, created_at
) VALUES (?, ?, ?, ?)`, record.ProviderAccountID, record.DecisionJSON, selected, formatTime(now))
	if err != nil {
		return 0, fmt.Errorf("record scheduler decision: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read scheduler decision id: %w", err)
	}
	return id, nil
}

// LatestAutomaticFiresale ignores decisions that never evaluated provider usage.
func (d *DB) LatestAutomaticFiresale(ctx context.Context, provider string) (bool, error) {
	return d.latestAutomaticFiresale(ctx, provider, false)
}

// LatestAutomaticPressureFiresale excludes announcement and manual sales, whose
// lifecycle notifications are claimed separately. A forced decision reads as
// "not in a pressure firesale" on purpose: when
// the forced sale ends (with its own firesale.ended) while pace pressure
// still holds, the next decision announces a pressure firesale.started, so the
// user is never told a firesale ended while one silently continues.
func (d *DB) LatestAutomaticPressureFiresale(ctx context.Context, provider string) (bool, error) {
	return d.latestAutomaticFiresale(ctx, provider, true)
}

func (d *DB) latestAutomaticFiresale(ctx context.Context, provider string, pressureOnly bool) (bool, error) {
	var firesale bool
	err := d.db.QueryRowContext(ctx, `SELECT CASE WHEN ? AND COALESCE(json_extract(decision_json, '$.result.firesale_trigger'), '') IN ('reset_announcement', 'manual') THEN 0 ELSE json_extract(decision_json, '$.provider_firesale') END
FROM scheduler_decisions WHERE provider_account_id = ?
AND json_extract(decision_json, '$.trigger') = 'automatic'
AND COALESCE(json_extract(decision_json, '$.result.decision'), '') != 'UNKNOWN'
AND json_type(decision_json, '$.provider_firesale') IN ('true', 'false')
ORDER BY created_at DESC, id DESC LIMIT 1`, pressureOnly, provider).Scan(&firesale)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, fmt.Errorf("read automatic firesale state: %w", err)
	}
	return firesale, nil
}

func (d *DB) ListSchedulerDecisions(
	ctx context.Context,
	providerAccountID string,
	limit int,
) ([]domain.SchedulerDecision, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.db.QueryContext(ctx, `SELECT id, provider_account_id, decision_json,
selected_task_id, created_at FROM scheduler_decisions
WHERE provider_account_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`, providerAccountID, limit)
	if err != nil {
		return nil, fmt.Errorf("list scheduler decisions: %w", err)
	}
	defer rows.Close()
	decisions := make([]domain.SchedulerDecision, 0)
	for rows.Next() {
		var item domain.SchedulerDecision
		var selected sql.NullString
		var created string
		if err := rows.Scan(&item.ID, &item.ProviderAccountID, &item.DecisionJSON, &selected, &created); err != nil {
			return nil, fmt.Errorf("scan scheduler decision: %w", err)
		}
		item.SelectedTaskID = selected.String
		item.CreatedAt, err = parseStoredTime(created)
		if err != nil {
			return nil, err
		}
		decisions = append(decisions, item)
	}
	return decisions, rows.Err()
}

const taskSelect = `SELECT t.id, t.name, t.prompt, t.prompt_file, t.priority,
t.queue_sequence, t.execution_profile_id, t.runtime_job_id, t.task_type, t.min_interval_ns, t.firesale_min_interval_ns, t.dispatch_tier,
t.require_repo_change, t.enabled, t.state, t.last_started_at, t.last_completed_at,
t.last_successful_source_revision, t.retry_not_before, t.resume_run_id, t.resume_fresh, t.usage_limit_retries,
t.created_at, t.updated_at FROM tasks t`

// clearResume ends a task's usage-limit resume. Use it wherever a task
// leaves the waiting state other than by being dispatched.
const clearResume = `retry_not_before = NULL, resume_run_id = '', resume_fresh = '', usage_limit_retries = 0`

// preserveKeptWorkspace marks a usage-limited run's kept workspace as left
// for manual recovery when its task stops waiting without a run taking it
// over. Pass the task id.
const preserveKeptWorkspace = `UPDATE runs SET finalize_state = 'preserved',
finalize_error = 'usage-limit resume abandoned; workspace preserved for manual recovery'
WHERE id = (SELECT resume_run_id FROM tasks WHERE id = ?) AND finalize_state = 'deferred'`

type scanner interface{ Scan(...any) error }

func scanTask(row scanner) (domain.Task, error) {
	var task domain.Task
	var minInterval, firesaleInterval int64
	var requireChange, enabled bool
	var lastStarted, lastCompleted, retryNotBefore sql.NullString
	var created, updated string
	err := row.Scan(
		&task.ID, &task.Name, &task.Prompt, &task.PromptFile, &task.Priority,
		&task.QueueSequence, &task.ExecutionProfileID, &task.RuntimeJobID, &task.Type, &minInterval, &firesaleInterval, &task.DispatchTier,
		&requireChange, &enabled, &task.State, &lastStarted, &lastCompleted,
		&task.LastSuccessfulSourceRevision, &retryNotBefore, &task.ResumeRunID, &task.ResumeFresh, &task.UsageLimitRetries,
		&created, &updated,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Task{}, ErrNotFound
	}
	if err != nil {
		return domain.Task{}, fmt.Errorf("scan task: %w", err)
	}
	task.MinInterval = time.Duration(minInterval)
	task.FiresaleMinInterval = time.Duration(firesaleInterval)
	task.RequireRepoChange = requireChange
	task.Enabled = enabled
	var parseErr error
	if task.CreatedAt, parseErr = parseStoredTime(created); parseErr != nil {
		return domain.Task{}, parseErr
	}
	if task.UpdatedAt, parseErr = parseStoredTime(updated); parseErr != nil {
		return domain.Task{}, parseErr
	}
	if lastStarted.Valid {
		value, err := parseStoredTime(lastStarted.String)
		if err != nil {
			return domain.Task{}, err
		}
		task.LastStartedAt = &value
	}
	if lastCompleted.Valid {
		value, err := parseStoredTime(lastCompleted.String)
		if err != nil {
			return domain.Task{}, err
		}
		task.LastCompletedAt = &value
	}
	if retryNotBefore.Valid {
		value, err := parseStoredTime(retryNotBefore.String)
		if err != nil {
			return domain.Task{}, err
		}
		task.RetryNotBefore = &value
	}
	return task, nil
}

// storedTimeLayout is an RFC3339 layout with a fixed-width nanosecond field.
//
// Timestamps are persisted in TEXT columns that SQLite compares byte-wise, so
// the encoding must make lexicographic order agree with chronological order.
// time.RFC3339Nano does not: it trims trailing zeros from the fraction and
// drops the decimal point entirely when the fraction is zero, which breaks
// both ORDER BY and range (>=, <) comparisons. For example:
//
//	"2026-07-16T18:00:00Z"   > "2026-07-16T18:00:00.5Z"   (but is earlier)
//	"2026-07-16T18:00:00.1Z" > "2026-07-16T18:00:00.12Z"  (but is earlier)
//
// Padding the fraction to a constant nine digits makes every encoded
// timestamp the same length, so byte-wise comparison is chronological.
//
// Existing rows are rewritten into this layout by migration 24; keep the two
// in sync if this layout ever changes.
const storedTimeLayout = "2006-01-02T15:04:05.000000000Z07:00"

func formatTime(value time.Time) string { return value.UTC().Format(storedTimeLayout) }

func parseStoredTime(value string) (time.Time, error) {
	return parseStoredTimeField("stored timestamp", value)
}

// parseStoredTimeField decodes an RFC3339 timestamp column, labeling the error
// with which field failed. It is the shared decode for every timestamp column
// in this package.
//
// Parsing stays tolerant of any RFC3339 form rather than requiring
// storedTimeLayout: current writers all normalize through formatTime, but
// databases predating that still hold trimmed-fraction and numeric-offset
// values until migration 24 rewrites them, and time.Parse resolves whatever
// offset the stored string carries.
func parseStoredTimeField(field, value string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse %s: %w", field, err)
	}
	return parsed, nil
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return formatTime(*value)
}
