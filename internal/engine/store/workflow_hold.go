package store

import (
	"context"
	"time"
)

// Held workflow steps (LEG-727): a step whose agent gave its signal while
// its managed stop hooks may still send it back to work. The attempt stays
// waiting_agent, so failing, cancelling and suspending it work as ever; a
// host records the step once the agent's turn ends.

// WorkflowStepHold is a held step.
type WorkflowStepHold struct {
	AttemptID string `db:"attempt_id"`
	RunID     string `db:"run_id"`
	Path      string `db:"path"`
	// Signal is what ends the step once it is released.
	Signal string `db:"signal"`
	// OutputsJSON is what the completion collected from ValuesJSON and
	// ArtifactsJSON, its arguments; empty objects for another signal.
	OutputsJSON   string `db:"outputs_json"`
	ValuesJSON    string `db:"values_json"`
	ArtifactsJSON string `db:"artifacts_json"`
	// HeldAt is when the agent gave the signal.
	HeldAt string `db:"held_at"`
	// DeadlineAt is when the step's timeout runs out, nil without one.
	DeadlineAt *string `db:"deadline_at"`
}

// Since is HeldAt as a time.
func (h WorkflowStepHold) Since() time.Time {
	at, _ := time.Parse(pendingStopTime, h.HeldAt)
	return at
}

// PastDeadline says whether the step's timeout has run out.
func (h WorkflowStepHold) PastDeadline(now time.Time) bool {
	return h.DeadlineAt != nil && *h.DeadlineAt <= now.UTC().Format(workflowDeadlineFormat)
}

// stepNotHeld leaves out the workflow_steps that are held: their signal is
// in, so nothing waits for another, nor times them out.
const stepNotHeld = `NOT EXISTS (SELECT 1 FROM workflow_step_holds h JOIN workflow_step_attempts a ON a.id = h.attempt_id
	WHERE h.run_id = workflow_steps.run_id AND h.path = workflow_steps.path AND a.attempt_number = workflow_steps.latest_attempt)`

// HoldWorkflowStep holds a step that waits on its agent; held again, it is
// held anew. ErrWorkflowStateConflict when the attempt no longer waits.
func (s *Store) HoldWorkflowStep(ctx context.Context, hold WorkflowStepHold, at time.Time) error {
	result, err := s.db.ExecContext(ctx, `INSERT INTO workflow_step_holds (attempt_id, run_id, path, signal, outputs_json, values_json, artifacts_json, held_at)
		SELECT ?, ?, ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM workflow_step_attempts WHERE id = ? AND status = 'waiting_agent')
		ON CONFLICT (attempt_id) DO UPDATE SET signal = excluded.signal, outputs_json = excluded.outputs_json,
			values_json = excluded.values_json, artifacts_json = excluded.artifacts_json, held_at = excluded.held_at`,
		hold.AttemptID, hold.RunID, hold.Path, hold.Signal, hold.OutputsJSON, hold.ValuesJSON, hold.ArtifactsJSON, at.UTC().Format(pendingStopTime), hold.AttemptID)
	if err != nil {
		return err
	}
	return oneRowChanged(result)
}

// WorkflowStepHoldOf is an attempt's hold, or nil.
func (s *Store) WorkflowStepHoldOf(ctx context.Context, attemptID string) (*WorkflowStepHold, error) {
	holds, err := s.workflowStepHolds(ctx, "h.attempt_id = ?", attemptID)
	if err != nil || len(holds) == 0 {
		return nil, err
	}
	return &holds[0], nil
}

// ListWorkflowStepHolds lists the held steps that still wait on their
// agent, oldest first.
func (s *Store) ListWorkflowStepHolds(ctx context.Context) ([]WorkflowStepHold, error) {
	return s.workflowStepHolds(ctx, "a.status = 'waiting_agent'")
}

func (s *Store) workflowStepHolds(ctx context.Context, where string, args ...any) ([]WorkflowStepHold, error) {
	var holds []WorkflowStepHold
	err := s.db.SelectContext(ctx, &holds, `SELECT h.*, st.deadline_at FROM workflow_step_holds h
		JOIN workflow_step_attempts a ON a.id = h.attempt_id
		JOIN workflow_steps st ON st.run_id = h.run_id AND st.path = h.path
		WHERE `+where+` ORDER BY h.held_at, h.attempt_id`, args...)
	return holds, err
}

// DeleteWorkflowStepHold forgets an attempt's hold.
func (s *Store) DeleteWorkflowStepHold(ctx context.Context, attemptID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM workflow_step_holds WHERE attempt_id = ?`, attemptID)
	return err
}
