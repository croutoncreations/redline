package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
)

func (d *DB) ActiveRunCount(ctx context.Context, providerAccountID string) (int, error) {
	var active int
	if err := d.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs
WHERE provider_account_id = ? AND state IN ('preparing', 'running')`, providerAccountID).Scan(&active); err != nil {
		return 0, fmt.Errorf("count active provider runs: %w", err)
	}
	return active, nil
}

func (d *DB) ActivePoolClaimCount(ctx context.Context, providerAccountID, pool string) (int, error) {
	var active int
	if err := d.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM run_allowance_pool_claims c
JOIN runs r ON r.id = c.run_id
WHERE c.provider_account_id = ? AND c.pool_key = ?
AND r.state IN ('preparing', 'running')`, providerAccountID, pool).Scan(&active); err != nil {
		return 0, fmt.Errorf("count active allowance pool %q claims: %w", pool, err)
	}
	return active, nil
}

type AdmissionLimits struct {
	ProfileSnapshot    *domain.ExecutionProfile
	ExecutionProfileID string
	SnapshotObservedAt time.Time

	ProviderFiresale    bool
	Provider            int
	Pools               map[string]int
	RuntimeConnectionID string
	RuntimeConnection   int
	AgentContextID      string
	AgentContext        int
	// MaxActiveForReservation, when positive, is how many runs an API
	// credits account may have in flight before this one starts (its promo
	// balance minus run_cost_estimate per run stays above the floor). It is
	// re-checked here, inside the admission transaction, so two dispatches
	// that decided to run at once can't both start.
	MaxActiveForReservation int
}

func (d *DB) AdmitTask(
	ctx context.Context,
	runID, taskID, providerAccountID, sourceRevision string,
	now time.Time,
) (domain.Run, error) {
	return d.AdmitTaskWithLimits(ctx, runID, taskID, providerAccountID, sourceRevision, nil,
		AdmissionLimits{Provider: 1}, now)
}

func (d *DB) AdmitTaskWithLimits(
	ctx context.Context,
	runID, taskID, providerAccountID, sourceRevision string,
	requiredPools []string,
	limits AdmissionLimits,
	now time.Time,
) (domain.Run, error) {
	if runID == "" || taskID == "" || providerAccountID == "" {
		return domain.Run{}, fmt.Errorf("run, task, and provider ids are required")
	}
	if limits.Provider <= 0 {
		limits.Provider = 1
	}
	pools := normalizedPools(requiredPools)
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Run{}, fmt.Errorf("begin run admission: %w", err)
	}
	defer tx.Rollback()
	var active int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs
WHERE provider_account_id = ? AND state IN ('preparing', 'running')`, providerAccountID).Scan(&active); err != nil {
		return domain.Run{}, fmt.Errorf("check active provider runs: %w", err)
	}
	if active >= limits.Provider {
		return domain.Run{}, fmt.Errorf("%w: provider concurrency limit %d reached for %q",
			ErrConflict, limits.Provider, providerAccountID)
	}
	if limits.MaxActiveForReservation > 0 && active >= limits.MaxActiveForReservation {
		return domain.Run{}, fmt.Errorf("%w: promotional credit is reserved for %d run(s) in flight on %q",
			ErrConflict, active, providerAccountID)
	}
	if limits.RuntimeConnectionID != "" {
		if limits.RuntimeConnection <= 0 {
			limits.RuntimeConnection = 1
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs
WHERE runtime_connection_id = ? AND state IN ('preparing', 'running')`,
			limits.RuntimeConnectionID).Scan(&active); err != nil {
			return domain.Run{}, fmt.Errorf("check active runtime connection runs: %w", err)
		}
		if active >= limits.RuntimeConnection {
			return domain.Run{}, fmt.Errorf("%w: runtime connection concurrency limit %d reached for %q",
				ErrConflict, limits.RuntimeConnection, limits.RuntimeConnectionID)
		}
	}
	if limits.AgentContextID != "" {
		if limits.AgentContext <= 0 {
			limits.AgentContext = 1
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs
WHERE agent_context_id = ? AND state IN ('preparing', 'running')`,
			limits.AgentContextID).Scan(&active); err != nil {
			return domain.Run{}, fmt.Errorf("check active agent context runs: %w", err)
		}
		if active >= limits.AgentContext {
			return domain.Run{}, fmt.Errorf("%w: agent context concurrency limit %d reached for %q",
				ErrConflict, limits.AgentContext, limits.AgentContextID)
		}
	}
	for _, pool := range pools {
		limit, configured := limits.Pools[pool]
		if !configured {
			continue
		}
		var claimed int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM run_allowance_pool_claims c
JOIN runs r ON r.id = c.run_id
WHERE c.provider_account_id = ? AND c.pool_key = ?
AND r.state IN ('preparing', 'running')`, providerAccountID, pool).Scan(&claimed); err != nil {
			return domain.Run{}, fmt.Errorf("check allowance pool %q claims: %w", pool, err)
		}
		if claimed >= limit {
			return domain.Run{}, fmt.Errorf("%w: allowance pool %q concurrency limit %d reached",
				ErrConflict, pool, limit)
		}
	}
	row := tx.QueryRowContext(ctx, taskSelect+` WHERE t.id = ?`, taskID)
	task, err := scanTask(row)
	if err != nil {
		return domain.Run{}, err
	}
	selectedID := limits.ExecutionProfileID
	if selectedID == "" {
		selectedID = task.ExecutionProfileID
	}
	if !eligibleProfile(task, selectedID) {
		return domain.Run{}, fmt.Errorf("%w: profile is not approved for task", ErrConflict)
	}
	if err := validateTaskRoutes(ctx, tx, task); err != nil {
		return domain.Run{}, err
	}
	selected, err := routingProfile(ctx, tx, selectedID)
	if err != nil {
		return domain.Run{}, err
	}
	if limits.ProfileSnapshot != nil {
		expected := *limits.ProfileSnapshot
		expected.CreatedAt = time.Time{}
		expected.ClaudeConfigDir = ""
		expected.APICreditsVendor = ""
		expected.APICreditsKey = ""
		expected.APICreditsOrganization = ""
		// Empty and nil argv slices have the same execution meaning.
		if len(expected.HarnessArgs) == 0 {
			expected.HarnessArgs = nil
		}
		if len(selected.HarnessArgs) == 0 {
			selected.HarnessArgs = nil
		}
		if len(expected.WorkspaceArgs) == 0 {
			expected.WorkspaceArgs = nil
		}
		if len(selected.WorkspaceArgs) == 0 {
			selected.WorkspaceArgs = nil
		}
		if !reflect.DeepEqual(expected, selected) {
			return domain.Run{}, fmt.Errorf("%w: execution profile changed during admission", ErrConflict)
		}
	}
	if selected.ProviderAccountID != providerAccountID {
		return domain.Run{}, fmt.Errorf("%w: selected profile belongs to another account", ErrConflict)
	}
	if task.Continuation != nil {
		if err := domain.CompatibleExecutionProfiles(task.Continuation.Profile, selected); err != nil {
			return domain.Run{}, err
		}
	}
	var holdUntil, stopped string
	holdErr := tx.QueryRowContext(ctx, `SELECT not_before, stopped_at FROM provider_capacity_holds WHERE provider_account_id=?`, providerAccountID).Scan(&holdUntil, &stopped)
	if holdErr == nil {
		until, parseErr := parseStoredTime(holdUntil)
		if parseErr != nil {
			return domain.Run{}, parseErr
		}
		stop, parseErr := parseStoredTime(stopped)
		if parseErr != nil {
			return domain.Run{}, parseErr
		}
		if now.Before(until) || !limits.SnapshotObservedAt.After(stop) {
			return domain.Run{}, fmt.Errorf("%w: account is waiting for refreshed capacity", ErrConflict)
		}
	} else if !errors.Is(holdErr, sql.ErrNoRows) {
		return domain.Run{}, holdErr
	}
	if task.Continuation != nil && !limits.SnapshotObservedAt.After(task.Continuation.StoppedAt) {
		return domain.Run{}, fmt.Errorf("%w: continuation requires telemetry newer than the stopped attempt", ErrConflict)
	}
	if !task.Enabled || task.State != domain.Queued {
		return domain.Run{}, fmt.Errorf("task %q is not queued and enabled", taskID)
	}
	if err := checkSuggestionReady(ctx, tx, task); err != nil {
		return domain.Run{}, err
	}
	interval := task.MinInterval
	if task.SuggestionSchedule == "" && limits.ProviderFiresale && task.FiresaleMinInterval > 0 {
		interval = task.FiresaleMinInterval
	}
	if task.Continuation == nil && task.LastCompletedAt != nil && interval > 0 && now.Before(task.LastCompletedAt.Add(interval)) {
		return domain.Run{}, fmt.Errorf("task %q minimum interval has not elapsed", taskID)
	}
	if task.Continuation == nil && task.RetryNotBefore != nil && now.Before(*task.RetryNotBefore) {
		return domain.Run{}, fmt.Errorf("task %q is held until its usage limit resets", taskID)
	}
	if task.RequireRepoChange &&
		(sourceRevision == "" || sourceRevision == task.LastSuccessfulSourceRevision) {
		return domain.Run{}, fmt.Errorf("task %q requires a changed repository revision", taskID)
	}
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET state = 'running', last_started_at = ?, updated_at = ?
WHERE id = ? AND state = 'queued' AND enabled = 1`, formatTime(now), formatTime(now), taskID)
	if err != nil {
		return domain.Run{}, fmt.Errorf("claim task: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows != 1 {
		return domain.Run{}, fmt.Errorf("task %q was claimed concurrently", taskID)
	}
	run := domain.Run{
		ID: runID, TaskID: taskID, ProviderAccountID: providerAccountID,
		ExecutionProfileID: selectedID, ResumedFromRunID: task.ContinuationRunID,
		RuntimeConnectionID: limits.RuntimeConnectionID, AgentContextID: limits.AgentContextID,
		State: domain.RunPreparing, SourceRevision: sourceRevision, StartedAt: now.UTC(),
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO runs (
id, task_id, provider_account_id, runtime_connection_id, agent_context_id,
state, source_revision, started_at, execution_profile_id, resumed_from_run_id
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		run.ID, run.TaskID, run.ProviderAccountID, run.RuntimeConnectionID, run.AgentContextID,
		run.State, run.SourceRevision, formatTime(run.StartedAt), run.ExecutionProfileID, run.ResumedFromRunID)
	if err != nil {
		return domain.Run{}, fmt.Errorf("create run: %w", err)
	}
	for _, pool := range pools {
		if _, err := tx.ExecContext(ctx, `INSERT INTO run_allowance_pool_claims (
run_id, provider_account_id, pool_key
) VALUES (?, ?, ?)`, run.ID, run.ProviderAccountID, pool); err != nil {
			return domain.Run{}, fmt.Errorf("claim allowance pool %q: %w", pool, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.Run{}, fmt.Errorf("commit run admission: %w", err)
	}
	return run, nil
}

func normalizedPools(pools []string) []string {
	seen := make(map[string]bool, len(pools))
	result := make([]string, 0, len(pools))
	for _, pool := range pools {
		pool = strings.TrimSpace(pool)
		if pool == "" || seen[pool] {
			continue
		}
		seen[pool] = true
		result = append(result, pool)
	}
	sort.Strings(result)
	return result
}

func (d *DB) MarkRunRunning(ctx context.Context, runID string, workspace domain.Workspace) error {
	metadata, err := json.Marshal(workspace)
	if err != nil {
		return fmt.Errorf("encode workspace: %w", err)
	}
	result, err := d.db.ExecContext(ctx, `UPDATE runs SET state = 'running',
