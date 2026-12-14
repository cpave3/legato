package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/jmoiron/sqlx"
)

// Eval trials (LEG-919, spec LEG-905 § Variants and rotate): one row per
// trial an eval started or changed. A run a live eval only scores has none.

// A trial's modes (EvalTrial.Mode): TrialShadow and TrialPure are a run's
// trial modes too; a rotate trial is a real run.
const EvalTrialRotate = "rotate"

// EvalTrialReviewShadow is a shadow review (LEG-1091): a variant's review
// of a real review loop, one shadow pass for each of its passes
// (review_shadow_passes). It has no run: PrimaryRunID is the real loop's
// run and ReviewLoopID the loop; it is applied once made, and its shadow
// passes, not the trial, hold evals.max_concurrent places.
const EvalTrialReviewShadow = "review_shadow"

// A trial's states (EvalTrial.Status).
const (
	// EvalTrialPending: made, its run not started yet.
	EvalTrialPending = "pending"
	// EvalTrialApplied: its run started with the assigned variant.
	EvalTrialApplied = "applied"
	// EvalTrialMixed: an unlisted step spawned a fresh agent (LEG-924).
	EvalTrialMixed = "mixed"
	// EvalTrialSkipped: never started, for Reason.
	EvalTrialSkipped = "skipped"
	// EvalTrialUnscored: started or meant to, but infrastructure failed
	// it (Reason "infra: <code>"): no score counts.
	EvalTrialUnscored = "unscored"
)

// ErrEvalTrialExists is a second shadow trial of one eval for one primary.
var ErrEvalTrialExists = errors.New("the eval already has a trial for this run")

// EvalTrial is one trial of an eval.
type EvalTrial struct {
	ID       string `db:"id" json:"id"`
	EvalName string `db:"eval_name" json:"eval"`
	// EvalJSON and EvalDigest are the eval as it was when the trial was
	// made.
	EvalJSON   string `db:"eval_json" json:"-"`
	EvalDigest string `db:"eval_digest" json:"eval_digest"`
	Mode       string `db:"mode" json:"mode"`
	// VariantName is the variant assigned; VariantJSON its spec, as the
	// run binds it.
	VariantName  string `db:"variant_name" json:"variant"`
	VariantJSON  string `db:"variant_json" json:"variant_spec,omitempty"`
	PrimaryRunID string `db:"primary_run_id" json:"primary_run_id,omitempty"`
	// InputsJSON is the trigger values the run is normalized from.
	InputsJSON string `db:"inputs_json" json:"-"`
	// DueAt is the primary's schedule time, "" for none.
	DueAt     string  `db:"due_at" json:"due_at,omitempty"`
	RunID     *string `db:"run_id" json:"run_id,omitempty"`
	Status    string  `db:"status" json:"status"`
	Reason    string  `db:"reason" json:"reason,omitempty"`
	CreatedMs int64   `db:"created_ms" json:"created_ms"`
	UpdatedMs int64   `db:"updated_ms" json:"updated_ms"`
	// A pure trial's (LEG-927): its case and repeat (from 1), the
	// subject's definition as it was when the cell was made, and its world
	// once made: the folder its agent works in and its fixture task.
	CaseName       string `db:"case_name" json:"case,omitempty"`
	Repeat         int    `db:"repeat_n" json:"repeat,omitempty"`
	DefinitionJSON string `db:"definition_json" json:"-"`
	WorldDir       string `db:"world_dir" json:"world_dir,omitempty"`
	WorldTaskID    string `db:"world_task_id" json:"world_task_id,omitempty"`
	// WaitingSinceMs is when a budget first held the pending trial
	// (HoldEvalTrial); nil when none has.
	WaitingSinceMs *int64 `db:"waiting_since_ms" json:"waiting_since_ms,omitempty"`
	// ReviewPreset and ReviewPresetDigest are the review preset the
	// trial's review loop opened with (SetEvalTrialReviewPreset, LEG-1086);
	// "" when its run opened none.
	ReviewPreset       string `db:"review_preset" json:"review_preset,omitempty"`
	ReviewPresetDigest string `db:"review_preset_digest" json:"review_preset_digest,omitempty"`
	// ReviewLoopID is the real review loop a shadow review rides along
	// with (mode EvalTrialReviewShadow, LEG-1091); "" otherwise.
	ReviewLoopID string `db:"review_loop_id" json:"review_loop_id,omitempty"`
	// RunStatus is its run's status as ListEvalTrials read it ("" for no
	// run): whether a trial with a run still runs.
	RunStatus string `db:"run_status" json:"run_status,omitempty"`
	// OverBudget: the eval's own trial and token caps do not hold this
	// trial (a cell of `legato eval run --over-budget`, or one released
	// with `legato eval release`).
	OverBudget bool `db:"over_budget" json:"over_budget,omitempty"`
	// Stage is a staged pure eval's cell's stage, "" for an eval without
	// stages.
	Stage string `db:"stage" json:"stage,omitempty"`
}

