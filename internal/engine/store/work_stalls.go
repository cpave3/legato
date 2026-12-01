package store

import (
	"context"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// What the progress clock keeps (LEG-741): what a review loop waits on, what
// was done about stalls, and how long checks take.

// AuthorStop is when a loop's agent author was first seen stopped, its
// activity mark then, and whether the loop said so.
type AuthorStop struct {
	Since time.Time
	Mark  int64
	Told  bool
}

// SetReviewLoopWaiting keeps what the host task's open loop waits on, since
// at unless it waited on that already; "" for nothing.
func (s *Store) SetReviewLoopWaiting(ctx context.Context, hostTask, on string, at time.Time) error {
	since := ""
	if on != "" {
		since = at.UTC().Format(time.RFC3339)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE review_loops SET waiting_on = ?1, waiting_since = ?2
		WHERE host_task = ?3 AND state = 'open' AND waiting_on <> ?1`, on, since, hostTask)
	return err
}

// ReviewLoopWaiting is what the host task's open loop waits on, "" for
// nothing.
func (s *Store) ReviewLoopWaiting(ctx context.Context, hostTask string) (string, error) {
	on, err := selectAllWork[string](ctx, s, `SELECT waiting_on FROM review_loops WHERE host_task = ? AND state = 'open' ORDER BY created_at DESC LIMIT 1`, hostTask)
	if err != nil || len(on) == 0 {
		return "", err
	}
	return on[0], nil
}

// SetReviewLoopAuthorStop keeps that the host task's open loop's author
// stopped, the zero value that it did not.
func (s *Store) SetReviewLoopAuthorStop(ctx context.Context, hostTask string, stop AuthorStop) error {
	since := ""
	if !stop.Since.IsZero() {
		since = stop.Since.UTC().Format(time.RFC3339Nano)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE review_loops SET author_stopped_at = ?1, author_stopped_mark = ?2, author_stopped_told = ?3
		WHERE host_task = ?4 AND state = 'open' AND (author_stopped_at <> ?1 OR author_stopped_mark <> ?2 OR author_stopped_told <> ?3)`, since, stop.Mark, stop.Told, hostTask)
	return err
}

// ReviewLoopAuthorStop is the host task's open loop's, ok false for none.
func (s *Store) ReviewLoopAuthorStop(ctx context.Context, hostTask string) (stop AuthorStop, ok bool, err error) {
	rows, err := selectAllWork[ReviewLoop](ctx, s, `SELECT * FROM review_loops WHERE host_task = ? AND state = 'open' ORDER BY created_at DESC LIMIT 1`, hostTask)
	if err != nil || len(rows) == 0 || rows[0].AuthorStoppedAt == "" {
		return AuthorStop{}, false, err
	}
	since, err := time.Parse(time.RFC3339Nano, rows[0].AuthorStoppedAt)
	return AuthorStop{Since: since, Mark: rows[0].AuthorStoppedMark, Told: rows[0].AuthorStoppedTold}, err == nil, err
}

// The kinds of act about a stall.
const (
	WorkStallTry   = "try"
	WorkStallNudge = "nudge"
)

// WorkStallAct is something done about a stall of a work item.
type WorkStallAct struct {
	ID       int64  `db:"id"`
	TaskID   string `db:"task_id"`
	StallKey string `db:"stall_key"`
	Kind     string `db:"kind"`
	Act      string `db:"act"`
	DoneBy   string `db:"done_by"`
	Detail   string `db:"detail"`
	// MovedAt is when the stall's thread had last moved.
	MovedAt string `db:"moved_at"`
	At      string `db:"at"`
}

// AddWorkStallAct keeps an act, with what the log of states says of it.
// Refused (ErrConflict) when the stall has an act of that kind after since,
// so that two at once are one.
func (s *Store) AddWorkStallAct(ctx context.Context, act WorkStallAct, since time.Time, log WorkStateChange) (int64, error) {
	var id int64
	err := withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		result, err := tx.ExecContext(ctx, `INSERT INTO work_stall_acts (task_id, stall_key, kind, act, done_by, detail, at, moved_at)
			SELECT ?1, ?2, ?3, ?4, ?5, ?6, ?7, ?9
			WHERE NOT EXISTS (SELECT 1 FROM work_stall_acts WHERE task_id = ?1 AND stall_key = ?2 AND kind = ?3 AND at > ?8)`,
			act.TaskID, act.StallKey, act.Kind, act.Act, act.DoneBy, act.Detail, act.At, since.UTC().Format(time.RFC3339), act.MovedAt)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n == 0 {
			return ErrConflict
		}
		if id, err = result.LastInsertId(); err != nil {
			return err
		}
		return insertWork(ctx, tx, insertWorkStateLog, []WorkStateChange{log})
	})
	return id, err
}

