package store

import (
	"context"
	"database/sql"
	"time"
)

// A pure eval's cells (LEG-927, spec LEG-905 § Pure evals): each case ×
// variant × repeat of one start is an eval_trials row of mode TrialPure,
// pending until its turn, then its own run.

// InsertPureEvalTrials records a start's cells in one transaction, in the
// order given (created_ms rises with it, so PendingEvalTrials gives them
// back in that order). A cell the eval already has for the same due time,
// case, variant and repeat is left as it is; the cells written are
// returned.
func (s *Store) InsertPureEvalTrials(ctx context.Context, trials []EvalTrial) ([]EvalTrial, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UnixMilli()
	var written []EvalTrial
	for i, trial := range trials {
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

// RunningPureEvalTrials counts the pure trials whose run has not ended: of
// one eval, or of every eval when evalName is "".
func (s *Store) RunningPureEvalTrials(ctx context.Context, evalName string) (int, error) {
	var n int
	err := s.db.GetContext(ctx, &n, `SELECT COUNT(*) FROM eval_trials t WHERE t.mode = 'pure' AND (? = '' OR t.eval_name = ?)
		AND t.status IN ('applied', 'mixed') AND EXISTS (SELECT 1 FROM workflow_runs r WHERE r.id = t.run_id AND r.status NOT IN `+runEnded+`)`,
		evalName, evalName)
	return n, err
}

// SetEvalTrialWorld records the world a pure trial's run works in: the
// folder its agent works in and its fixture task.
func (s *Store) SetEvalTrialWorld(ctx context.Context, id, dir, taskID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE eval_trials SET world_dir = ?, world_task_id = ?, updated_ms = ? WHERE id = ?`,
		dir, taskID, time.Now().UnixMilli(), id)
	return err
}

// PureTrialRunsToScore are the runs of an eval's pure trials that ended and
// have no live score of the scorer's digest, the oldest first: a trial an
// eval started is always scored, whenever its scorer was loaded.
func (s *Store) PureTrialRunsToScore(ctx context.Context, evalName, scorerName, scorerDigest string, limit int) ([]string, error) {
	var out []string
	err := s.db.SelectContext(ctx, &out, `SELECT r.id FROM eval_trials t JOIN workflow_runs r ON r.id = t.run_id
		WHERE t.eval_name = ? AND t.mode = 'pure' AND r.status IN `+runEnded+`
		AND NOT EXISTS (SELECT 1 FROM eval_scores e WHERE e.run_id = r.id AND e.scorer_name = ? AND (e.scorer_digest = ? OR e.scored_by = 'human')
			AND e.eval_name = ? AND e.superseded_at_ms IS NULL)
		ORDER BY t.created_ms, t.id LIMIT ?`, evalName, scorerName, scorerDigest, evalName, limit)
	return out, err
}

// PureTrialRunsEndedBetween are the runs of an eval's pure trials that
// ended at or after since and before until, each optional: the oldest
// first. A re-score of a pure eval reads them.
func (s *Store) PureTrialRunsEndedBetween(ctx context.Context, evalName string, since, until *time.Time) ([]string, error) {
	query := `SELECT r.id FROM eval_trials t JOIN workflow_runs r ON r.id = t.run_id
		WHERE t.eval_name = ? AND t.mode = 'pure' AND r.status IN ` + runEnded + ` AND datetime(` + runEndedAt + `) IS NOT NULL`
	args := []any{evalName}
	if since != nil {
		query += ` AND datetime(` + runEndedAt + `) >= datetime(?)`
		args = append(args, since.UTC().Format("2006-01-02 15:04:05"))
	}
	if until != nil {
		query += ` AND datetime(` + runEndedAt + `) < datetime(?)`
		args = append(args, until.UTC().Format("2006-01-02 15:04:05"))
	}
	var out []string
	err := s.db.SelectContext(ctx, &out, query+` ORDER BY datetime(`+runEndedAt+`), r.id`, args...)
	return out, err
}

// EndedPureTrialRuns are the runs of pure trials that ended while their
// world is still recorded: trials whose ending was missed (a run another
// process ended, a restart), oldest first.
func (s *Store) EndedPureTrialRuns(ctx context.Context) ([]string, error) {
	var out []string
	err := s.db.SelectContext(ctx, &out, `SELECT t.run_id FROM eval_trials t JOIN workflow_runs r ON r.id = t.run_id
		WHERE t.mode = 'pure' AND (t.world_dir <> '' OR t.world_task_id <> '') AND r.status IN `+runEnded+`
		ORDER BY t.created_ms, t.id`)
	return out, err
}

// LatestPureEvalDueAt is the newest due time an eval's cells were made
// for (RFC 3339, UTC), "" for an eval that never ran: where a schedule's
// catch_up: once starts from (LEG-930).
func (s *Store) LatestPureEvalDueAt(ctx context.Context, evalName string) (string, error) {
	var latest sql.NullString
	err := s.db.GetContext(ctx, &latest, `SELECT MAX(due_at) FROM eval_trials WHERE mode = 'pure' AND eval_name = ?`, evalName)
	return latest.String, err
}