const evalTrialColumns = `id, eval_name, eval_json, eval_digest, mode, variant_name, variant_json, primary_run_id,
	inputs_json, due_at, run_id, status, reason, created_ms, updated_ms,
	case_name, repeat_n, definition_json, world_dir, world_task_id, waiting_since_ms,
	review_preset, review_preset_digest, review_loop_id, over_budget, stage`

// InsertEvalTrial records a trial; ErrEvalTrialExists when its eval already
// has a shadow trial of the same primary run.
func (s *Store) InsertEvalTrial(ctx context.Context, trial EvalTrial) error {
	now := time.Now().UnixMilli()
	if trial.CreatedMs == 0 {
		trial.CreatedMs = now
	}
	trial.UpdatedMs = trial.CreatedMs
	if trial.InputsJSON == "" {
		trial.InputsJSON = "{}"
	}
	result, err := s.db.NamedExecContext(ctx, `INSERT INTO eval_trials (`+evalTrialColumns+`)
		VALUES (:id, :eval_name, :eval_json, :eval_digest, :mode, :variant_name, :variant_json, :primary_run_id,
			:inputs_json, :due_at, :run_id, :status, :reason, :created_ms, :updated_ms,
			:case_name, :repeat_n, :definition_json, :world_dir, :world_task_id, :waiting_since_ms,
			:review_preset, :review_preset_digest, :review_loop_id, :over_budget, :stage)
		ON CONFLICT DO NOTHING`, trial)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrEvalTrialExists
	}
	return nil
}

// GetEvalTrial reads one trial; ErrNotFound when there is none.
func (s *Store) GetEvalTrial(ctx context.Context, id string) (EvalTrial, error) {
	var trial EvalTrial
	err := s.db.GetContext(ctx, &trial, `SELECT `+evalTrialColumns+` FROM eval_trials WHERE id = ?`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return EvalTrial{}, ErrNotFound
	}
	return trial, err
}

// EvalTrialFilter narrows ListEvalTrials: by eval, by state, at most Limit
// (all when 0).
type EvalTrialFilter struct {
	EvalName string
	Status   string
	Limit    int
}

// ListEvalTrials lists trials, the newest first, each with its run's
// status.
func (s *Store) ListEvalTrials(ctx context.Context, filter EvalTrialFilter) ([]EvalTrial, error) {
	query := `SELECT ` + evalTrialColumns + `, COALESCE((SELECT r.status FROM workflow_runs r WHERE r.id = eval_trials.run_id), '') AS run_status
		FROM eval_trials WHERE (? = '' OR eval_name = ?) AND (? = '' OR status = ?)
		ORDER BY created_ms DESC, id DESC`
	args := []any{filter.EvalName, filter.EvalName, filter.Status, filter.Status}
	if filter.Limit > 0 {
		query += ` LIMIT ?`
		args = append(args, filter.Limit)
	}
	var out []EvalTrial
	err := s.db.SelectContext(ctx, &out, query, args...)
	return out, err
}

// PendingEvalTrials are the trials whose run has not started, the oldest
// first.
func (s *Store) PendingEvalTrials(ctx context.Context) ([]EvalTrial, error) {
	var out []EvalTrial
	err := s.db.SelectContext(ctx, &out, `SELECT `+evalTrialColumns+` FROM eval_trials
		WHERE status = 'pending' AND run_id IS NULL ORDER BY created_ms, id`)
	return out, err
}

