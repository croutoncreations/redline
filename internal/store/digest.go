package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
)

var ErrDigestSequence = errors.New("invalid digest sequence")

// Digest is a bounded, consistent view of results since the last explicit
// acknowledgement. Reading it never changes the checkpoint or run read badges.
type Digest struct {
	CheckedThrough  int64       `json:"checked_through"`
	ThroughSequence int64       `json:"through_sequence"`
	CheckedAt       *string     `json:"checked_at,omitempty"`
	Total           int         `json:"total"`
	Completed       int         `json:"completed"`
	Failed          int         `json:"failed"`
	Waiting         int         `json:"waiting"`
	InProgress      int         `json:"in_progress"`
	More            bool        `json:"more"`
	Runs            []DigestRun `json:"runs"`
}

type DigestRun struct {
	domain.Run
	TaskName      string           `json:"task_name"`
	TaskState     domain.TaskState `json:"task_state"`
	OpenFollowups int              `json:"open_followups"`
}

// RunDigest reads the cursor, counts and page in one snapshot. A completion
// committed while the caller reads this page remains after through_sequence.
func (d *DB) RunDigest(ctx context.Context) (Digest, error) {
	out := Digest{Runs: []DigestRun{}}
	tx, err := d.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `SELECT through_sequence, checked_at FROM digest_checkpoint WHERE id = 1`).Scan(&out.CheckedThrough, &out.CheckedAt); err != nil {
		return out, err
	}
	out.ThroughSequence = out.CheckedThrough
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(state='completed' AND COALESCE(activity_outcome,'') != 'waiting_for_capacity'),0), COALESCE(SUM(state='failed' AND COALESCE(activity_outcome,'') != 'waiting_for_capacity'),0), COALESCE(SUM(activity_outcome='waiting_for_capacity'),0) FROM runs WHERE completion_sequence > ?`, out.CheckedThrough).Scan(&out.Total, &out.Completed, &out.Failed, &out.Waiting); err != nil {
		return out, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE state IN ('preparing','running')`).Scan(&out.InProgress); err != nil {
		return out, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(completion_sequence), ?) FROM (SELECT completion_sequence FROM runs WHERE completion_sequence > ? ORDER BY completion_sequence LIMIT 20)`, out.CheckedThrough, out.CheckedThrough).Scan(&out.ThroughSequence); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, runSelect+` WHERE completion_sequence > ? AND completion_sequence <= ? ORDER BY completion_sequence`, out.CheckedThrough, out.ThroughSequence)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			rows.Close()
			return out, err
		}
		out.Runs = append(out.Runs, DigestRun{Run: run})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	for i := range out.Runs {
		run := &out.Runs[i]
		if err := tx.QueryRowContext(ctx, `SELECT name,state FROM tasks WHERE id=?`, run.TaskID).Scan(&run.TaskName, &run.TaskState); err != nil && err != sql.ErrNoRows {
			return out, err
		}
		if run.TaskName == "" {
			run.TaskName = run.TaskID
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM followups WHERE run_id=? AND state='proposed'`, run.ID).Scan(&run.OpenFollowups); err != nil {
			return out, err
		}
	}
	out.More = out.Total > len(out.Runs)
	return out, tx.Commit()
}

// AcknowledgeDigest advances monotonically to the page the user saw. It must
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
