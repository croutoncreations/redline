package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
)

const followupsSchema = `
CREATE TABLE IF NOT EXISTS followups (
    id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES runs(id),
    task_id TEXT NOT NULL REFERENCES tasks(id),
    proposal_key TEXT NOT NULL,
    title TEXT NOT NULL,
    finding_summary TEXT NOT NULL DEFAULT '',
    finding_evidence TEXT NOT NULL DEFAULT '[]',
    finding_impact TEXT NOT NULL DEFAULT '',
    severity TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT '',
    size TEXT NOT NULL DEFAULT '',
    repository TEXT NOT NULL DEFAULT '',
    profile_id TEXT NOT NULL DEFAULT '',
    proposed_prompt TEXT NOT NULL,
    edited_prompt TEXT,
    edited_at TEXT,
    report_url TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL CHECK(state IN ('proposed','queued','dismissed','snoozed','expired')),
    read_at TEXT,
    seen_count INTEGER NOT NULL DEFAULT 1,
    snoozed_until TEXT,
    expires_at TEXT,
    ttl_seconds INTEGER,
    queued_task_id TEXT,
    queued_profile_id TEXT,
    dismissed_reason TEXT NOT NULL DEFAULT '',
    acted_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS followups_state_created ON followups(state, created_at DESC);
CREATE INDEX IF NOT EXISTS followups_run ON followups(run_id);
CREATE INDEX IF NOT EXISTS followups_task_key ON followups(task_id, proposal_key);
CREATE TABLE IF NOT EXISTS followup_settings (
    id INTEGER PRIMARY KEY CHECK(id = 1),
    settings TEXT NOT NULL,
    updated_at TEXT NOT NULL
);`

// FollowupPolicy is how long new proposals stay open before they expire.
// A zero TTL never expires.
type FollowupPolicy struct {
	TTL           time.Duration
	TTLBySeverity map[domain.FollowupSeverity]time.Duration
}

func (p FollowupPolicy) ttlFor(severity domain.FollowupSeverity, requested time.Duration) time.Duration {
	ttl := p.TTL
	if override, ok := p.TTLBySeverity[severity]; ok {
		ttl = override
	}
	// A proposal may shorten its expiry, never lengthen it.
	if requested > 0 && (ttl == 0 || requested < ttl) {
		ttl = requested
	}
	return ttl
}

type FollowupFilter struct {
	State  domain.FollowupState
	States []domain.FollowupState
	RunID  string
	TaskID string
	Limit  int
}

const followupSelect = `SELECT f.id, f.run_id, f.task_id, COALESCE(t.name, ''), f.proposal_key, f.title,
f.finding_summary, f.finding_evidence, f.finding_impact, f.severity, f.kind, f.size, f.repository,
f.profile_id, COALESCE(NULLIF(r.execution_profile_id, ''), t.execution_profile_id, ''), COALESCE(r.provider_account_id, ''),
f.proposed_prompt, f.edited_prompt, f.report_url, f.state, f.read_at, f.seen_count,
f.snoozed_until, f.expires_at, f.queued_task_id, f.queued_profile_id, f.dismissed_reason,
f.created_at, f.updated_at, f.acted_at
FROM followups f LEFT JOIN tasks t ON t.id = f.task_id LEFT JOIN runs r ON r.id = f.run_id`

const followupOrder = ` ORDER BY CASE f.severity WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 ELSE 3 END,
f.created_at DESC, f.id`

