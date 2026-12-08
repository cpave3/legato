package store

import (
	"context"
	"time"
)

// Spawns under a run's variant (LEG-924, spec LEG-905 § Variants and
// rotate): each attempt that started a fresh agent says whether the run's
// variant governed it, so a reuse step finds the variant's kept agent and
// an unlisted spawn makes the trial mixed.

// An attempt's spawn (WorkflowStepAttempt row, column spawn).
const (
	// AttemptSpawnVariant: it started a fresh agent the run's variant
	// governed.
	AttemptSpawnVariant = "variant"
	// AttemptSpawnOutside: it started a fresh agent the variant did not.
	AttemptSpawnOutside = "outside"
)

// RecordAttemptSpawn records that an attempt started a fresh agent on
// taskID, under the run's variant or outside it.
func (s *Store) RecordAttemptSpawn(ctx context.Context, attemptID, spawn, taskID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE workflow_step_attempts SET spawn = ?, spawn_task_id = ? WHERE id = ?`, spawn, taskID, attemptID)
	return err
}

// RunVariantSpawnedOn says whether an attempt of the run started a fresh
// agent on taskID under the run's variant: the kept agent a later step
// reuses is the variant's.
func (s *Store) RunVariantSpawnedOn(ctx context.Context, runID, taskID string) (bool, error) {
	var n int
	err := s.db.GetContext(ctx, &n, `SELECT COUNT(*) FROM workflow_step_attempts WHERE run_id = ? AND spawn = ? AND spawn_task_id = ?`,
		runID, AttemptSpawnVariant, taskID)
	return n > 0, err
}

// EvalMixedReason opens a mixed trial's reason; the paths of the steps
// that spawned outside the variant follow, joined by ", ".
const EvalMixedReason = "an unlisted step started a fresh agent: "

// MarkEvalTrialMixed makes the trial of a run mixed, naming the step that
// spawned outside its variant: an applied trial becomes mixed, and a mixed
// one adds the step to its reason once. A run with no applied or mixed
// trial is left alone.
func (s *Store) MarkEvalTrialMixed(ctx context.Context, runID, path string) error {
	n := len(EvalMixedReason)
	_, err := s.db.ExecContext(ctx, `UPDATE eval_trials SET status = 'mixed', updated_ms = ?,
		reason = CASE
			WHEN status <> 'mixed' OR substr(reason, 1, ?) <> ? THEN ? || ?
			WHEN instr(', ' || substr(reason, ?) || ', ', ', ' || ? || ', ') > 0 THEN reason
			ELSE reason || ', ' || ? END
		WHERE run_id = ? AND status IN ('applied', 'mixed')`,
		time.Now().UnixMilli(), n, EvalMixedReason, EvalMixedReason, path, n+1, path, path, runID)
	return err
}
