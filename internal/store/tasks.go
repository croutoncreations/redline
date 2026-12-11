package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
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
		return fmt.Errorf("create execution profile: %w", err)
	}
	return nil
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
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE (execution_profile_id = ? OR EXISTS (SELECT 1 FROM json_each(tasks.fallback_execution_profile_ids) WHERE value = ?)) AND state = 'running'`, p.ID, p.ID).Scan(&running); err != nil {
		return fmt.Errorf("check execution profile use: %w", err)
	}
	if running > 0 {
		return fmt.Errorf("%w: execution profile %q is used by a running task", ErrConflict, p.ID)
	}
	var discoveryRepo string
	err = tx.QueryRowContext(ctx, `SELECT p.repository FROM execution_profiles p JOIN tasks t ON t.execution_profile_id=p.id WHERE p.id=? AND t.suggestion_schedule != '' AND EXISTS (SELECT 1 FROM runs WHERE task_id=t.id) LIMIT 1`, p.ID).Scan(&discoveryRepo)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && filepath.Clean(discoveryRepo) != filepath.Clean(p.Repository) {
		return fmt.Errorf("create a new profile to change a discovery repository after it has run")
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
	rowsToValidate, checkErr := tx.QueryContext(ctx, taskSelect+` WHERE t.execution_profile_id=? OR EXISTS (SELECT 1 FROM json_each(t.fallback_execution_profile_ids) WHERE value=?)`, p.ID, p.ID)
	if checkErr != nil {
		return checkErr
	}
	var referenced []domain.Task
	for rowsToValidate.Next() {
		task, scanErr := scanTask(rowsToValidate)
		if scanErr != nil {
			rowsToValidate.Close()
			return scanErr
		}
		referenced = append(referenced, task)
	}
	checkErr = rowsToValidate.Err()
	rowsToValidate.Close()
	if checkErr != nil {
		return checkErr
	}
	for _, task := range referenced {
		if err := validateTaskRoutes(ctx, tx, task); err != nil {
			return fmt.Errorf("profile update would invalidate task %q: %w", task.ID, err)
		}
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
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE execution_profile_id = ? OR EXISTS (SELECT 1 FROM json_each(tasks.fallback_execution_profile_ids) WHERE value = ?)`, id, id).Scan(&references); err != nil {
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
	if p.RetryAfterUsageLimit {
		if p.OnUsageLimitCommand != "" {
			return fmt.Errorf("retry_after_usage_limit cannot be combined with on_usage_limit_command")
		}
		if p.AgentContextID != "" || p.HarnessType == "hermes" || (p.WorkspaceProvider != "git-worktree" && p.WorkspaceProvider != "devx") {
			return fmt.Errorf("retry_after_usage_limit requires a local managed git-worktree or DevX profile")
		}
	}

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
	if err := insertTask(ctx, tx, task, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit task creation: %w", err)
	}
	return nil
}

