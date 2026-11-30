package store

import (
	"context"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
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

// ManagedHookRunOf is a recorded run with its execution's task title, for
// the warnings (LEG-701).
type ManagedHookRunOf struct {
	ManagedHookRun
	TaskTitle string
}

// RecentManagedHookRuns are the runs recorded since a time whose outcome is
// one of outcomes, oldest first, each with its execution's task title.
func (s *Store) RecentManagedHookRuns(ctx context.Context, since time.Time, outcomes []string) ([]ManagedHookRunOf, error) {
	if len(outcomes) == 0 {
		return nil, nil
	}
	query, args, err := sqlx.In(`SELECT r.id, r.execution_id, r.task_id, r.hook, r.event, r.outcome, r.duration_ms, r.turn, r.stop_id, r.feedback, r.recorded_at,
			COALESCE(e.task_title, '') AS task_title
		FROM managed_hook_runs r LEFT JOIN executions e ON e.id = r.execution_id
		WHERE r.recorded_at >= ? AND r.outcome IN (?) ORDER BY r.id`, since.UTC().Format(managedHookRunTime), outcomes)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ManagedHookRun
		RecordedAt string `db:"recorded_at"`
		TaskTitle  string `db:"task_title"`
	}
	if err := s.db.SelectContext(ctx, &rows, s.db.Rebind(query), args...); err != nil {
		return nil, err
	}
	out := make([]ManagedHookRunOf, 0, len(rows))
	for _, row := range rows {
		run := row.ManagedHookRun
		run.RecordedAt, _ = time.Parse(managedHookRunTime, row.RecordedAt)
		out = append(out, ManagedHookRunOf{ManagedHookRun: run, TaskTitle: row.TaskTitle})
	}
	return out, nil
}

// LatestManagedHookTurn is the newest turn an execution's runs name, 0 with
// none.
func (s *Store) LatestManagedHookTurn(ctx context.Context, executionID string) (int, error) {
	var turn int
	err := s.db.GetContext(ctx, &turn, `SELECT COALESCE(MAX(turn), 0) FROM managed_hook_runs WHERE execution_id = ?`, executionID)
	return turn, err
}

// ManagedHookOffSince is a hook a spawn since a time turned off for a reason.
type ManagedHookOffSince struct {
	ExecutionID string `db:"execution_id"`
	TaskID      string `db:"task_id"`
	TaskTitle   string `db:"task_title"`
	Name        string `db:"name"`
}

// RecentManagedHookOffs are the hooks spawns since a time recorded off for
// exactly the reasons given, in that order, and nothing else
// (off:missing-resource), oldest first.
func (s *Store) RecentManagedHookOffs(ctx context.Context, since time.Time, reasons ...string) ([]ManagedHookOffSince, error) {
	var rows []ManagedHookOffSince
	err := s.db.SelectContext(ctx, &rows, `SELECT h.execution_id, o.task_id, COALESCE(e.task_title, '') AS task_title, h.name
		FROM execution_managed_hooks h
		JOIN execution_managed_hook_owners o ON o.execution_id = h.execution_id
		LEFT JOIN executions e ON e.id = h.execution_id
		WHERE h.recorded_at >= ? AND h.off = ?
		ORDER BY h.recorded_at, h.execution_id, h.name`, since.UTC().Format(managedHookRunTime), strings.Join(reasons, " "))
	return rows, err
}