workspace_directory = ?, workspace_metadata = ? WHERE id = ? AND state = 'preparing'`,
		workspace.Directory, string(metadata), runID)
	if err != nil {
		return fmt.Errorf("mark run running: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows != 1 {
		return fmt.Errorf("%w: preparing run %q", ErrNotFound, runID)
	}
	return nil
}

func (d *DB) CompleteRun(
	ctx context.Context,
	runID string,
	completion domain.RunCompletion,
	now time.Time,
) error {
	if completion.ClearContinuation && (completion.State != domain.RunFailed || completion.Outcome != "continuation_unavailable" || completion.RetryAt != nil) {
		return fmt.Errorf("continuation recovery must be a failed, non-requeued ownership check")
	}
	if completion.State != domain.RunCompleted && completion.State != domain.RunFailed {
		return fmt.Errorf("completion state must be completed or failed")
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin run completion: %w", err)
	}
	defer tx.Rollback()
	var taskID, sourceRevision string
	if err := tx.QueryRowContext(ctx, `SELECT task_id, source_revision FROM runs
WHERE id = ? AND state IN ('preparing', 'running')`, runID).Scan(&taskID, &sourceRevision); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: active run %q", ErrNotFound, runID)
		}
		return fmt.Errorf("read active run: %w", err)
	}
	var taskType domain.TaskType
	if err := tx.QueryRowContext(ctx, `SELECT task_type FROM tasks WHERE id = ?`, taskID).Scan(&taskType); err != nil {
		return fmt.Errorf("read run task: %w", err)
	}
	artifactsJSON, err := json.Marshal(completion.Artifacts)
	if err != nil {
		return fmt.Errorf("encode run artifacts: %w", err)
	}
	warningsJSON, err := json.Marshal(completion.Warnings)
	if err != nil {
		return fmt.Errorf("encode run warnings: %w", err)
	}
	if completion.Summary == "" {
		completion.Summary = "Run completed"
		if completion.State == domain.RunFailed {
			completion.Summary = completion.Error
			if completion.Summary == "" {
				completion.Summary = "Run failed"
			}
		}
	}
	if completion.Outcome == "" {
		completion.Outcome = string(completion.State)
	}
	_, err = tx.ExecContext(ctx, `UPDATE runs SET state = ?, completed_at = ?, exit_code = ?,
