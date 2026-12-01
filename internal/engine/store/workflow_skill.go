package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jmoiron/sqlx"
)

// WorkflowSkillSend is a managed skill an agent.message step's attempt runs
// on its agent once the agent's turn ends (LEG-752).
type WorkflowSkillSend struct {
	AttemptID string `db:"attempt_id"`
	RunID     string `db:"run_id"`
	Path      string `db:"path"`
	Skill     string `db:"skill"`
	Args      string `db:"args"`
	// Contract follows the skill's command in a message of its own; empty
	// for a step that waits for nothing.
	Contract  string `db:"contract"`
	ClaimedAt string `db:"claimed_at"`
	SentAt    string `db:"sent_at"`
}

// AddWorkflowSkillSend keeps a skill to send.
func (s *Store) AddWorkflowSkillSend(ctx context.Context, send WorkflowSkillSend) error {
	_, err := s.db.NamedExecContext(ctx, `INSERT INTO workflow_skill_sends (attempt_id, run_id, path, skill, args, contract)
		VALUES (:attempt_id, :run_id, :path, :skill, :args, :contract)`, send)
	return err
}

// UnsentWorkflowSkill is the skill an attempt still has to send, or nil.
func (s *Store) UnsentWorkflowSkill(ctx context.Context, attemptID string) (*WorkflowSkillSend, error) {
	var send WorkflowSkillSend
	err := s.db.GetContext(ctx, &send, `SELECT * FROM workflow_skill_sends WHERE attempt_id = ? AND sent_at = ''`, attemptID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &send, nil
}

// ListUnsentWorkflowSkills are the skills of attempts that still wait on
// their agent, oldest first.
func (s *Store) ListUnsentWorkflowSkills(ctx context.Context) ([]WorkflowSkillSend, error) {
	var sends []WorkflowSkillSend
	err := s.db.SelectContext(ctx, &sends, `SELECT k.* FROM workflow_skill_sends k
		JOIN workflow_step_attempts a ON a.id = k.attempt_id
		WHERE k.sent_at = '' AND a.status = 'waiting_agent' ORDER BY a.started_at, k.attempt_id`)
	return sends, err
}

// ClaimWorkflowSkillSend claims a skill to send, so of the hosts that find
// its agent idle one sends it. A claim older than stale is a host's that
// stopped, and is taken again.
func (s *Store) ClaimWorkflowSkillSend(ctx context.Context, attemptID string, now time.Time, stale time.Duration) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE workflow_skill_sends SET claimed_at = ?
		WHERE attempt_id = ? AND sent_at = '' AND claimed_at < ?`,
		now.UTC().Format(workflowDeadlineFormat), attemptID, now.Add(-stale).UTC().Format(workflowDeadlineFormat))
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}

// ReleaseWorkflowSkillSend gives up a claim: the agent took nothing.
func (s *Store) ReleaseWorkflowSkillSend(ctx context.Context, attemptID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE workflow_skill_sends SET claimed_at = '' WHERE attempt_id = ? AND sent_at = ''`, attemptID)
	return err
}

// MarkWorkflowSkillSent records a skill as sent and begins its step's wait
// anew in the same write: only a Finished reported from now on counts.
func (s *Store) MarkWorkflowSkillSent(ctx context.Context, attemptID string, at time.Time) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE workflow_skill_sends SET sent_at = ? WHERE attempt_id = ?`,
			at.UTC().Format(workflowDeadlineFormat), attemptID); err != nil {
			return err
		}
		var step WorkflowStep
		err := tx.GetContext(ctx, &step, `SELECT st.run_id, st.path, st.wait_signals, st.wait_task_id, st.wait_slot, st.wait_execution_id FROM workflow_steps st
			JOIN workflow_skill_sends k ON k.run_id = st.run_id AND k.path = st.path WHERE k.attempt_id = ?`, attemptID)
		if errors.Is(err, sql.ErrNoRows) || step.WaitTaskID == "" {
			return nil
		}
		if err != nil {
			return err
		}
		place := WorkStagePlace{TaskID: step.WaitTaskID, Slot: step.WaitSlot, PlaceExecutionID: step.WaitExecutionID}.normal()
		if _, err := tx.ExecContext(ctx, `UPDATE workflow_steps SET wait_watermark = (SELECT COALESCE(MAX(id), 0) FROM agent_stage_events
			WHERE task_id = ? AND slot = ? AND place_execution_id = ?) WHERE run_id = ? AND path = ?`,
			place.TaskID, place.Slot, place.PlaceExecutionID, step.RunID, step.Path); err != nil {
			return err
		}
		var signals []string
		if json.Unmarshal([]byte(step.WaitSignals), &signals) != nil || !slices.Contains(signals, "finished") {
			return nil
		}
		return setWorkStageTx(ctx, tx, WorkStage{WorkStagePlace: place, Stage: WorkStageImplementing, Reason: "workflow step " + step.Path, Source: WorkStageSourceWorkflow})
	})
}
