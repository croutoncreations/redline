package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/grokbot"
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
	// SelectedTask lets admission reject changes to a pending continuation
	// between choosing a workspace and claiming the task.
	SelectedTask           *domain.Task
	OverrideUsageLimitWait bool
	ProviderFiresale       bool
	Provider               int
	Pools                  map[string]int
	RuntimeConnectionID    string
	RuntimeConnection      int
	AgentContextID         string
	AgentContext           int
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
	row := tx.QueryRowContext(ctx, taskSelect+`
JOIN execution_profiles p ON p.id = t.execution_profile_id
WHERE t.id = ? AND p.provider_account_id = ?`, taskID, providerAccountID)
	task, err := scanTask(row)
	if err != nil {
		return domain.Run{}, err
	}
	if !task.Enabled || task.State != domain.Queued {
		return domain.Run{}, fmt.Errorf("task %q is not queued and enabled", taskID)
	}
	if selected := limits.SelectedTask; selected != nil && (selected.ResumeRunID != task.ResumeRunID || selected.ResumeFresh != task.ResumeFresh || selected.ExecutionProfileID != task.ExecutionProfileID || !selected.UpdatedAt.Equal(task.UpdatedAt)) {
		return domain.Run{}, fmt.Errorf("%w: task changed after selection", ErrConflict)
	}
	interval := task.MinInterval
	if limits.ProviderFiresale && task.FiresaleMinInterval > 0 {
		interval = task.FiresaleMinInterval
	}
	if task.LastCompletedAt != nil && interval > 0 && now.Before(task.LastCompletedAt.Add(interval)) {
		return domain.Run{}, fmt.Errorf("task %q minimum interval has not elapsed", taskID)
	}
	if !limits.OverrideUsageLimitWait && task.RetryNotBefore != nil && now.Before(*task.RetryNotBefore) {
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
		RuntimeConnectionID: limits.RuntimeConnectionID, AgentContextID: limits.AgentContextID,
		State: domain.RunPreparing, SourceRevision: sourceRevision, StartedAt: now.UTC(),
	}
	policy, err := remoteTextPolicyForConnection(ctx, tx, limits.RuntimeConnectionID)
	if err != nil {
		return domain.Run{}, err
	}
	run.RemoteTextPolicy = policy
	_, err = tx.ExecContext(ctx, `INSERT INTO runs (
id, task_id, provider_account_id, runtime_connection_id, agent_context_id,
state, source_revision, started_at, remote_text_policy
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		run.ID, run.TaskID, run.ProviderAccountID, run.RuntimeConnectionID, run.AgentContextID,
		run.State, run.SourceRevision, formatTime(run.StartedAt), run.RemoteTextPolicy)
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

func remoteTextPolicyForConnection(ctx context.Context, tx *sql.Tx, connectionID string) (int, error) {
	if strings.TrimSpace(connectionID) == "" {
		return domain.RemoteTextPolicyUnknown, nil
	}
	var runtime, callbackStore string
	err := tx.QueryRowContext(ctx, `SELECT runtime, callback_store FROM runtime_connections WHERE id = ?`, connectionID).Scan(&runtime, &callbackStore)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.RemoteTextPolicyUnknown, nil
	}
	if err != nil {
		return domain.RemoteTextPolicyUnknown, fmt.Errorf("read runtime connection for remote text policy: %w", err)
	}
	if runtime != "grok-bot" {
		return domain.RemoteTextPolicyUnknown, nil
	}
	if grokbot.CallbackStoreHasSecrets(callbackStore) {
		return domain.RemoteTextPolicyOwnerOnly, nil
	}
	return domain.RemoteTextPolicyVisible, nil
}

// MarkRunRemoteTextOwnerOnly records that a run was dispatched with a
// secret-bearing Grok Bot callback_store. It never lowers an earlier snapshot.
func (d *DB) MarkRunRemoteTextOwnerOnly(ctx context.Context, runID string) error {
	result, err := d.db.ExecContext(ctx, `UPDATE runs SET remote_text_policy = ? WHERE id = ?`, domain.RemoteTextPolicyOwnerOnly, runID)
	if err != nil {
		return fmt.Errorf("mark run remote text owner-only: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows != 1 {
		return fmt.Errorf("%w: run %q", ErrNotFound, runID)
	}
	return nil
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
	if completion.State != domain.RunCompleted && completion.State != domain.RunFailed {
		return fmt.Errorf("completion state must be completed or failed")
	}
	if completion.Resume != nil && completion.State != domain.RunFailed {
		return fmt.Errorf("only a failed run can schedule a resume")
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
	if completion.SourceRevision != "" {
		sourceRevision = completion.SourceRevision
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
external_session_id = CASE WHEN ? <> '' THEN ? ELSE external_session_id END, source_revision = ?,
completion_sequence = (SELECT COALESCE(MAX(completion_sequence), 0) + 1 FROM runs)
WHERE id = ?`,
		completion.State, formatTime(now), completion.ExitCode, completion.OutputFile,
		completion.ErrorFile, completion.Error, completion.FinalizeState, completion.FinalizeError,
		completion.Summary, completion.Outcome, string(artifactsJSON), string(warningsJSON),
		completion.ActualProvider, completion.ActualModel,
		completion.ExternalSessionID, completion.ExternalSessionID, sourceRevision, runID)
	if err != nil {
		return fmt.Errorf("complete run: %w", err)
	}
	// Only a confirmed takeover releases a deferred workspace. Preserve
	// unresolved predecessors, including when the executor could not load one.
	if completion.ContinuedRunID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE runs SET finalize_state = 'continued'
 WHERE id = (SELECT resume_run_id FROM tasks WHERE id = ?) AND id = ? AND id <> ? AND finalize_state = 'deferred'`, taskID, completion.ContinuedRunID, runID); err != nil {
			return fmt.Errorf("release kept workspace: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, preserveKeptWorkspace, taskID); err != nil {
		return fmt.Errorf("preserve unclaimed workspace: %w", err)
	}
	switch {
	case completion.Resume != nil:
		// The task keeps its queue position and waits for the reset; the
		// scheduler will not pick it before retry_not_before. (A running task
		// cannot be disabled, so it is still enabled here.)
		keptBy := ""
		if completion.Resume.KeepWorkspace {
			keptBy = runID
		}
		_, err = tx.ExecContext(ctx, `UPDATE tasks SET state = 'queued', retry_not_before = ?,