output_file = ?, error_file = ?, error = ?, finalize_state = ?, finalize_error = ?,
activity_summary = ?, activity_outcome = ?, activity_artifacts_json = ?,
activity_warnings_json = ?, actual_provider = ?, actual_model = ?, activity_read_at = NULL,
completion_sequence = (SELECT COALESCE(MAX(completion_sequence), 0) + 1 FROM runs)
WHERE id = ?`,
		completion.State, formatTime(now), completion.ExitCode, completion.OutputFile,
		completion.ErrorFile, completion.Error, completion.FinalizeState, completion.FinalizeError,
		completion.Summary, completion.Outcome, string(artifactsJSON), string(warningsJSON),
		completion.ActualProvider, completion.ActualModel, runID)
	if err != nil {
		return fmt.Errorf("complete run: %w", err)
	}
	if completion.State == domain.RunCompleted {
		state := domain.Completed
		var sequence any
		if taskType == domain.Recurring {
			state = domain.Queued
			var next int64
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(queue_sequence), 0) + 1 FROM tasks`).Scan(&next); err != nil {
				return fmt.Errorf("allocate recurring queue position: %w", err)
			}
			sequence = next
		} else {
			if err := tx.QueryRowContext(ctx, `SELECT queue_sequence FROM tasks WHERE id = ?`, taskID).Scan(&sequence); err != nil {
				return fmt.Errorf("retain task queue position: %w", err)
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE tasks SET state = ?, queue_sequence = ?,
last_completed_at = ?, last_successful_source_revision = ?, retry_not_before = NULL,
usage_limit_retries = 0, continuation_json = '{}', updated_at = ? WHERE id = ?`,
			state, sequence, formatTime(now), sourceRevision, formatTime(now), taskID)
	} else if completion.RetryAt != nil && completion.Continuation != nil {
		raw, encodeErr := json.Marshal(completion.Continuation)
		if encodeErr != nil {
			return encodeErr
		}
		_, err = tx.ExecContext(ctx, `UPDATE tasks SET state=CASE WHEN enabled=1 THEN 'queued' ELSE 'disabled' END, retry_not_before=NULL, continuation_json=?, usage_limit_retries=usage_limit_retries+1, updated_at=? WHERE id=?`, string(raw), formatTime(now), taskID)
		if err == nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO task_account_holds(task_id,provider_account_id,not_before,stopped_at) SELECT task_id,provider_account_id,?,? FROM runs WHERE id=? ON CONFLICT(task_id,provider_account_id) DO UPDATE SET not_before=excluded.not_before,stopped_at=excluded.stopped_at`, formatTime(*completion.RetryAt), formatTime(now), runID)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO provider_capacity_holds(provider_account_id,not_before,stopped_at) SELECT provider_account_id,?,? FROM runs WHERE id=? ON CONFLICT(provider_account_id) DO UPDATE SET not_before=MAX(not_before,excluded.not_before),stopped_at=MAX(stopped_at,excluded.stopped_at)`, formatTime(*completion.RetryAt), formatTime(now), runID)
		}
	} else if completion.RetryAt != nil {
		// Back in the queue, at the front of its priority, held until the
		// usage limit resets. A disabled task stays disabled.
		_, err = tx.ExecContext(ctx, `UPDATE tasks SET
state = CASE WHEN enabled = 1 THEN 'queued' ELSE 'disabled' END,
retry_not_before = ?, usage_limit_retries = usage_limit_retries + 1, updated_at = ?
WHERE id = ?`, formatTime(*completion.RetryAt), formatTime(now), taskID)
	} else {
		// The usage-limit retry count is kept, so a job that fails some
		// other way between limit stops still reaches the cap.
		_, err = tx.ExecContext(ctx, `UPDATE tasks SET state = 'failed', retry_not_before = NULL, continuation_json=CASE WHEN ? THEN '{}' ELSE continuation_json END, updated_at = ? WHERE id = ?`,
			completion.ClearContinuation, formatTime(now), taskID)
	}
	if err != nil {
		return fmt.Errorf("complete run task: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit run completion: %w", err)
	}
	return nil
}

func (d *DB) MarkRunActivityRead(ctx context.Context, runID string, now time.Time) error {
	result, err := d.db.ExecContext(ctx, `UPDATE runs SET activity_read_at = ?
WHERE id = ? AND state IN ('completed', 'failed')`, formatTime(now), runID)
	if err != nil {
		return fmt.Errorf("mark run activity read: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows != 1 {
		return fmt.Errorf("%w: terminal run %q", ErrNotFound, runID)
	}
	return nil
}

func (d *DB) MarkAllRunActivityRead(ctx context.Context, now time.Time) error {
	if _, err := d.db.ExecContext(ctx, `UPDATE runs SET activity_read_at = ?
WHERE state IN ('completed', 'failed') AND activity_read_at IS NULL`, formatTime(now)); err != nil {
		return fmt.Errorf("mark all run activity read: %w", err)
	}
	return nil
}

func (d *DB) UnreadRunActivityCount(ctx context.Context) (int, error) {
	var count int
	if err := d.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs
WHERE state IN ('completed', 'failed') AND activity_read_at IS NULL`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count unread run activity: %w", err)
	}
	return count, nil
}

