package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
)

var ErrDigestSequence = errors.New("invalid digest sequence")

// Digest is a bounded, consistent view of results since the last explicit
// acknowledgement. Reading it never changes the checkpoint or run read badges.
type Digest struct {
	CacheScope      string         `json:"cache_scope,omitempty"`
	GeneratedAt     string         `json:"generated_at"`
	CheckedThrough  int64          `json:"checked_through"`
	ThroughSequence int64          `json:"through_sequence"`
	CheckedAt       *string        `json:"checked_at,omitempty"`
	Total           int            `json:"total"`
	Completed       int            `json:"completed"`
	Failed          int            `json:"failed"`
	Waiting         int            `json:"waiting"`
	InProgress      int            `json:"in_progress"`
	More            bool           `json:"more"`
	Runs            []DigestRun    `json:"runs"`
	Briefing        DigestBriefing `json:"briefing"`
}

type DigestRun struct {
	domain.Run
	TaskName      string           `json:"task_name"`
	TaskState     domain.TaskState `json:"task_state"`
	OpenFollowups int              `json:"open_followups"`
}

// DigestBriefing counts logical jobs across the entire snapshot interval. Detail
// lists are bounded; omitted jobs are still included in counts and acknowledgement.
// TotalJobs and outcome counts cover the interval; NeedsYou counts all currently
// failed jobs, including previously acknowledged results still awaiting resolution.
type DigestBriefing struct {
	Headline       string                `json:"headline"`
	Summary        []string              `json:"summary"`
	SummarySources []DigestSummarySource `json:"summary_sources"`
	TotalJobs      int                   `json:"total_jobs"`
	Counts         DigestJobCounts       `json:"counts"`
	NeedsYou       []DigestJob           `json:"needs_you"`
	Outcomes       []DigestJob           `json:"outcomes"`
	Background     DigestBackground      `json:"background"`
	OmittedJobs    int                   `json:"omitted_jobs"`
	OmittedCounts  DigestJobCounts       `json:"omitted_counts"`
}
type DigestSummarySource struct {
	TaskName string `json:"task_name"`
	TaskID   string `json:"task_id"`
	RunID    string `json:"run_id"`
}

type DigestJobCounts struct {
	Completed int `json:"completed"`
	NeedsYou  int `json:"needs_you"`
	Running   int `json:"running"`
	Waiting   int `json:"waiting"`
	Stopped   int `json:"stopped"`
}
type DigestBackground struct {
	InProgress    int `json:"in_progress"`
	OpenFollowups int `json:"open_followups"`
}
type DigestJob struct {
	TaskID        string               `json:"task_id"`
	TaskName      string               `json:"task_name"`
	TaskState     domain.TaskState     `json:"task_state"`
	RunID         string               `json:"run_id"`
	Status        string               `json:"status"`
	Attempts      int                  `json:"attempts"`
	Summary       string               `json:"summary"`
	Reason        string               `json:"reason,omitempty"`
	Artifacts     []domain.RunArtifact `json:"artifacts"`
	Warnings      []string             `json:"warnings"`
	OpenFollowups int                  `json:"open_followups"`
}

// Current task state wins over old attempts: a queued retry or active run is
// background work, not a failure requiring the owner. A recurring job whose last
// attempt succeeded remains a completed outcome while awaiting its next schedule.
const digestJobs = `WITH period AS (
 SELECT task_id, COUNT(*) attempts, MAX(completion_sequence) sequence FROM runs
 WHERE completion_sequence > ? AND completion_sequence <= ? GROUP BY task_id
), grouped AS (
 SELECT * FROM period
 UNION ALL
 SELECT t.id, 0, MAX(r.completion_sequence) FROM tasks t JOIN runs r ON r.task_id=t.id
 WHERE t.state='failed' AND NOT EXISTS (SELECT 1 FROM period p WHERE p.task_id=t.id)
 AND r.completion_sequence IS NOT NULL GROUP BY t.id
), jobs AS (
 SELECT g.*, r.id run_id, t.name task_name, t.state task_state,
 CASE WHEN t.state='running' THEN 'running'
 WHEN t.state='disabled' THEN 'stopped'
 WHEN t.state='failed' THEN 'needs_you'
 WHEN r.state='completed' THEN 'completed'
 WHEN t.state='queued' THEN 'waiting'
 ELSE 'needs_you' END status,
 (SELECT COUNT(*) FROM followups f WHERE f.task_id=g.task_id AND f.state='proposed') open_followups
 FROM grouped g JOIN runs r ON r.completion_sequence=g.sequence JOIN tasks t ON t.id=g.task_id
) `