// insertTask adds a validated task inside an existing transaction.
func insertTask(ctx context.Context, tx *sql.Tx, task domain.Task, now time.Time) error {
	if err := validateTaskRoutes(ctx, tx, task); err != nil {
		return err
	}
	fallbackJSON, _ := json.Marshal(task.FallbackExecutionProfileIDs)
	var sequence int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(queue_sequence), 0) + 1 FROM tasks`).Scan(&sequence); err != nil {
		return fmt.Errorf("allocate queue sequence: %w", err)
	}
	state := task.State
	if state == "" {
		state = domain.Queued
	}
	enabled := state != domain.Disabled
	_, err := tx.ExecContext(ctx, `INSERT INTO tasks (
id, name, prompt, prompt_file, priority, queue_sequence, execution_profile_id,
fallback_execution_profile_ids, runtime_job_id, task_type, min_interval_ns, firesale_min_interval_ns, dispatch_tier, require_repo_change, enabled, state,
last_started_at, last_completed_at, last_successful_source_revision, created_at, updated_at, suggestion_schedule, suggestion_resolution
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		task.ID, task.Name, task.Prompt, task.PromptFile, task.Priority, sequence,
		task.ExecutionProfileID, string(fallbackJSON), task.RuntimeJobID, task.Type, int64(task.MinInterval), int64(task.FiresaleMinInterval), task.DispatchTier, task.RequireRepoChange,
		enabled, state, nullableTime(task.LastStartedAt), nullableTime(task.LastCompletedAt),
		task.LastSuccessfulSourceRevision, formatTime(now), formatTime(now), task.SuggestionSchedule, task.SuggestionResolution,
	)
	if err != nil {
		return fmt.Errorf("create task: %w", err)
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
	if err := validateTaskRoutes(ctx, tx, task); err != nil {
		return err
	}
	fallbackJSON, _ := json.Marshal(task.FallbackExecutionProfileIDs)
	var state domain.TaskState
	var oldPrompt, oldPromptFile, continuationJSON string
	if err := tx.QueryRowContext(ctx, `SELECT state,prompt,prompt_file,continuation_json FROM tasks WHERE id = ?`, task.ID).Scan(&state, &oldPrompt, &oldPromptFile, &continuationJSON); errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: task %q", ErrNotFound, task.ID)
	} else if err != nil {
		return fmt.Errorf("read task state: %w", err)
	}
	if continuationJSON != "{}" && (task.Prompt != oldPrompt || task.PromptFile != oldPromptFile) {
		return fmt.Errorf("%w: a continued task retains its original prompt; create a new task to change its scope", ErrConflict)
	}
	if state == domain.Running {
		return fmt.Errorf("%w: running task %q cannot be edited", ErrConflict, task.ID)
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET name = ?, prompt = ?, prompt_file = ?, priority = ?,
execution_profile_id = ?, fallback_execution_profile_ids = ?, runtime_job_id = ?, task_type = ?, min_interval_ns = ?, firesale_min_interval_ns = ?, dispatch_tier = ?, require_repo_change = ?, updated_at = ?, suggestion_schedule = ?, suggestion_resolution = ?
WHERE id = ?`, task.Name, task.Prompt, task.PromptFile, task.Priority, task.ExecutionProfileID,
		string(fallbackJSON), task.RuntimeJobID, task.Type, int64(task.MinInterval), int64(task.FiresaleMinInterval), task.DispatchTier, task.RequireRepoChange, formatTime(now), task.SuggestionSchedule, task.SuggestionResolution, task.ID)
	if err != nil {
		return fmt.Errorf("update task: %w", err)
	}
	if rows, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("read task update result: %w", err)
	} else if rows == 0 {
		return fmt.Errorf("%w: task %q", ErrNotFound, task.ID)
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
	// A follow-up queued as this job goes back to the inbox.
	if _, err := tx.ExecContext(ctx, `UPDATE followups SET state = 'proposed', queued_task_id = NULL,
queued_profile_id = NULL, acted_at = NULL, updated_at = ? WHERE queued_task_id = ? AND state = 'queued'`,
		formatTime(time.Now().UTC()), id); err != nil {
		return fmt.Errorf("reopen follow-up: %w", err)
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
	if err := domain.ValidateSuggestionSchedule(task); err != nil {
		return err
	}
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
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin task control: %w", err)
	}
	defer tx.Rollback()
	var result sql.Result
	switch action {
	case "disable":
		result, err = tx.ExecContext(ctx, `UPDATE tasks SET enabled = 0, state = 'disabled', updated_at = ?
WHERE id = ? AND state != 'running'`, formatTime(now), id)
	case "enable":
		result, err = tx.ExecContext(ctx, `UPDATE tasks SET enabled = 1,
state = CASE WHEN state = 'disabled' THEN 'queued' ELSE state END, updated_at = ?
WHERE id = ?`, formatTime(now), id)
	case "retry":
		var sequence int64
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(queue_sequence), 0) + 1 FROM tasks`).Scan(&sequence); err == nil {
			// A manual retry runs now: it drops a usage-limit hold and
			// restarts the automatic retry count.
			result, err = tx.ExecContext(ctx, `UPDATE tasks SET enabled = 1, state = 'queued',
queue_sequence = ?, retry_not_before = NULL, usage_limit_retries = 0, updated_at = ?
WHERE id = ? AND (state = 'failed' OR (state = 'queued' AND retry_not_before IS NOT NULL))`, sequence, formatTime(now), id)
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
		return fmt.Errorf("%w: task %q cannot be %s", ErrNotFound, id, action)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit task control: %w", err)
	}
	return nil
}

func (d *DB) SetProviderPaused(ctx context.Context, provider string, paused bool) error {
	_, err := d.db.ExecContext(ctx, `INSERT INTO provider_controls(provider_account_id, paused, updated_at)
VALUES (?, ?, CURRENT_TIMESTAMP)
ON CONFLICT(provider_account_id) DO UPDATE SET paused = excluded.paused, updated_at = CURRENT_TIMESTAMP`,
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
WHERE EXISTS (SELECT 1 FROM execution_profiles p WHERE p.provider_account_id = ? AND
 (p.id = t.execution_profile_id OR p.id IN (SELECT value FROM json_each(t.fallback_execution_profile_ids)))) AND t.enabled = 1 AND t.state = 'queued' AND `+suggestionReadySQL+`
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
t.last_successful_source_revision, t.retry_not_before, t.usage_limit_retries, t.fallback_execution_profile_ids, t.continuation_json, t.created_at, t.updated_at, t.suggestion_schedule, t.suggestion_resolution FROM tasks t`

type scanner interface{ Scan(...any) error }

func scanTask(row scanner) (domain.Task, error) {
	var task domain.Task
	var minInterval, firesaleInterval int64
	var requireChange, enabled bool
	var lastStarted, lastCompleted, retryNotBefore sql.NullString
	var created, updated, fallbackJSON, continuationJSON string
	err := row.Scan(
		&task.ID, &task.Name, &task.Prompt, &task.PromptFile, &task.Priority,
		&task.QueueSequence, &task.ExecutionProfileID, &task.RuntimeJobID, &task.Type, &minInterval, &firesaleInterval, &task.DispatchTier,
		&requireChange, &enabled, &task.State, &lastStarted, &lastCompleted,
		&task.LastSuccessfulSourceRevision, &retryNotBefore, &task.UsageLimitRetries, &fallbackJSON, &continuationJSON, &created, &updated, &task.SuggestionSchedule, &task.SuggestionResolution,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Task{}, ErrNotFound
	}
	if err != nil {
		return domain.Task{}, fmt.Errorf("scan task: %w", err)
	}
	if err := json.Unmarshal([]byte(fallbackJSON), &task.FallbackExecutionProfileIDs); err != nil {
		return task, err
	}
	if continuationJSON != "{}" {
		if err := json.Unmarshal([]byte(continuationJSON), &task.Continuation); err != nil {
			return task, err
		}
		if task.Continuation != nil {
			task.ContinuationRunID = task.Continuation.RunID
		}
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
