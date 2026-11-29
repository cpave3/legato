package store

import (
	"context"
	"time"
)

// ManagedHookRunsPerExecution is how many runs managed_hook_runs keeps for
// one execution; older ones are dropped as new ones are recorded.
const ManagedHookRunsPerExecution = 200

// ManagedHookReportsPerExecution is how many delivered report IDs an
// execution keeps for recognising a replay: more than the runner's outbox
// (200 reports) can send again.
const ManagedHookReportsPerExecution = 1000

// managedHookRunTime is how recorded_at is written (strftime's %f gives
// milliseconds).
const managedHookRunTime = "2006-01-02T15:04:05.000Z"

// ManagedHookRun is one managed hook's run in one execution. Hook is empty
// for the canary.
type ManagedHookRun struct {
	ID          int64  `db:"id"`
	ExecutionID string `db:"execution_id"`
	TaskID      string `db:"task_id"`
	Hook        string `db:"hook"`
	Event       string `db:"event"`
	Outcome     string `db:"outcome"`
	DurationMS  int64  `db:"duration_ms"`
	Turn        int    `db:"turn"`
	StopID      string `db:"stop_id"`
	Feedback    string `db:"feedback"`
	// ReportID and Seq are the runner's report and the run's place in it;
	// a run already recorded under them is not recorded again. "" for a
	// run the host records itself.
	ReportID   string    `db:"report_id"`
	Seq        int       `db:"seq"`
	RecordedAt time.Time `db:"-"`
}

// RecordManagedHookRuns writes runs in one transaction, leaving out every
// run of a report already delivered (managed_hook_reports, kept apart from
// the runs so retention cannot forget it), then drops all but the newest
// ManagedHookRunsPerExecution runs and ManagedHookReportsPerExecution
// reports of each execution they name.
func (s *Store) RecordManagedHookRuns(ctx context.Context, runs []ManagedHookRun) error {
	if len(runs) == 0 {
		return nil
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // a committed transaction ignores it
	executions := map[string]bool{}
	// Whether each report of the call is new: decided at its first run.
	fresh := map[[2]string]bool{}
	for _, run := range runs {
		if run.ReportID != "" {
			key := [2]string{run.ExecutionID, run.ReportID}
			isNew, seen := fresh[key]
			if !seen {
				res, err := tx.ExecContext(ctx, `INSERT INTO managed_hook_reports (execution_id, report_id) VALUES (?, ?) ON CONFLICT DO NOTHING`, run.ExecutionID, run.ReportID)
				if err != nil {
					return err
				}
				n, _ := res.RowsAffected()
				isNew = n == 1
				fresh[key] = isNew
			}
			if !isNew {
				continue
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO managed_hook_runs (execution_id, task_id, hook, event, outcome, duration_ms, turn, stop_id, feedback, report_id, seq)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
			run.ExecutionID, run.TaskID, run.Hook, run.Event, run.Outcome, run.DurationMS, run.Turn, run.StopID, run.Feedback, run.ReportID, run.Seq); err != nil {
			return err
		}
		executions[run.ExecutionID] = true
	}
	for executionID := range executions {
		if _, err := tx.ExecContext(ctx, `DELETE FROM managed_hook_runs WHERE execution_id = ? AND id <= (
			SELECT id FROM managed_hook_runs WHERE execution_id = ? ORDER BY id DESC LIMIT 1 OFFSET ?)`,
			executionID, executionID, ManagedHookRunsPerExecution); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM managed_hook_reports WHERE execution_id = ? AND id <= (
			SELECT id FROM managed_hook_reports WHERE execution_id = ? ORDER BY id DESC LIMIT 1 OFFSET ?)`,
			executionID, executionID, ManagedHookReportsPerExecution); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ManagedHookRuns is an execution's newest runs, newest first, at most limit.
func (s *Store) ManagedHookRuns(ctx context.Context, executionID string, limit int) ([]ManagedHookRun, error) {
	var rows []struct {
		ManagedHookRun
		RecordedAt string `db:"recorded_at"`
	}
	if err := s.db.SelectContext(ctx, &rows, `SELECT id, execution_id, task_id, hook, event, outcome, duration_ms, turn, stop_id, feedback, report_id, seq, recorded_at
		FROM managed_hook_runs WHERE execution_id = ? ORDER BY id DESC LIMIT ?`, executionID, limit); err != nil {
		return nil, err
	}
	runs := make([]ManagedHookRun, 0, len(rows))
	for _, row := range rows {
		run := row.ManagedHookRun
		run.RecordedAt, _ = time.Parse(managedHookRunTime, row.RecordedAt)
		runs = append(runs, run)
	}
	return runs, nil
}