// RunDigest reads the cursor, full-interval aggregates and bounded evidence in
// one snapshot. Concurrent completions remain beyond through_sequence.
func (d *DB) RunDigest(ctx context.Context) (Digest, error) {
	out := Digest{Runs: []DigestRun{}, Briefing: DigestBriefing{Summary: []string{}, SummarySources: []DigestSummarySource{}, NeedsYou: []DigestJob{}, Outcomes: []DigestJob{}}}
	tx, err := d.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `SELECT through_sequence, checked_at FROM digest_checkpoint WHERE id=1`).Scan(&out.CheckedThrough, &out.CheckedAt); err != nil {
		return out, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(completion_sequence),?) FROM runs`, out.CheckedThrough).Scan(&out.ThroughSequence); err != nil {
		return out, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(state='completed' AND COALESCE(activity_outcome,'') != 'waiting_for_capacity'),0), COALESCE(SUM(state='failed' AND COALESCE(activity_outcome,'') != 'waiting_for_capacity'),0), COALESCE(SUM(activity_outcome='waiting_for_capacity'),0) FROM runs WHERE completion_sequence > ? AND completion_sequence <= ?`, out.CheckedThrough, out.ThroughSequence).Scan(&out.Total, &out.Completed, &out.Failed, &out.Waiting); err != nil {
		return out, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE state IN ('preparing','running')`).Scan(&out.InProgress); err != nil {
		return out, err
	}
	b := &out.Briefing
	b.Background.InProgress = out.InProgress
	c := &b.Counts
	var allJobs int
	if err := tx.QueryRowContext(ctx, digestJobs+`SELECT COUNT(*), COALESCE(SUM(attempts>0),0), COALESCE(SUM(status='completed' AND attempts>0),0), COALESCE(SUM(status='needs_you'),0), COALESCE(SUM(status='running' AND attempts>0),0), COALESCE(SUM(status='waiting' AND attempts>0),0), COALESCE(SUM(status='stopped' AND attempts>0),0) FROM jobs`, out.CheckedThrough, out.ThroughSequence).Scan(&allJobs, &b.TotalJobs, &c.Completed, &c.NeedsYou, &c.Running, &c.Waiting, &c.Stopped); err != nil {
		return out, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM followups WHERE state='proposed'`).Scan(&b.Background.OpenFollowups); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, digestJobs+`SELECT task_id,task_name,task_state,run_id,status,attempts,open_followups FROM jobs ORDER BY (status='needs_you') DESC, sequence DESC, task_id LIMIT 100`, out.CheckedThrough, out.ThroughSequence)
	if err != nil {
		return out, err
	}
	jobs := []DigestJob{}
	for rows.Next() {
		var j DigestJob
		if err := rows.Scan(&j.TaskID, &j.TaskName, &j.TaskState, &j.RunID, &j.Status, &j.Attempts, &j.OpenFollowups); err != nil {
			rows.Close()
			return out, err
		}
		if j.TaskName == "" {
			j.TaskName = j.TaskID
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	b.OmittedCounts = b.Counts
	for _, j := range jobs {
		switch j.Status {
		case "completed":
			b.OmittedCounts.Completed--
		case "needs_you":
			b.OmittedCounts.NeedsYou--
		case "running":
			b.OmittedCounts.Running--
		case "waiting":
			b.OmittedCounts.Waiting--
		case "stopped":
			b.OmittedCounts.Stopped--
		}
		run, err := scanRun(tx.QueryRowContext(ctx, runSelect+` WHERE id=?`, j.RunID))
		if err != nil {
			return out, err
		}
		out.Runs = append(out.Runs, DigestRun{Run: run, TaskName: j.TaskName, TaskState: j.TaskState, OpenFollowups: j.OpenFollowups})
		j.Summary = digestExcerpt(run.Summary, 200)
		if j.Status == "needs_you" {
			j.Reason = digestExcerpt(run.Error, 200)
		}
		j.Warnings = []string{}
		for _, warning := range run.Warnings {
			if len(j.Warnings) == 5 {
				break
			}
			j.Warnings = append(j.Warnings, digestExcerpt(warning, 200))
		}
		j.Artifacts = append([]domain.RunArtifact{}, run.Artifacts...)
		if len(j.Artifacts) > 5 {
			j.Artifacts = j.Artifacts[:5]
		}
		if j.Status == "needs_you" {
			b.NeedsYou = append(b.NeedsYou, j)
		} else {
			b.Outcomes = append(b.Outcomes, j)
		}
	}
	b.OmittedJobs = allJobs - len(jobs)
	// Completed reports lead the briefing even when persistent failures occupy
	// every detail slot. These three snippets are independently bounded in SQL.
	summaries, err := tx.QueryContext(ctx, digestJobs+`SELECT j.task_name,j.task_id,j.run_id,COALESCE(r.activity_summary,'') FROM jobs j JOIN runs r ON r.id=j.run_id WHERE j.status='completed' AND j.attempts>0 AND TRIM(COALESCE(r.activity_summary,''))!='' ORDER BY j.sequence DESC,j.task_id LIMIT 3`, out.CheckedThrough, out.ThroughSequence)
	if err != nil {
		return out, err
	}
	for summaries.Next() {
		var name, id, runID, summary string
		if err := summaries.Scan(&name, &id, &runID, &summary); err != nil {
			summaries.Close()
			return out, err
		}
		if name == "" {
			name = id
		}
		b.Summary = append(b.Summary, fmt.Sprintf("%s — job reports: %s", name, digestExcerpt(summary, 200)))
		b.SummarySources = append(b.SummarySources, DigestSummarySource{TaskID: id, RunID: runID, TaskName: name})
	}
	if err := summaries.Err(); err != nil {
		summaries.Close()
		return out, err
	}
	summaries.Close()
	b.Headline = "No new results since your last visit."
	headline := []string{}
	if b.TotalJobs == 1 {
		headline = append(headline, "1 job result ready.")
	} else if b.TotalJobs > 1 {
		headline = append(headline, fmt.Sprintf("%d job results ready.", b.TotalJobs))
	}
	if c.NeedsYou == 1 {
		headline = append(headline, "1 job needs your attention.")
	} else if c.NeedsYou > 1 {
		headline = append(headline, fmt.Sprintf("%d jobs need your attention.", c.NeedsYou))
	}
	if len(headline) > 0 {
		b.Headline = strings.Join(headline, " ")
	}

	return out, tx.Commit()
}

func digestExcerpt(value string, limit int) string {
	value = strings.Join(strings.Fields(value), " ")
	chars := []rune(value)
	if len(chars) > limit {
		return string(chars[:limit]) + "…"
	}
	return value
}

// AcknowledgeDigest advances monotonically to the briefing the user saw. It must
// never use the latest cursor at acknowledgement time or mark unseen runs read.
func (d *DB) AcknowledgeDigest(ctx context.Context, through int64, now time.Time) error {
	if through < 0 {
		return fmt.Errorf("digest sequence must not be negative: %w", ErrDigestSequence)
	}
	result, err := d.db.ExecContext(ctx, `UPDATE digest_checkpoint SET through_sequence=MAX(through_sequence, ?), checked_at=CASE WHEN ? > through_sequence THEN ? ELSE checked_at END WHERE id=1 AND ? <= (SELECT COALESCE(MAX(completion_sequence),0) FROM runs)`, through, through, formatTime(now), through)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("digest sequence is ahead of completed work: %w", ErrDigestSequence)
	}
	return nil
}
