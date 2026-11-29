package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

// The pending-stop hold (LEG-700): a main-loop Stop of an execution with a
// managed stop hook is reported twice, by Legato's state hook and by the
// managed-hooks runner, in either order and possibly from different
// processes. pending_stops pairs them by stop_id.

// Sides of a pending stop.
const (
	PendingStopState  = "state"
	PendingStopRunner = "runner"
)

// pendingStopTime is how pending_stops writes its times.
const pendingStopTime = "2006-01-02T15:04:05.000Z"

// PendingStop is one side's report of a Stop.
type PendingStop struct {
	ExecutionID string
	StopID      string
	// Side is who reports: PendingStopState or PendingStopRunner.
	Side string
	// Outcome is the runner's (block, pass, …); "" for the state hook's.
	Outcome  string
	Deadline time.Time
}

// PendingStopPair is what pairing found: First is true when this report
// came first and is now held; otherwise Other is the earlier side's report,
// now resolved. Neither (a repeat, or a stop already resolved) means there
// is nothing to do.
type PendingStopPair struct {
	First bool
	Other *PendingStop
}

// PairPendingStop records one side's report of a Stop. The first report of
// a stop_id is held; the other side's resolves it and gets the first one
// back. Each statement is atomic, so two processes reporting at once pair
// exactly once.
func (s *Store) PairPendingStop(ctx context.Context, report PendingStop) (PendingStopPair, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO pending_stops (execution_id, stop_id, first_side, outcome, deadline)
		VALUES (?, ?, ?, ?, ?) ON CONFLICT (execution_id, stop_id) DO NOTHING`,
		report.ExecutionID, report.StopID, report.Side, report.Outcome, report.Deadline.UTC().Format(pendingStopTime))
	if err != nil {
		return PendingStopPair{}, err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		// Resolved rows of the execution older than a day are only clutter.
		_, _ = s.db.ExecContext(ctx, `DELETE FROM pending_stops WHERE execution_id = ? AND resolved_at IS NOT NULL AND resolved_at < ?`,
			report.ExecutionID, time.Now().UTC().Add(-24*time.Hour).Format(pendingStopTime))
		return PendingStopPair{First: true}, nil
	}
	var row struct {
		FirstSide string `db:"first_side"`
		Outcome   string `db:"outcome"`
		Deadline  string `db:"deadline"`
	}
	err = s.db.GetContext(ctx, &row, `UPDATE pending_stops SET resolved_at = ?
		WHERE execution_id = ? AND stop_id = ? AND resolved_at IS NULL AND first_side <> ?
		RETURNING first_side, outcome, deadline`,
		time.Now().UTC().Format(pendingStopTime), report.ExecutionID, report.StopID, report.Side)
	if errors.Is(err, sql.ErrNoRows) {
		return PendingStopPair{}, nil
	}
	if err != nil {
		return PendingStopPair{}, err
	}
	deadline, _ := time.Parse(pendingStopTime, row.Deadline)
	return PendingStopPair{Other: &PendingStop{ExecutionID: report.ExecutionID, StopID: report.StopID, Side: row.FirstSide, Outcome: row.Outcome, Deadline: deadline}}, nil
}

// ExecutionStopHooks are the on managed hooks of an execution with a stop
// event, sorted, and the longest stop timeout among them, as its spawn
// recorded them. None for an execution with no stop hook.
func (s *Store) ExecutionStopHooks(ctx context.Context, executionID string) ([]string, time.Duration, error) {
	hooks, _, err := s.ExecutionManagedHooks(ctx, executionID)
	if err != nil {
		return nil, 0, err
	}
	var names []string
	longest := 0
	for _, hook := range hooks {
		if len(hook.Off) > 0 || !slices.Contains(hook.Events, "stop") {
			continue
		}
		names = append(names, hook.Name)
		longest = max(longest, hook.StopTimeout)
	}
	return names, time.Duration(longest) * time.Second, nil
}

// SetAgentHookGate sets what a running session's held Stop waits on, for
// display; "" clears it.
func (s *Store) SetAgentHookGate(ctx context.Context, id int, gate string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE agent_sessions SET hook_gate = ? WHERE id = ? AND status = 'running'`, strings.TrimSpace(gate), id)
	return err
}

// PendingStopSuperseded is the outcome of a stop a new prompt ended while
// it was still held: nothing settles it later.
const PendingStopSuperseded = "superseded"

// SupersedePendingStops resolves every stop of an execution still held,
// as a new main-loop prompt starts a turn: a late answer for one, or its
// deadline, then pairs with nothing and settles nothing.
func (s *Store) SupersedePendingStops(ctx context.Context, executionID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE pending_stops SET resolved_at = ?, outcome = ?
		WHERE execution_id = ? AND resolved_at IS NULL`,
		time.Now().UTC().Format(pendingStopTime), PendingStopSuperseded, executionID)
	return err
}

// OverduePendingStops are the stops the state hook holds whose runner has
// not answered by their deadline, as of now.
func (s *Store) OverduePendingStops(ctx context.Context, now time.Time) ([]PendingStop, error) {
	var rows []struct {
		ExecutionID string `db:"execution_id"`
		StopID      string `db:"stop_id"`
		Deadline    string `db:"deadline"`
	}
	if err := s.db.SelectContext(ctx, &rows, `SELECT execution_id, stop_id, deadline FROM pending_stops
		WHERE resolved_at IS NULL AND first_side = ? AND deadline < ? ORDER BY deadline`,
		PendingStopState, now.UTC().Format(pendingStopTime)); err != nil {
		return nil, err
	}
	stops := make([]PendingStop, 0, len(rows))
	for _, row := range rows {
		deadline, _ := time.Parse(pendingStopTime, row.Deadline)
		stops = append(stops, PendingStop{ExecutionID: row.ExecutionID, StopID: row.StopID, Side: PendingStopState, Deadline: deadline})
	}
	return stops, nil
}

// ResolvePendingStop resolves a held stop with an outcome of the host's own
// (unreported), only when nothing resolved it first: ok is false when the
// runner's report, or another sweep, did.
func (s *Store) ResolvePendingStop(ctx context.Context, executionID, stopID, outcome string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE pending_stops SET resolved_at = ?, outcome = ?
		WHERE execution_id = ? AND stop_id = ? AND resolved_at IS NULL`,
		time.Now().UTC().Format(pendingStopTime), outcome, executionID, stopID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