func (d *DB) GetRun(ctx context.Context, runID string) (domain.Run, error) {
	return scanRun(d.db.QueryRowContext(ctx, runSelect+` WHERE id = ?`, runID))
}

func (d *DB) ListRuns(ctx context.Context, limit int) ([]domain.Run, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.db.QueryContext(ctx, runSelect+` ORDER BY started_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	defer rows.Close()
	runs := make([]domain.Run, 0)
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

// ListCompletedRuns pages by a sequence allocated inside the completion
// transaction, so timestamps, IDs, and out-of-order commits cannot hide runs.
func (d *DB) ListCompletedRuns(ctx context.Context, after int64, limit int) ([]domain.Run, int64, error) {
	if limit < 1 || limit > 100 {
		return nil, after, fmt.Errorf("completion page limit must be between 1 and 100")
	}
	if after < 0 {
		return nil, after, fmt.Errorf("completion cursor must not be negative")
	}
	rows, err := d.db.QueryContext(ctx, `SELECT completion_sequence FROM runs
WHERE completion_sequence > ? ORDER BY completion_sequence ASC LIMIT ?`, after, limit)
	if err != nil {
		return nil, after, fmt.Errorf("list completed run cursors: %w", err)
	}
	var sequences []int64
	for rows.Next() {
		var sequence int64
		if err := rows.Scan(&sequence); err != nil {
			rows.Close()
			return nil, after, err
		}
		sequences = append(sequences, sequence)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, after, err
	}
	rows.Close()
	if len(sequences) == 0 {
		return []domain.Run{}, after, nil
	}
	// Fetch full run details with the sequence in one ordered query. The
	// sequence is immutable after completion.
	rows, err = d.db.QueryContext(ctx, runSelect+`
 WHERE completion_sequence > ? ORDER BY completion_sequence ASC LIMIT ?`, after, limit)
	if err != nil {
		return nil, after, fmt.Errorf("list completed runs: %w", err)
	}
	defer rows.Close()
	runs := make([]domain.Run, 0, len(sequences))
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, after, err
		}
		runs = append(runs, run)
	}
	if err := rows.Err(); err != nil {
		return nil, after, err
	}
	return runs, sequences[len(runs)-1], nil
}

// LatestCompletedRunCursor returns the last completion before a watcher starts.
func (d *DB) LatestCompletedRunCursor(ctx context.Context) (int64, error) {
	var sequence int64
	err := d.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(completion_sequence), 0) FROM runs`).Scan(&sequence)
	return sequence, err
}