// ProposeFollowups stores a finished run's proposals and returns how many
// new items it created.
func (d *DB) ProposeFollowups(
	ctx context.Context,
	runID string,
	proposals []domain.FollowupProposal,
	policy FollowupPolicy,
	now time.Time,
) (int, error) {
	if len(proposals) == 0 {
		return 0, nil
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin follow-ups: %w", err)
	}
	defer tx.Rollback()
	var taskID string
	var suggestionDiscovery bool
	if err := tx.QueryRowContext(ctx, `SELECT r.task_id, t.suggestion_schedule != ''
FROM runs r JOIN tasks t ON t.id = r.task_id WHERE r.id = ?`, runID).Scan(&taskID, &suggestionDiscovery); errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: run %q", ErrNotFound, runID)
	} else if err != nil {
		return 0, fmt.Errorf("read follow-up run: %w", err)
	}
	created := 0
	for _, p := range proposals {
		evidence, err := json.Marshal(nonNilStrings(p.Finding.Evidence))
		if err != nil {
			return 0, fmt.Errorf("encode evidence: %w", err)
		}
		ttl := policy.ttlFor(p.Severity, p.TTL)
		var expires any
		if ttl > 0 {
			expires = formatTime(now.Add(ttl))
		}
		var ttlSeconds any
		if ttl > 0 {
			ttlSeconds = int64(ttl / time.Second)
		}
		// Ordinary follow-ups refresh the open item with newer evidence,
		// unread again and expiry restarted. Scheduled suggestions also
		// match closed items so a later scan cannot undo an owner decision.
		var existing string
		var existingState domain.FollowupState
		err = tx.QueryRowContext(ctx, `SELECT id, state FROM followups
WHERE task_id = ? AND proposal_key = ? AND (? OR state IN ('proposed','snoozed'))
ORDER BY created_at DESC, id LIMIT 1`, taskID, p.Key, suggestionDiscovery).Scan(&existing, &existingState)
		if err == nil {
			// Scheduled discovery remembers the owner's decision for each key.
			// Open items retain their draft, read state, expiry and original
			// evidence; terminal items stay closed until explicitly restored.
			if suggestionDiscovery {
				if existingState == domain.FollowupProposed || existingState == domain.FollowupSnoozed {
					if _, err := tx.ExecContext(ctx, `UPDATE followups SET seen_count = seen_count + 1 WHERE id = ?`, existing); err != nil {
						return 0, fmt.Errorf("count repeated suggestion: %w", err)
					}
				}
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE followups SET run_id = ?, title = ?,
finding_summary = ?, finding_evidence = ?, finding_impact = ?, severity = ?, kind = ?, size = ?,
repository = ?, profile_id = ?, proposed_prompt = ?, report_url = ?, read_at = NULL,
seen_count = seen_count + 1, expires_at = ?, ttl_seconds = ?, updated_at = ? WHERE id = ?`,
				runID, p.Title, p.Finding.Summary, string(evidence), p.Finding.Impact, string(p.Severity),
				p.Kind, p.Size, p.Repository, p.ProfileID, p.Prompt, p.ReportURL, expires, ttlSeconds,
				formatTime(now), existing); err != nil {
				return 0, fmt.Errorf("refresh follow-up: %w", err)
			}
			continue
		} else if !errors.Is(err, sql.ErrNoRows) {
			return 0, fmt.Errorf("find matching follow-up: %w", err)
		}
		id := newFollowupID()
		if _, err := tx.ExecContext(ctx, `INSERT INTO followups(
id, run_id, task_id, proposal_key, title, finding_summary, finding_evidence, finding_impact, severity,
kind, size, repository, profile_id, proposed_prompt, report_url, state, expires_at, ttl_seconds,
created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'proposed',?,?,?,?)`,
			id, runID, taskID, p.Key, p.Title, p.Finding.Summary, string(evidence), p.Finding.Impact,
			string(p.Severity), p.Kind, p.Size, p.Repository, p.ProfileID, p.Prompt, p.ReportURL,
			expires, ttlSeconds, formatTime(now), formatTime(now)); err != nil {
			return 0, fmt.Errorf("store follow-up: %w", err)
		}
		created++
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit follow-ups: %w", err)
	}
	return created, nil
}

func (d *DB) ListFollowups(ctx context.Context, filter FollowupFilter) ([]domain.Followup, error) {
	var where []string
	var args []any
	states := filter.States
	if filter.State != "" {
		states = append(states, filter.State)
	}
	if len(states) > 0 {
		marks := make([]string, len(states))
		for i, s := range states {
			marks[i] = "?"
			args = append(args, string(s))
		}
		where = append(where, "f.state IN ("+strings.Join(marks, ",")+")")
	}
	if filter.RunID != "" {
		where = append(where, "f.run_id = ?")
		args = append(args, filter.RunID)
	}
	if filter.TaskID != "" {
		where = append(where, "f.task_id = ?")
		args = append(args, filter.TaskID)
	}
	query := followupSelect
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += followupOrder
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	query += " LIMIT ?"
	args = append(args, limit)
	rows, err := d.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list follow-ups: %w", err)
	}
	defer rows.Close()
	items := make([]domain.Followup, 0)
	for rows.Next() {
		item, err := scanFollowup(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (d *DB) GetFollowup(ctx context.Context, id string) (domain.Followup, error) {
	item, err := scanFollowup(d.db.QueryRowContext(ctx, followupSelect+` WHERE f.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Followup{}, fmt.Errorf("%w: follow-up %q", ErrNotFound, id)
	}
	return item, err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanFollowup(row rowScanner) (domain.Followup, error) {
	var item domain.Followup
	var evidence string
	var edited, readAt, snoozed, expires, queuedTask, queuedProfile, acted sql.NullString
	var created, updated string
	var severity, state string
	if err := row.Scan(&item.ID, &item.RunID, &item.TaskID, &item.TaskName, &item.Key, &item.Title,
		&item.Finding.Summary, &evidence, &item.Finding.Impact, &severity, &item.Kind, &item.Size,
		&item.Repository, &item.ProfileID, &item.SourceProfile, &item.SourceAccount,
		&item.ProposedPrompt, &edited, &item.ReportURL, &state, &readAt, &item.SeenCount,
		&snoozed, &expires, &queuedTask, &queuedProfile, &item.DismissedReason,
		&created, &updated, &acted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return item, err
		}
		return item, fmt.Errorf("scan follow-up: %w", err)
	}
	item.Severity = domain.FollowupSeverity(severity)
	item.State = domain.FollowupState(state)
	if err := json.Unmarshal([]byte(evidence), &item.Finding.Evidence); err != nil {
		return item, fmt.Errorf("decode follow-up evidence: %w", err)
	}
	item.Prompt = item.ProposedPrompt
	if edited.Valid {
		item.Prompt, item.Edited = edited.String, true
	}
	item.Read = readAt.Valid
	item.QueuedTaskID, item.QueuedProfileID = queuedTask.String, queuedProfile.String
	var err error
	if item.CreatedAt, err = parseStoredTime(created); err != nil {
		return item, err
	}
	if item.UpdatedAt, err = parseStoredTime(updated); err != nil {
		return item, err
	}
	for _, field := range []struct {
		src *sql.NullString
		dst **time.Time
	}{{&snoozed, &item.SnoozedUntil}, {&expires, &item.ExpiresAt}, {&acted, &item.ActedAt}} {
		if field.src.Valid {
			parsed, err := parseStoredTime(field.src.String)
			if err != nil {
				return item, err
			}
			*field.dst = &parsed
		}
	}
	return item, nil
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func newFollowupID() string {
	buf := make([]byte, 10)
	_, _ = rand.Read(buf)
	return "fu_" + hex.EncodeToString(buf)
}

// FollowupSelection picks follow-ups by id, by source run, or all open ones.
type FollowupSelection struct {
	IDs   []string
	RunID string
	All   bool
}

func (sel FollowupSelection) where() (string, []any, error) {
	switch {
	case len(sel.IDs) > 0:
		marks := make([]string, len(sel.IDs))
		args := make([]any, len(sel.IDs))
		for i, id := range sel.IDs {
			marks[i], args[i] = "?", id
		}
		return "id IN (" + strings.Join(marks, ",") + ")", args, nil
	case sel.RunID != "":
		return "run_id = ?", []any{sel.RunID}, nil
	case sel.All:
		return "1 = 1", nil, nil
	}
	return "", nil, fmt.Errorf("follow-ups are required: choose by id, run or all")
}

// MarkFollowupsRead clears the unread badge for the selected open
// follow-ups without acting on them.
func (d *DB) MarkFollowupsRead(ctx context.Context, sel FollowupSelection, now time.Time) error {
	where, args, err := sel.where()
	if err != nil {
		return err
	}
	args = append([]any{formatTime(now), formatTime(now)}, args...)
	if _, err := d.db.ExecContext(ctx, `UPDATE followups SET read_at = ?, updated_at = ?
WHERE read_at IS NULL AND state IN ('proposed','snoozed') AND `+where, args...); err != nil {
		return fmt.Errorf("mark follow-ups read: %w", err)
	}
	return nil
}

// DismissFollowup closes an open follow-up without queueing it.
func (d *DB) DismissFollowup(ctx context.Context, id, reason string, now time.Time) error {
	return d.transitionFollowup(ctx, id, `state = 'dismissed', dismissed_reason = ?`, []any{reason}, now, false)
}

// DismissProposedFollowup is the bulk-action variant: a concurrent snooze must
// not turn a visible selection into permission to dismiss a hidden item.
func (d *DB) DismissProposedFollowup(ctx context.Context, id string, now time.Time) error {
	return d.transitionFollowup(ctx, id, `state = 'dismissed', dismissed_reason = ?`, []any{""}, now, true)
}

// transitionFollowup acts on one open follow-up; acting also marks it read.
func (d *DB) transitionFollowup(ctx context.Context, id, set string, args []any, now time.Time, proposedOnly bool) error {
	stamp := formatTime(now)
	args = append(args, stamp, stamp, stamp, id, proposedOnly)
	result, err := d.db.ExecContext(ctx, `UPDATE followups SET `+set+`,
read_at = COALESCE(read_at, ?), acted_at = ?, updated_at = ? WHERE id = ? AND state IN ('proposed','snoozed') AND (NOT ? OR state = 'proposed')`, args...)
	if err != nil {
		return fmt.Errorf("update follow-up: %w", err)
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		if _, err := d.GetFollowup(ctx, id); err != nil {
			return err
		}
		return fmt.Errorf("%w: follow-up %q is no longer open", ErrConflict, id)
	}
	return nil
}

// FollowupSummary feeds the inbox badge. Snoozed items count once due.
type FollowupSummary struct {
	Open       int                             `json:"open"`
	Unread     int                             `json:"unread"`
	UnreadHigh int                             `json:"unread_high"`
	Snoozed    int                             `json:"snoozed"`
	BySeverity map[domain.FollowupSeverity]int `json:"by_severity"`
}

func (d *DB) FollowupSummary(ctx context.Context) (FollowupSummary, error) {
	summary := FollowupSummary{BySeverity: map[domain.FollowupSeverity]int{}}
	rows, err := d.db.QueryContext(ctx, `SELECT state, severity, read_at IS NULL, COUNT(*) FROM followups
WHERE state IN ('proposed','snoozed') GROUP BY state, severity, read_at IS NULL`)
	if err != nil {
		return summary, fmt.Errorf("summarise follow-ups: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var state, severity string
		var unread bool
		var count int
		if err := rows.Scan(&state, &severity, &unread, &count); err != nil {
			return summary, fmt.Errorf("scan follow-up summary: %w", err)
		}
		if state == string(domain.FollowupSnoozed) {
			summary.Snoozed += count
			continue
		}
		summary.Open += count
		summary.BySeverity[domain.FollowupSeverity(severity)] += count
		if unread {
			summary.Unread += count
			if domain.FollowupSeverity(severity).Rank() <= domain.SeverityHigh.Rank() {
				summary.UnreadHigh += count
			}
		}
	}
	return summary, rows.Err()
}

// SaveFollowupPrompt stores an edited agent prompt for an open follow-up.
// Saving the proposed text again clears the edit.
func (d *DB) SaveFollowupPrompt(ctx context.Context, id, prompt string, now time.Time) error {
	if err := validateFollowupPrompt(prompt); err != nil {
		return err
	}
	result, err := d.db.ExecContext(ctx, saveFollowupPromptSQL, prompt, prompt, prompt, formatTime(now), formatTime(now), id)
	return d.requireOpenChange(ctx, id, result, err, "save follow-up prompt")
}

const saveFollowupPromptSQL = `UPDATE followups SET
edited_prompt = CASE WHEN ? = proposed_prompt THEN NULL ELSE ? END,
edited_at = CASE WHEN ? = proposed_prompt THEN NULL ELSE ? END, updated_at = ?
WHERE id = ? AND state IN ('proposed','snoozed')`

func validateFollowupPrompt(prompt string) error {
	if strings.TrimSpace(prompt) == "" {
		return fmt.Errorf("prompt is required")
	}
	if len(prompt) > MaxFollowupPromptBytes {
		return fmt.Errorf("prompt must be at most %d bytes", MaxFollowupPromptBytes)
	}
	return nil
}

// ResetFollowupPrompt returns to the prompt the run proposed.
func (d *DB) ResetFollowupPrompt(ctx context.Context, id string, now time.Time) error {
	result, err := d.db.ExecContext(ctx, `UPDATE followups SET edited_prompt = NULL, edited_at = NULL, updated_at = ?
WHERE id = ? AND state IN ('proposed','snoozed')`, formatTime(now), id)
	return d.requireOpenChange(ctx, id, result, err, "reset follow-up prompt")
}

func (d *DB) requireOpenChange(ctx context.Context, id string, result sql.Result, err error, action string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", action, err)
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		if _, err := d.GetFollowup(ctx, id); err != nil {
			return err
		}
		return fmt.Errorf("%w: follow-up %q is no longer open", ErrConflict, id)
	}
	return nil
}

// SnoozeFollowup hides an open follow-up until a time. Snoozing pauses its
// expiry: the time left is kept and restarts when it wakes.
func (d *DB) SnoozeFollowup(ctx context.Context, id string, until, now time.Time) error {
	if !until.After(now) {
		return fmt.Errorf("snooze must be in the future")
	}
	stamp := formatTime(now)
	return d.transitionFollowup(ctx, id, `state = 'snoozed', snoozed_until = ?,
ttl_seconds = CASE WHEN expires_at IS NULL THEN ttl_seconds
  ELSE MAX(0, CAST(ROUND((julianday(expires_at) - julianday(?)) * 86400) AS INTEGER)) END,
expires_at = NULL`, []any{formatTime(until), stamp}, now, false)
}

// RestoreFollowup reopens a dismissed or expired follow-up as unread, with a
// fresh expiry under the current policy.
func (d *DB) RestoreFollowup(ctx context.Context, id string, policy FollowupPolicy, now time.Time) error {
	item, err := d.GetFollowup(ctx, id)
	if err != nil {
		return err
	}
	if item.State != domain.FollowupDismissed && item.State != domain.FollowupExpired {
		return fmt.Errorf("%w: only dismissed or expired follow-ups can be restored", ErrConflict)
	}
	var expires, ttlSeconds any
	if ttl := policy.ttlFor(item.Severity, 0); ttl > 0 {
		expires, ttlSeconds = formatTime(now.Add(ttl)), int64(ttl/time.Second)
	}
	_, err = d.db.ExecContext(ctx, `UPDATE followups SET state = 'proposed', read_at = NULL, acted_at = NULL,
dismissed_reason = '', expires_at = ?, ttl_seconds = ?, updated_at = ? WHERE id = ? AND state IN ('dismissed','expired')`,
		expires, ttlSeconds, formatTime(now), id)
	if err != nil {
		return fmt.Errorf("restore follow-up: %w", err)
	}
	return nil
}

type FollowupSweep struct {
	Woken   int `json:"woken"`
	Expired int `json:"expired"`
}

// SweepFollowups wakes snoozed follow-ups that are due (unread, with their
// remaining time restored) and expires untouched ones past their expiry.
func (d *DB) SweepFollowups(ctx context.Context, now time.Time) (FollowupSweep, error) {
	var sweep FollowupSweep
	stamp := formatTime(now)
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return sweep, fmt.Errorf("begin follow-up sweep: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id, snoozed_until, ttl_seconds FROM followups
WHERE state = 'snoozed' AND snoozed_until <= ?`, stamp)
	if err != nil {
		return sweep, fmt.Errorf("find due snoozes: %w", err)
	}
	type due struct {
		id    string
		until string
		ttl   sql.NullInt64
	}
	var wake []due
	for rows.Next() {
		var item due
		if err := rows.Scan(&item.id, &item.until, &item.ttl); err != nil {
			rows.Close()
			return sweep, fmt.Errorf("scan due snooze: %w", err)
		}
		wake = append(wake, item)
	}
	rows.Close()
	for _, item := range wake {
		until, err := parseStoredTime(item.until)
		if err != nil {
			return sweep, err
		}
		// The time left restarts when it actually wakes, even if Redline was
		// not running when the snooze ended.
		if now.After(until) {
			until = now
		}
		var expires any
		if item.ttl.Valid && item.ttl.Int64 > 0 {
			expires = formatTime(until.Add(time.Duration(item.ttl.Int64) * time.Second))
		}
		if _, err := tx.ExecContext(ctx, `UPDATE followups SET state = 'proposed', snoozed_until = NULL,
read_at = NULL, expires_at = ?, updated_at = ? WHERE id = ?`, expires, stamp, item.id); err != nil {
			return sweep, fmt.Errorf("wake follow-up: %w", err)
		}
		sweep.Woken++
	}
	result, err := tx.ExecContext(ctx, `UPDATE followups SET state = 'expired', updated_at = ?
WHERE state = 'proposed' AND expires_at IS NOT NULL AND expires_at <= ?`, stamp, stamp)
	if err != nil {
		return sweep, fmt.Errorf("expire follow-ups: %w", err)
	}
	expired, _ := result.RowsAffected()
	sweep.Expired = int(expired)
	return sweep, tx.Commit()
}

// MaxFollowupPromptBytes bounds a follow-up's agent prompt.
const MaxFollowupPromptBytes = 16 * 1024

// QueueFollowupRequest is how one follow-up becomes a job. The caller has
// already resolved which profile it runs on.
type QueueFollowupRequest struct {
	// ProposedOnly limits bulk actions to items still visible in the open inbox.
	ProposedOnly bool
	// FallbackProfileIDs are owner-approved alternatives, stored with the task
	// in the same transaction as the inbox transition.
	FallbackProfileIDs []string
	ProfileID          string
	// Prompt, when set, is saved as the edited prompt in the queue transaction.
	Prompt string
	Note   string
	// Footer is the provenance block appended to the prompt.
	Footer   string
	Priority int
	Tier     domain.DispatchTier
}

// QueueFollowup creates a one-off task from an open follow-up and marks the
// follow-up queued, in one transaction.
func (d *DB) QueueFollowup(ctx context.Context, id string, request QueueFollowupRequest, now time.Time) (domain.Task, error) {
	if request.Prompt != "" {
		if err := validateFollowupPrompt(request.Prompt); err != nil {
			return domain.Task{}, err
		}
	}
	if request.ProfileID == "" {
		return domain.Task{}, fmt.Errorf("profile is required to queue a follow-up")
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Task{}, fmt.Errorf("begin queue follow-up: %w", err)
	}
	defer tx.Rollback()
	// Read the current draft under the same transaction that claims the item.
	// A concurrent editor must either finish before this read or see it queued.
	item, err := scanFollowup(tx.QueryRowContext(ctx, followupSelect+` WHERE f.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Task{}, fmt.Errorf("%w: follow-up %q", ErrNotFound, id)
	}
	if err != nil {
		return domain.Task{}, err
	}
	if (item.State != domain.FollowupProposed && item.State != domain.FollowupSnoozed) || (request.ProposedOnly && item.State != domain.FollowupProposed) {
		return domain.Task{}, fmt.Errorf("%w: follow-up %q is %s", ErrConflict, id, item.State)
	}
	var profileID string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM execution_profiles WHERE id = ?`, request.ProfileID).Scan(&profileID); errors.Is(err, sql.ErrNoRows) {
		return domain.Task{}, ErrNotFound
	} else if err != nil {
		return domain.Task{}, fmt.Errorf("read follow-up profile: %w", err)
	}
	stamp := formatTime(now)
	if request.Prompt != "" {
		if _, err := tx.ExecContext(ctx, saveFollowupPromptSQL, request.Prompt, request.Prompt, request.Prompt, stamp, stamp, id); err != nil {
			return domain.Task{}, fmt.Errorf("save queued follow-up prompt: %w", err)
		}
		item.Prompt = request.Prompt
	}
	sections := []string{strings.TrimSpace(item.Prompt)}
	if note := strings.TrimSpace(request.Note); note != "" {
		sections = append(sections, "## Note from the owner\n"+note)
	}
	if footer := strings.TrimSpace(request.Footer); footer != "" {
		sections = append(sections, "---\n"+footer)
	}
	tier := request.Tier
	if tier == "" {
		tier = domain.DispatchBehind
	}
	priority := request.Priority
	if priority == 0 {
		priority = 80
	}
	task := domain.Task{
		ID:   "followup-" + strings.TrimPrefix(item.ID, "fu_"),
		Name: followupTaskName(item.Title), Prompt: strings.Join(sections, "\n\n"),
		Priority: priority, ExecutionProfileID: request.ProfileID, FallbackExecutionProfileIDs: request.FallbackProfileIDs, Type: domain.OneOff,
		DispatchTier: tier, State: domain.Queued,
	}
	if err := validateTaskDefinition(task); err != nil {
		return domain.Task{}, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE followups SET state = 'queued', queued_task_id = ?,
queued_profile_id = ?, snoozed_until = NULL, read_at = COALESCE(read_at, ?), acted_at = ?, updated_at = ?
WHERE id = ? AND state IN ('proposed','snoozed') AND (NOT ? OR state = 'proposed')`, task.ID, request.ProfileID, stamp, stamp, stamp, id, request.ProposedOnly)
	if err != nil {
		return domain.Task{}, fmt.Errorf("mark follow-up queued: %w", err)
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return domain.Task{}, fmt.Errorf("%w: follow-up %q is no longer open", ErrConflict, id)
	}
	if err := insertTask(ctx, tx, task, now); err != nil {
		return domain.Task{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Task{}, fmt.Errorf("commit queue follow-up: %w", err)
	}
	return d.GetTask(ctx, task.ID)
}

// UndoQueueFollowup removes the job a follow-up queued, as long as it has
// not started, and reopens the follow-up.
func (d *DB) UndoQueueFollowup(ctx context.Context, id string, now time.Time) error {
	item, err := d.GetFollowup(ctx, id)
	if err != nil {
		return err
	}
	if item.State != domain.FollowupQueued || item.QueuedTaskID == "" {
		return fmt.Errorf("%w: follow-up %q is not queued", ErrConflict, id)
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin undo queue: %w", err)
	}
	defer tx.Rollback()
	var started int
	if err := tx.QueryRowContext(ctx, `SELECT
(SELECT COUNT(*) FROM runs WHERE task_id = ?) +
(SELECT COUNT(*) FROM scheduler_decisions WHERE selected_task_id = ?) +
(SELECT COUNT(*) FROM dispatch_attempts WHERE selected_task_id = ? OR requested_task_id = ?)`,
		item.QueuedTaskID, item.QueuedTaskID, item.QueuedTaskID, item.QueuedTaskID).Scan(&started); err != nil {
		return fmt.Errorf("check follow-up job history: %w", err)
	}
	if started > 0 {
		return fmt.Errorf("%w: the follow-up job has already started", ErrConflict)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, item.QueuedTaskID); err != nil {
		return fmt.Errorf("remove follow-up job: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE followups SET state = 'proposed', queued_task_id = NULL,
queued_profile_id = NULL, acted_at = NULL, updated_at = ? WHERE id = ?`, formatTime(now), id); err != nil {
		return fmt.Errorf("reopen follow-up: %w", err)
	}
	return tx.Commit()
}

func followupTaskName(title string) string {
	name := "Follow-up: " + title
	if runes := []rune(name); len(runes) > 120 {
		name = string(runes[:119]) + "…"
	}
	return name
}

// FollowupSettings returns the stored settings document, if any. The
// followups package owns its shape and defaults.
func (d *DB) FollowupSettings(ctx context.Context) ([]byte, bool, error) {
	var raw string
	err := d.db.QueryRowContext(ctx, `SELECT settings FROM followup_settings WHERE id = 1`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read follow-up settings: %w", err)
	}
	return []byte(raw), true, nil
}

func (d *DB) SaveFollowupSettings(ctx context.Context, raw []byte, now time.Time) error {
	if _, err := d.db.ExecContext(ctx, `INSERT INTO followup_settings(id, settings, updated_at) VALUES (1, ?, ?)
ON CONFLICT(id) DO UPDATE SET settings = excluded.settings, updated_at = excluded.updated_at`, string(raw), formatTime(now)); err != nil {
		return fmt.Errorf("save follow-up settings: %w", err)
	}
	return nil
}

// TaskFollowupTTLDays is a job's own expiry for the follow-ups it proposes;
// nil uses the global setting, 0 never expires.
func (d *DB) TaskFollowupTTLDays(ctx context.Context, taskID string) (*int, error) {
	var days sql.NullInt64
	err := d.db.QueryRowContext(ctx, `SELECT followup_ttl FROM tasks WHERE id = ?`, taskID).Scan(&days)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: task %q", ErrNotFound, taskID)
	}
	if err != nil {
		return nil, fmt.Errorf("read task follow-up expiry: %w", err)
	}
	if !days.Valid {
		return nil, nil
	}
	value := int(days.Int64)
	return &value, nil
}

func (d *DB) SetTaskFollowupTTLDays(ctx context.Context, taskID string, days *int, now time.Time) error {
	var value any
	if days != nil {
		if *days < 0 {
			return fmt.Errorf("follow-up expiry must be zero (never) or more days")
		}
		value = *days
	}
	result, err := d.db.ExecContext(ctx, `UPDATE tasks SET followup_ttl = ?, updated_at = ? WHERE id = ?`, value, formatTime(now), taskID)
	if err != nil {
		return fmt.Errorf("set task follow-up expiry: %w", err)
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return fmt.Errorf("%w: task %q", ErrNotFound, taskID)
	}
	return nil
}