// UndoWorkStallAct drops an act that could not be done, with its line in the
// log of states.
func (s *Store) UndoWorkStallAct(ctx context.Context, id int64, log WorkStateChange) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM work_stall_acts WHERE id = ?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM work_state_log WHERE id = (SELECT MAX(id) FROM work_state_log WHERE task_id = ? AND cause = ? AND reason = ? AND at = ?)`,
			log.TaskID, log.Cause, log.Reason, log.At)
		return err
	})
}

// ListWorkStallActs are the acts about the given cards' stalls, oldest first.
func (s *Store) ListWorkStallActs(ctx context.Context, taskIDs []string) ([]WorkStallAct, error) {
	return selectWork[WorkStallAct](ctx, s, `SELECT * FROM work_stall_acts WHERE task_id IN (?) ORDER BY id`, taskIDs)
}

// WorkLoopItem is an open item of a review loop, as the facts have it.
type WorkLoopItem struct {
	LoopID    string `db:"loop_id"`
	Kind      string `db:"kind"`
	Pass      int    `db:"pass"`
	PR        int    `db:"pr"`
	Answer    string `db:"answer"`
	Delivered bool   `db:"delivered"`
	SourceID  string `db:"source_id"`
	ToldAt    string `db:"told_at"`
	CreatedAt string `db:"created_at"`
}

// ListWorkLoopItems are the items of the given loops that are not closed.
func (s *Store) ListWorkLoopItems(ctx context.Context, loopIDs []string) ([]WorkLoopItem, error) {
	return selectWork[WorkLoopItem](ctx, s, `SELECT loop_id, kind, pass, pr, answer, delivered, source_id, told_at, created_at FROM review_loop_items
		WHERE loop_id IN (?) AND closed = 0 ORDER BY loop_id, created_at, id`, loopIDs)
}

// LastReviewPassEnded is when a review pass last ended, of any loop, "" for
// none.
func (s *Store) LastReviewPassEnded(ctx context.Context) (string, error) {
	at, err := selectAllWork[string](ctx, s, `SELECT COALESCE(MAX(ended_at), '') FROM review_loop_passes`)
	if err != nil {
		return "", err
	}
	return at[0], nil
}

// CheckRun is a check run that completed.
type CheckRun struct {
	Repo        string `db:"repo"`
	Name        string `db:"name"`
	RunID       int64  `db:"run_id"`
	Seconds     int64  `db:"seconds"`
	CompletedAt string `db:"completed_at"`
}

// checkRunsKept is how many runs of a check are kept.
const checkRunsKept = 20

// RecordCheckRuns keeps how long check runs took, the newest 20 of each.
func (s *Store) RecordCheckRuns(ctx context.Context, runs []CheckRun) error {
	if len(runs) == 0 {
		return nil
	}
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		for _, run := range runs {
			run.Repo = strings.ToLower(run.Repo)
			result, err := tx.NamedExecContext(ctx, `INSERT INTO check_runs (repo, name, run_id, seconds, completed_at)
				VALUES (:repo, :name, :run_id, :seconds, :completed_at) ON CONFLICT DO NOTHING`, run)
			if err != nil {
				return err
			}
			if n, _ := result.RowsAffected(); n == 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM check_runs WHERE repo = ?1 AND name = ?2 AND run_id NOT IN
				(SELECT run_id FROM check_runs WHERE repo = ?1 AND name = ?2 ORDER BY completed_at DESC, run_id DESC LIMIT ?3)`, run.Repo, run.Name, checkRunsKept); err != nil {
				return err
			}
		}
		return nil
	})
}

// CheckRunSeconds are how long the kept runs of a repository's checks took,
// by check.
func (s *Store) CheckRunSeconds(ctx context.Context, repo string) (map[string][]int64, error) {
	runs, err := selectAllWork[CheckRun](ctx, s, `SELECT * FROM check_runs WHERE repo = ?`, strings.ToLower(repo))
	out := map[string][]int64{}
	for _, run := range runs {
		out[run.Name] = append(out[run.Name], run.Seconds)
	}
	return out, err
}