func (d *DB) RecoverInterruptedRuns(ctx context.Context, now time.Time) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin interrupted-run recovery: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id, task_id, workspace_directory
FROM runs WHERE state IN ('preparing', 'running')`)
	if err != nil {
		return fmt.Errorf("find interrupted runs: %w", err)
	}
	type interrupted struct {
		runID, taskID, workspaceDirectory string
	}
	var items []interrupted
	for rows.Next() {
		var item interrupted
		if err := rows.Scan(&item.runID, &item.taskID, &item.workspaceDirectory); err != nil {
			rows.Close()
			return fmt.Errorf("scan interrupted run: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("scan interrupted runs: %w", err)
	}
	rows.Close()
	for _, item := range items {
		if _, err := tx.ExecContext(ctx, `UPDATE runs SET state = 'failed', completed_at = ?,
exit_code = -1, error = 'service restarted while run was active',
finalize_state = CASE WHEN workspace_directory <> '' THEN 'preserved' ELSE 'skipped' END,
finalize_error = CASE WHEN workspace_directory <> ''
    THEN 'service restarted; workspace preserved for manual recovery' ELSE '' END,
activity_summary = 'The Redline service restarted while this job was active.',
activity_outcome = 'failed',
activity_warnings_json = CASE WHEN workspace_directory <> ''
    THEN '["The workspace was preserved for manual recovery."]' ELSE '[]' END,