resume_run_id = ?, resume_fresh = '', usage_limit_retries = usage_limit_retries + 1, updated_at = ? WHERE id = ?`,
			formatTime(completion.Resume.After.UTC()), keptBy, formatTime(now), taskID)
	case completion.State == domain.RunCompleted:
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
last_completed_at = ?, last_successful_source_revision = ?, `+clearResume+`, updated_at = ? WHERE id = ?`,
			state, sequence, formatTime(now), sourceRevision, formatTime(now), taskID)
	default:
		_, err = tx.ExecContext(ctx, `UPDATE tasks SET state = 'failed', `+clearResume+`, updated_at = ? WHERE id = ?`,
			formatTime(now), taskID)
	}
	if err != nil {
		return fmt.Errorf("complete run task: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit run completion: %w", err)
	}
	return nil
}

// SettleKeptWorkspace records what became of a workspace a usage-limited run
// kept, when a later run started afresh instead of continuing it. Only a
// still-deferred workspace is updated.
func (d *DB) SettleKeptWorkspace(ctx context.Context, runID, finalizeState, finalizeError string) error {
	if _, err := d.db.ExecContext(ctx, `UPDATE runs SET finalize_state = ?, finalize_error = ?
WHERE id = ? AND finalize_state = 'deferred'`, finalizeState, finalizeError, runID); err != nil {
		return fmt.Errorf("settle kept workspace: %w", err)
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

// MarkMatchingRunActivityRead marks only visible, unread terminal runs. The
// predicate gets the same routing information as a run list, without needing
// to load every historical log, summary, or artifact.
func (d *DB) MarkMatchingRunActivityRead(ctx context.Context, now time.Time, accept func(domain.Run) bool) error {
	rows, err := d.db.QueryContext(ctx, `SELECT id,task_id,provider_account_id,actual_provider,actual_model FROM runs
WHERE state IN ('completed','failed') AND activity_read_at IS NULL`)
	if err != nil {
		return fmt.Errorf("list unread runs: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var run domain.Run
		if err := rows.Scan(&run.ID, &run.TaskID, &run.ProviderAccountID, &run.ActualProvider, &run.ActualModel); err != nil {
			return err
		}
		if accept(run) {
			ids = append(ids, run.ID)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = d.db.ExecContext(ctx, `UPDATE runs SET activity_read_at = ? WHERE activity_read_at IS NULL
AND id IN (SELECT value FROM json_each(?))`, formatTime(now), string(list))
	return err
}

func (d *DB) UnreadRunActivityCount(ctx context.Context) (int, error) {
	var count int
	if err := d.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs
WHERE state IN ('completed', 'failed') AND activity_read_at IS NULL`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count unread run activity: %w", err)
	}
	return count, nil
}

// TaskRunRoute carries actual execution metadata, without the job's output.
type TaskRunRoute struct {
	TaskID, ProviderAccountID, ActualProvider, ActualModel string
}

// RecentTaskRoutes checks the most recently started and last successful run
// for each task, or just one when id is supplied. A failed or still-running
// retry must not erase evidence of where the last successful run executed.
// Drive both indexed time lookups from tasks rather than scanning run history.
func (d *DB) RecentTaskRoutes(ctx context.Context, id string) ([]TaskRunRoute, error) {
	const columns = `SELECT t.id,r.provider_account_id,r.actual_provider,r.actual_model
FROM tasks t CROSS JOIN runs r ON r.task_id=t.id AND `
	where := ""
	var args []any
	if id != "" {
		where = " WHERE t.id=?"
		args = []any{id, id}
	}
	rows, err := d.db.QueryContext(ctx, columns+"r.started_at=t.last_started_at"+where+
		" UNION ALL "+columns+"r.completed_at=t.last_completed_at"+where, args...)
	if err != nil {
		return nil, fmt.Errorf("query recent task routes: %w", err)
	}
	defer rows.Close()
	var routes []TaskRunRoute
	for rows.Next() {
		var route TaskRunRoute
		if err := rows.Scan(&route.TaskID, &route.ProviderAccountID, &route.ActualProvider, &route.ActualModel); err != nil {
			return nil, fmt.Errorf("scan recent task route: %w", err)
		}
		routes = append(routes, route)
	}
	return routes, rows.Err()
}

func (d *DB) GetRun(ctx context.Context, runID string) (domain.Run, error) {
	return scanRun(d.db.QueryRowContext(ctx, runSelect+` WHERE id = ?`, runID))
}

func (d *DB) ListRuns(ctx context.Context, limit int) ([]domain.Run, error) {
	return d.ListRunsMatching(ctx, limit, nil)
}

// ListRunsMatching applies the limit after visibility filtering so a busy
// excluded account cannot crowd out the visible ones. The predicate runs
// while rows are open and must not query the database.
func (d *DB) ListRunsMatching(ctx context.Context, limit int, accept func(domain.Run) bool) ([]domain.Run, error) {
	if limit <= 0 {
		limit = 50
	}
	fetch := limit
	if accept != nil {
		fetch = -1
	}
	rows, err := d.db.QueryContext(ctx, runSelect+` ORDER BY started_at DESC LIMIT ?`, fetch)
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
		if accept == nil || accept(run) {
			runs = append(runs, run)
			if len(runs) == limit {
				break
			}
		}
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
	// Both queries must see the same snapshot: a run completing between them
	// would otherwise make the page longer than the cursors read.
	tx, err := d.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, after, fmt.Errorf("begin completed run page: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT completion_sequence FROM runs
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
	rows, err = tx.QueryContext(ctx, runSelect+`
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
	rows, err := tx.QueryContext(ctx, `SELECT r.id, r.task_id, r.workspace_directory, r.provider_account_id,
    CASE WHEN r.state = 'running' AND p.harness_type IN ('duet', 'muse') THEN p.harness_type ELSE '' END
FROM runs r
LEFT JOIN tasks t ON t.id = r.task_id
LEFT JOIN execution_profiles p ON p.id = t.execution_profile_id
WHERE r.state IN ('preparing', 'running')`)
	if err != nil {
		return fmt.Errorf("find interrupted runs: %w", err)
	}
	type interrupted struct {
		runID, taskID, workspaceDirectory, account string
		remoteHarness                              string
	}
	var items []interrupted
	for rows.Next() {
		var item interrupted
		if err := rows.Scan(&item.runID, &item.taskID, &item.workspaceDirectory, &item.account, &item.remoteHarness); err != nil {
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
		// A remote task can outlive its monitor. Pause in the recovery transaction
		// so a new run cannot submit another copy before the owner checks the side chat or task.
		if item.remoteHarness != "" {
			name := "Duet"
			if item.remoteHarness == "muse" {
				name = "Muse"
			}
			if _, err := tx.ExecContext(ctx, setProviderPausedSQL, item.account, true); err != nil {
				return fmt.Errorf("pause interrupted remote account: %w", err)
			}
			payload, err := json.Marshal(map[string]string{"provider_account_id": item.account, "reason": name + " completion unconfirmed after restart"})
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO run_events(run_id,event_type,occurred_at,payload_json) VALUES (?,?,?,?)`, item.runID, domain.RunEventProviderPaused, formatTime(now), payload); err != nil {
				return fmt.Errorf("record remote recovery pause: %w", err)
			}
		}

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
		// The interrupted run may have been continuing or cleaning up a
		// workspace an earlier usage-limited run kept; leave it as found.
		if _, err := tx.ExecContext(ctx, preserveKeptWorkspace, item.taskID); err != nil {
			return fmt.Errorf("recover kept workspace: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET state = 'failed', `+clearResume+`, updated_at = ? WHERE id = ?`,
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
actual_provider, actual_model, activity_read_at, remote_text_policy FROM runs`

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
		&run.ActualProvider, &run.ActualModel, &activityReadAt, &run.RemoteTextPolicy,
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
