package store

import (
	"context"
	"database/sql"
	"errors"
)

// The Reeve stand-in of pure eval trials (LEG-928): each trial's scripted
// answers, and the questions its agent asked. See docs/ai/evals.md § The
// eval MCP policy layer.

// How the stand-in chose an answer: a scripted match, the default, or none.
const (
	EvalReeveMatched    = "match"
	EvalReeveDefault    = "default"
	EvalReeveUnanswered = "none"
)

// EvalReeveQuestion is one question a trial's agent asked the stand-in.
type EvalReeveQuestion struct {
	ID            int64  `db:"id" json:"id"`
	TrialID       string `db:"trial_id" json:"trial"`
	ExecutionID   string `db:"execution_id" json:"execution_id"`
	TaskID        string `db:"task_id" json:"task_id"`
	Question      string `db:"question" json:"question"`
	Answer        string `db:"answer" json:"answer,omitempty"`
	Matched       string `db:"matched" json:"matched"`
	Delivered     bool   `db:"delivered" json:"delivered"`
	DeliveryError string `db:"delivery_error" json:"delivery_error,omitempty"`
	AskedMs       int64  `db:"asked_ms" json:"asked_ms"`
}

// SetEvalReeveScript keeps a trial's scripted answers, as JSON, replacing
// any it had.
func (s *Store) SetEvalReeveScript(ctx context.Context, trialID, answersJSON string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO eval_reeve_scripts (trial_id, answers_json) VALUES (?, ?)
		ON CONFLICT(trial_id) DO UPDATE SET answers_json = excluded.answers_json`, trialID, answersJSON)
	return err
}

// EvalReeveScript is a trial's scripted answers, as JSON, and whether it
// has a script.
func (s *Store) EvalReeveScript(ctx context.Context, trialID string) (string, bool, error) {
	var answers string
	err := s.db.GetContext(ctx, &answers, `SELECT answers_json FROM eval_reeve_scripts WHERE trial_id = ?`, trialID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return answers, err == nil, err
}

// RemoveEvalReeveScript removes a trial's script; its questions are kept.
func (s *Store) RemoveEvalReeveScript(ctx context.Context, trialID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM eval_reeve_scripts WHERE trial_id = ?`, trialID)
	return err
}

// RecordEvalReeveQuestion records a question and the answer it was given.
func (s *Store) RecordEvalReeveQuestion(ctx context.Context, q EvalReeveQuestion) (int64, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO eval_reeve_questions
		(trial_id, execution_id, task_id, question, answer, matched, delivered, delivery_error, asked_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		q.TrialID, q.ExecutionID, q.TaskID, q.Question, q.Answer, q.Matched, q.Delivered, q.DeliveryError, q.AskedMs)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// EvalReeveQuestions lists a trial's questions in the order asked.
func (s *Store) EvalReeveQuestions(ctx context.Context, trialID string) ([]EvalReeveQuestion, error) {
	var out []EvalReeveQuestion
	err := s.db.SelectContext(ctx, &out, `SELECT id, trial_id, execution_id, task_id, question, answer, matched, delivered,
		delivery_error, asked_ms FROM eval_reeve_questions WHERE trial_id = ? ORDER BY id`, trialID)
	return out, err
}

// EvalTrialOfExecution is the pure trial an execution's agent works in: the
// trial its task, its attribution task or its workflow run's own task is
// marked for (legato.eval.trial), "" for none. A shadow's mark
// (legato.eval_shadow) is not a pure trial's and is not read.
func (s *Store) EvalTrialOfExecution(ctx context.Context, executionID string) (string, error) {
	var trial string
	err := s.db.GetContext(ctx, &trial, `SELECT CAST(json_extract(t.metadata, '$.legato.eval.trial') AS TEXT)
		FROM executions e JOIN tasks t ON t.id IN (e.task_id, e.execution_task_id,
			(SELECT r.task_id FROM workflow_runs r WHERE r.id = e.workflow_run_id))
		WHERE e.id = ? AND json_valid(t.metadata)
		AND COALESCE(json_extract(t.metadata, '$.legato.eval.trial'), '') != ''
		ORDER BY CASE t.id WHEN e.execution_task_id THEN 0 WHEN e.task_id THEN 1 ELSE 2 END LIMIT 1`, executionID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return trial, err
}