activity_read_at = NULL,
completion_sequence = (SELECT COALESCE(MAX(completion_sequence), 0) + 1 FROM runs)
WHERE id = ?`, formatTime(now), item.runID); err != nil {
			return fmt.Errorf("recover interrupted run: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET state = 'failed', updated_at = ? WHERE id = ?`,
			formatTime(now), item.taskID); err != nil {
			return fmt.Errorf("recover interrupted task: %w", err)
		}
		payload, err := json.Marshal(map[string]any{
			"state":               domain.RunFailed,
			"exit_code":           -1,
			"error":               "service restarted while run was active",
			"recovery":            "service_restart",
			"workspace_preserved": item.workspaceDirectory != "",
		})
		if err != nil {
			return fmt.Errorf("encode interrupted-run event: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO run_events (
run_id, event_type, occurred_at, payload_json
) VALUES (?, ?, ?, ?)`, item.runID, domain.RunEventFailed, formatTime(now), payload); err != nil {
			return fmt.Errorf("record interrupted-run event: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit interrupted-run recovery: %w", err)
	}
	return nil
}

const runSelect = `SELECT id, task_id, provider_account_id, state,
workspace_directory, workspace_metadata, source_revision, started_at, completed_at,
exit_code, output_file, error_file, error, finalize_state, finalize_error,
runtime_connection_id, agent_context_id, external_run_id, external_session_id,
activity_summary, activity_outcome, activity_artifacts_json, activity_warnings_json,
actual_provider, actual_model, activity_read_at, execution_profile_id, resumed_from_run_id FROM runs`

func scanRun(row scanner) (domain.Run, error) {
	var run domain.Run
	var workspaceJSON, started string
	var completed, activityReadAt sql.NullString
	var exitCode sql.NullInt64
	var artifactsJSON, warningsJSON string
	err := row.Scan(
		&run.ID, &run.TaskID, &run.ProviderAccountID, &run.State,
		&run.Workspace.Directory, &workspaceJSON, &run.SourceRevision, &started, &completed,
		&exitCode, &run.OutputFile, &run.ErrorFile, &run.Error, &run.FinalizeState, &run.FinalizeError,
		&run.RuntimeConnectionID, &run.AgentContextID, &run.External.RunID, &run.External.SessionID,
		&run.Summary, &run.Outcome, &artifactsJSON, &warningsJSON,
		&run.ActualProvider, &run.ActualModel, &activityReadAt, &run.ExecutionProfileID, &run.ResumedFromRunID,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Run{}, ErrNotFound
	}
	if err != nil {
		return domain.Run{}, fmt.Errorf("scan run: %w", err)
	}
	run.External.RuntimeConnectionID = run.RuntimeConnectionID
	if workspaceJSON != "" && workspaceJSON != "{}" {
		if err := json.Unmarshal([]byte(workspaceJSON), &run.Workspace); err != nil {
			return domain.Run{}, fmt.Errorf("decode run workspace: %w", err)
		}
	}
	var parseErr error
	if run.StartedAt, parseErr = parseStoredTime(started); parseErr != nil {
		return domain.Run{}, parseErr
	}
	if completed.Valid {
		value, err := parseStoredTime(completed.String)
		if err != nil {
			return domain.Run{}, err
		}
		run.CompletedAt = &value
	}
	if exitCode.Valid {
		value := int(exitCode.Int64)
		run.ExitCode = &value
	}
	if err := json.Unmarshal([]byte(artifactsJSON), &run.Artifacts); err != nil {
		return domain.Run{}, fmt.Errorf("decode run artifacts: %w", err)
	}
	if err := json.Unmarshal([]byte(warningsJSON), &run.Warnings); err != nil {
		return domain.Run{}, fmt.Errorf("decode run warnings: %w", err)
	}
	if activityReadAt.Valid {
		value, err := parseStoredTime(activityReadAt.String)
		if err != nil {
			return domain.Run{}, err
		}
		run.ActivityReadAt = &value
	}
	return run, nil
}
