package store

import (
	"context"
	"errors"
	"time"
)

// Staged pure evals: each later stage's gate, decided once per eval, due
// time and stage (eval_stage_gates), and the reads that tell when a stage
// has ended.

// EvalStageGate is one stage's gate as decided: the variants that went on
// and why, as JSON (DecisionsJSON).
type EvalStageGate struct {
	EvalName      string `db:"eval_name" json:"eval"`
	DueAt         string `db:"due_at" json:"due_at"`
	Stage         string `db:"stage" json:"stage"`
	AfterStage    string `db:"after_stage" json:"after"`
	DecisionsJSON string `db:"decisions_json" json:"-"`
	DecidedMs     int64  `db:"decided_ms" json:"decided_ms"`
}

// ErrEvalStageGateExists is a gate another process decided first.
var ErrEvalStageGateExists = errors.New("the stage's gate is decided already")

// DecideEvalStageGate records a stage's gate and its next cells in one
// transaction: ErrEvalStageGateExists when the gate was decided already,
// and then nothing is written. The cells are written as
// InsertPureEvalTrials writes them; those written are returned.
func (s *Store) DecideEvalStageGate(ctx context.Context, gate EvalStageGate, cells []EvalTrial) ([]EvalTrial, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if gate.DecidedMs == 0 {
		gate.DecidedMs = time.Now().UnixMilli()
	}
	result, err := tx.NamedExecContext(ctx, `INSERT INTO eval_stage_gates (eval_name, due_at, stage, after_stage, decisions_json, decided_ms)
		VALUES (:eval_name, :due_at, :stage, :after_stage, :decisions_json, :decided_ms) ON CONFLICT DO NOTHING`, gate)
	if err != nil {
		return nil, err
	}
	if n, err := result.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		return nil, ErrEvalStageGateExists
	}
	var written []EvalTrial
	now := time.Now().UnixMilli()
	for i, trial := range cells {
		trial.Mode = TrialPure
		if trial.CreatedMs == 0 {
			trial.CreatedMs = now + int64(i)
		}
		trial.UpdatedMs = trial.CreatedMs
		if trial.InputsJSON == "" {
			trial.InputsJSON = "{}"
		}
		result, err := tx.NamedExecContext(ctx, `INSERT INTO eval_trials (`+evalTrialColumns+`)
			VALUES (:id, :eval_name, :eval_json, :eval_digest, :mode, :variant_name, :variant_json, :primary_run_id,
				:inputs_json, :due_at, :run_id, :status, :reason, :created_ms, :updated_ms,
				:case_name, :repeat_n, :definition_json, :world_dir, :world_task_id, :waiting_since_ms,
				:review_preset, :review_preset_digest, :review_loop_id, :over_budget, :stage)
			ON CONFLICT DO NOTHING`, trial)
		if err != nil {
			return nil, err
		}
		if n, err := result.RowsAffected(); err != nil {
			return nil, err
		} else if n == 1 {
			written = append(written, trial)
		}
	}
	return written, tx.Commit()
}

// EvalStageGates are an eval's decided gates, the newest first, at most
// limit (all when 0).
func (s *Store) EvalStageGates(ctx context.Context, evalName string, limit int) ([]EvalStageGate, error) {
	query := `SELECT eval_name, due_at, stage, after_stage, decisions_json, decided_ms FROM eval_stage_gates
		WHERE eval_name = ? ORDER BY decided_ms DESC, stage DESC`
	args := []any{evalName}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	var out []EvalStageGate
	err := s.db.SelectContext(ctx, &out, query, args...)
	return out, err
}

// EvalStageGateDecided says whether a stage's gate is decided.
func (s *Store) EvalStageGateDecided(ctx context.Context, evalName, dueAt, stage string) (bool, error) {
	var n int
	err := s.db.GetContext(ctx, &n, `SELECT COUNT(*) FROM eval_stage_gates WHERE eval_name = ? AND due_at = ? AND stage = ?`, evalName, dueAt, stage)
	return n > 0, err
}

// StagedPureEvalStarts are the (eval, due time, stage) of staged pure
// cells, each once, that may still go on: no gate after the stage is
// decided yet, and a cell of it changed since a time (a stage's cells
// change until they end; one quiet since then, the last stage's
// included, has nothing left to decide). So the tick's cost stays flat
// as runs pile up.
func (s *Store) StagedPureEvalStarts(ctx context.Context, since time.Time) ([]EvalTrial, error) {
	var out []EvalTrial
	err := s.db.SelectContext(ctx, &out, `SELECT t.eval_name, t.due_at, t.stage FROM eval_trials t
		WHERE t.mode = 'pure' AND t.stage <> ''
		AND NOT EXISTS (SELECT 1 FROM eval_stage_gates g WHERE g.eval_name = t.eval_name AND g.due_at = t.due_at AND g.after_stage = t.stage)
		GROUP BY t.eval_name, t.due_at, t.stage HAVING MAX(t.updated_ms) >= ? ORDER BY MIN(t.created_ms)`, since.UnixMilli())
	return out, err
}

// PureEvalStageCells are the cells of one stage of one start, with each
// one's run status, the oldest first.
func (s *Store) PureEvalStageCells(ctx context.Context, evalName, dueAt, stage string) ([]EvalTrial, error) {
	var out []EvalTrial
	err := s.db.SelectContext(ctx, &out, `SELECT `+evalTrialColumns+`, COALESCE((SELECT r.status FROM workflow_runs r WHERE r.id = eval_trials.run_id), '') AS run_status
		FROM eval_trials WHERE mode = 'pure' AND eval_name = ? AND due_at = ? AND stage = ? ORDER BY created_ms, id`, evalName, dueAt, stage)
	return out, err
}