// SetEvalTrialRun records a pending trial's run and makes it applied, its
// reason cleared (a pure cell's queued or budget wait). It
// is false when the trial already has a run or is no longer pending, so a
// trial never gets two.
func (s *Store) SetEvalTrialRun(ctx context.Context, id, runID string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE eval_trials SET run_id = ?, status = 'applied', reason = '', updated_ms = ?
		WHERE id = ? AND run_id IS NULL AND status = 'pending'`, runID, time.Now().UnixMilli(), id)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// HoldEvalTrial keeps a trial pending on a budget, with its reason, from
// at: the first hold's time is kept (WaitingSinceMs), so the expiry counts
// from when the budget first held it.
func (s *Store) HoldEvalTrial(ctx context.Context, id, reason string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE eval_trials SET status = 'pending', reason = ?, waiting_since_ms = COALESCE(waiting_since_ms, ?), updated_ms = ?
		WHERE id = ?`, reason, at.UnixMilli(), time.Now().UnixMilli(), id)
	return err
}

// SetEvalTrialStatus sets a trial's state and its reason.
func (s *Store) SetEvalTrialStatus(ctx context.Context, id, status, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE eval_trials SET status = ?, reason = ?, updated_ms = ? WHERE id = ?`,
		status, reason, time.Now().UnixMilli(), id)
	return err
}

// SetEvalTrialReviewPreset records the review preset, by name and digest,
// that the run's review loop opened with on the trial whose run it is. A
// run that is no trial's changes nothing.
func (s *Store) SetEvalTrialReviewPreset(ctx context.Context, runID, name, digest string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE eval_trials SET review_preset = ?, review_preset_digest = ?, updated_ms = ?
		WHERE run_id = ?`, name, digest, time.Now().UnixMilli(), runID)
	return err
}

