package store

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"
)

type RunWatch struct {
	ID    int64  `db:"id" json:"id"`
	RunID string `db:"run_id" json:"run_id"`
	Event string `db:"event" json:"event"`
	Path  string `db:"path" json:"path,omitempty"`
	Seen  string `db:"seen" json:"-"`
}

func (s *Store) AddRunWatch(ctx context.Context, w RunWatch) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO reeve_run_watches(run_id,event,path,seen) VALUES(?,?,?,?) ON CONFLICT DO NOTHING`, w.RunID, w.Event, w.Path, w.Seen)
	return err
}
func (s *Store) RunWatches(ctx context.Context) ([]RunWatch, error) {
	rows := []RunWatch{}
	err := s.db.SelectContext(ctx, &rows, `SELECT * FROM reeve_run_watches ORDER BY id`)
	return rows, err
}
func (s *Store) RemoveRunWatch(ctx context.Context, id int64) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM reeve_run_watches WHERE id=?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM reeve_watch_events WHERE task_id=?`, fmt.Sprintf("run-watch:%d", id))
		return err
	})
}

// RunWatchState omits definitions, prompts, inputs and outputs even for
// long loops. Read run and attempts from the same snapshot.
func (s *Store) RunWatchState(ctx context.Context, w RunWatch) (WorkflowRun, []WorkflowStepAttempt, error) {
	var run WorkflowRun
	var attempts []WorkflowStepAttempt
	err := withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if err := tx.GetContext(ctx, &run, `SELECT id,status,current_step_id,error FROM workflow_runs WHERE id=?`, w.RunID); err != nil {
			return err
		}
		if w.Event == "completion" && run.Status != "succeeded" && run.Status != "cancelled" && run.Status != "stopped" && run.Status != "failed" {
			return nil
		}
		return tx.SelectContext(ctx, &attempts, `SELECT id,path,step_id,executor_type,status,attempt_number,error FROM workflow_step_attempts
 WHERE run_id=? AND (?='' OR path=?) AND status IN ('succeeded','failed','cancelled','stopped','skipped','interrupted')
 ORDER BY ended_at, rowid`, w.RunID, w.Path, w.Path)
	})
	return run, attempts, err
}

// AdvanceRunWatch queues transitions exactly once with the cursor update.
// A concurrent removal or another checker winning the race is a no-op.
func (s *Store) AdvanceRunWatch(ctx context.Context, w RunWatch, seen string, done bool, bodies []string) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE reeve_run_watches SET seen=? WHERE id=? AND seen=?`, seen, w.ID, w.Seen)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		for _, body := range bodies {
			if _, err := tx.ExecContext(ctx, `INSERT INTO reeve_watch_events(task_id,body) VALUES(?,?)`, fmt.Sprintf("run-watch:%d", w.ID), body); err != nil {
				return err
			}
		}
		if done {
			_, err = tx.ExecContext(ctx, `DELETE FROM reeve_run_watches WHERE id=?`, w.ID)
		}
		return err
	})
}