// SetEvalTrialReviewPresetOf records the review preset, by name and
// digest, on a trial by its ID: a shadow review's, which has no run
// (LEG-1091).
func (s *Store) SetEvalTrialReviewPresetOf(ctx context.Context, id, name, digest string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE eval_trials SET review_preset = ?, review_preset_digest = ?, updated_ms = ?
		WHERE id = ?`, name, digest, time.Now().UnixMilli(), id)
	return err
}

// EvalTrialOfRun is the trial whose run it is; ErrNotFound for none.
func (s *Store) EvalTrialOfRun(ctx context.Context, runID string) (EvalTrial, error) {
	var trial EvalTrial
	err := s.db.GetContext(ctx, &trial, `SELECT `+evalTrialColumns+` FROM eval_trials WHERE run_id = ?`, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return EvalTrial{}, ErrNotFound
	}
	return trial, err
}

// EvalTrialsOfPrimary are the trials made beside a primary run (shadows,
// started or skipped), the oldest first.
func (s *Store) EvalTrialsOfPrimary(ctx context.Context, primaryRunID string) ([]EvalTrial, error) {
	var out []EvalTrial
	err := s.db.SelectContext(ctx, &out, `SELECT `+evalTrialColumns+` FROM eval_trials
		WHERE primary_run_id = ? ORDER BY created_ms, id`, primaryRunID)
	return out, err
}

// runEnded is a run status that is final.
const runEnded = `('succeeded', 'failed', 'cancelled', 'stopped')`

// ActiveEvalTrials counts the trials that hold a place: queued (pending
// with no reason; one pending on a budget waits outside, LEG-920), or whose
// run has not ended. A rotate trial holds none: its run is a real run, which
// the eval did not add (LEG-925). A shadow review holds none itself (it has
// no run); each of its shadow passes starting or reviewing holds one
// (LEG-1091).
func (s *Store) ActiveEvalTrials(ctx context.Context) (int, error) {
	var n int
	err := s.db.GetContext(ctx, &n, `SELECT (SELECT COUNT(*) FROM eval_trials t WHERE t.mode <> 'rotate' AND ((t.status = 'pending' AND t.reason = '')
		OR (t.status IN ('applied', 'mixed') AND EXISTS (SELECT 1 FROM workflow_runs r WHERE r.id = t.run_id AND r.status NOT IN `+runEnded+`))))
		+ `+reviewShadowPassesHolding)
	return n, err
}

// CompletedEvalTrials counts an eval's trials of a mode whose run ended,
// applied or mixed, by assigned variant.
func (s *Store) CompletedEvalTrials(ctx context.Context, evalName, mode string) (map[string]int, error) {
	var rows []struct {
		Variant string `db:"variant_name"`
		N       int    `db:"n"`
	}
	err := s.db.SelectContext(ctx, &rows, `SELECT t.variant_name, COUNT(*) AS n FROM eval_trials t
		JOIN workflow_runs r ON r.id = t.run_id
		WHERE t.eval_name = ? AND t.mode = ? AND t.status IN ('applied', 'mixed') AND r.status IN `+runEnded+`
		GROUP BY t.variant_name`, evalName, mode)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, row := range rows {
		out[row.Variant] = row.N
	}
	return out, nil
}

// RunMarkedForTrial is the top-level run whose own task an eval marked for
// the trial (legato.eval or legato.eval_shadow with that trial), "" for
// none: a run made before its trial row was told of it.
func (s *Store) RunMarkedForTrial(ctx context.Context, trialID string) (string, error) {
	var id string
	err := s.db.GetContext(ctx, &id, `SELECT r.id FROM workflow_runs r JOIN tasks t ON t.id = r.task_id
		WHERE COALESCE(r.parent_run_id, '') = '' AND json_valid(t.metadata)
		AND (json_extract(t.metadata, '$.legato.eval_shadow.trial') = ? OR json_extract(t.metadata, '$.legato.eval.trial') = ?)
		ORDER BY r.created_at LIMIT 1`, trialID, trialID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// RotateEvalChoice is what a rotate pick writes: the trial of the run (its
// RunID set, applied, or skipped with no run when no variant could run),
// the rows of the variants skipped for it, and the variant the run binds
// (its RunVariant as JSON; "" binds none).
type RotateEvalChoice struct {
	Trial       EvalTrial
	Skipped     []EvalTrial
	VariantJSON string
}

// ErrRunHasVariant is a rotate pick for a run that already has a variant
// bound.
var ErrRunHasVariant = errors.New("the run already has a variant")

// PickRotateEvalTrial picks and records a rotate trial of a run in one
// transaction (LEG-925): it reads the eval's rotate trials by variant
// (applied or mixed, the run ended or not, so a trial in flight holds its
// variant's place and runs started at once never take the same one), asks
// choose for the rows to write, writes them and binds the run's variant.
// The transaction takes the write lock when it begins, so picks in several
// processes on one database follow one another. ErrEvalTrialExists when
// the eval already has the run's trial; ErrRunHasVariant when the run has
// a variant bound.
func (s *Store) PickRotateEvalTrial(ctx context.Context, evalName, runID string, choose func(counts map[string]int) (RotateEvalChoice, error)) (RotateEvalChoice, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return RotateEvalChoice{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var exists int
	if err := tx.GetContext(ctx, &exists, `SELECT COUNT(*) FROM eval_trials WHERE eval_name = ? AND mode = 'rotate' AND run_id = ?`, evalName, runID); err != nil {
		return RotateEvalChoice{}, err
	}
	if exists > 0 {
		return RotateEvalChoice{}, ErrEvalTrialExists
	}
	var rows []struct {
		Variant string `db:"variant_name"`
		N       int    `db:"n"`
	}
	if err := tx.SelectContext(ctx, &rows, `SELECT variant_name, COUNT(*) AS n FROM eval_trials
		WHERE eval_name = ? AND mode = 'rotate' AND status IN ('applied', 'mixed') AND run_id IS NOT NULL
		GROUP BY variant_name`, evalName); err != nil {
		return RotateEvalChoice{}, err
	}
	counts := map[string]int{}
	for _, row := range rows {
		counts[row.Variant] = row.N
	}
	choice, err := choose(counts)
	if err != nil {
		return RotateEvalChoice{}, err
	}
	now := time.Now().UnixMilli()
	for _, trial := range append(slices.Clone(choice.Skipped), choice.Trial) {
		trial.Mode = EvalTrialRotate
		if trial.CreatedMs == 0 {
			trial.CreatedMs = now
		}
		trial.UpdatedMs = trial.CreatedMs
		if trial.InputsJSON == "" {
			trial.InputsJSON = "{}"
		}
		if _, err := tx.NamedExecContext(ctx, `INSERT INTO eval_trials (`+evalTrialColumns+`)
			VALUES (:id, :eval_name, :eval_json, :eval_digest, :mode, :variant_name, :variant_json, :primary_run_id,
				:inputs_json, :due_at, :run_id, :status, :reason, :created_ms, :updated_ms,
			:case_name, :repeat_n, :definition_json, :world_dir, :world_task_id, :waiting_since_ms,
			:review_preset, :review_preset_digest, :review_loop_id, :over_budget, :stage)`, trial); err != nil {
			return RotateEvalChoice{}, err
		}
	}
	if choice.VariantJSON != "" {
		result, err := tx.ExecContext(ctx, `UPDATE workflow_runs SET variant_json = ? WHERE id = ? AND variant_json = ''`, choice.VariantJSON, runID)
		if err != nil {
			return RotateEvalChoice{}, err
		}
		if n, err := result.RowsAffected(); err != nil {
			return RotateEvalChoice{}, err
		} else if n != 1 {
			return RotateEvalChoice{}, ErrRunHasVariant
		}
	}
	return choice, tx.Commit()
}

// SkipPendingEvalTrials skips an eval's trials whose run has not started,
// with the reason given: every one of them, or only those named. A trial
// whose run started meanwhile (SetEvalTrialRun) is left as it is. It
// returns the trials it skipped, as they are now.
func (s *Store) SkipPendingEvalTrials(ctx context.Context, evalName string, ids []string, reason string) ([]EvalTrial, error) {
	query := `SELECT ` + evalTrialColumns + ` FROM eval_trials WHERE eval_name = ? AND status = 'pending' AND run_id IS NULL`
	args := []any{evalName}
	if len(ids) > 0 {
		in, inArgs, err := sqlx.In(` AND id IN (?)`, ids)
		if err != nil {
			return nil, err
		}
		query += in
		args = append(args, inArgs...)
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var pending []EvalTrial
	if err := tx.SelectContext(ctx, &pending, tx.Rebind(query+` ORDER BY created_ms, id`), args...); err != nil {
		return nil, err
	}
	if len(pending) == 0 {
		return nil, nil
	}
	now := time.Now().UnixMilli()
	for i := range pending {
		if _, err := tx.ExecContext(ctx, `UPDATE eval_trials SET status = 'skipped', reason = ?, updated_ms = ?
			WHERE id = ? AND status = 'pending' AND run_id IS NULL`, reason, now, pending[i].ID); err != nil {
			return nil, err
		}
		pending[i].Status, pending[i].Reason, pending[i].UpdatedMs = EvalTrialSkipped, reason, now
	}
	return pending, tx.Commit()
}

// ReleaseEvalTrials marks an eval's pure trials that a budget's caps hold
// over budget (their eval's own caps no longer hold them) and puts their
// reason back to queued, so the starter asks again: those named, or every
// one when none is named. Only a pending pure trial whose reason is one of
// holdCodes is released: a shadow never waits, and another hold (a meter)
// is not lifted by it. A trial whose run started meanwhile is left as it
// is. It returns the trials it released, as they are now.
func (s *Store) ReleaseEvalTrials(ctx context.Context, evalName string, ids []string, holdCodes []string, queued string) ([]EvalTrial, error) {
	cond, condArgs := reasonsLike("reason", holdCodes)
	query := `SELECT ` + evalTrialColumns + ` FROM eval_trials WHERE eval_name = ? AND mode = 'pure' AND status = 'pending' AND run_id IS NULL AND ` + cond
	args := append([]any{evalName}, condArgs...)
	if len(ids) > 0 {
		in, inArgs, err := sqlx.In(` AND id IN (?)`, ids)
		if err != nil {
			return nil, err
		}
		query += in
		args = append(args, inArgs...)
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var pending []EvalTrial
	if err := tx.SelectContext(ctx, &pending, tx.Rebind(query+` ORDER BY created_ms, id`), args...); err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	for i := range pending {
		if _, err := tx.ExecContext(ctx, `UPDATE eval_trials SET over_budget = 1, reason = ?, updated_ms = ?
			WHERE id = ? AND status = 'pending' AND run_id IS NULL`, queued, now, pending[i].ID); err != nil {
			return nil, err
		}
		pending[i].OverBudget, pending[i].Reason, pending[i].UpdatedMs = true, queued, now
	}
	return pending, tx.Commit()
}
