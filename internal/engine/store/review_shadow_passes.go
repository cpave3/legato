package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Shadow passes (LEG-1091, spec LEG-1055 phase 3): a shadow review (an
// eval_trials row of mode EvalTrialReviewShadow) has one shadow pass for
// each pass of the real loop it rides along with. A shadow pass never
// posts: its review is captured here.

// A shadow pass's states (ReviewShadowPass.State).
const (
	// ReviewShadowSkipped: never started, for Reason (no queue).
	ReviewShadowSkipped = "skipped"
	// ReviewShadowStarting: its manifest and prompt are being decided, or
	// its reviewer started; it holds an evals.max_concurrent place.
	ReviewShadowStarting = "starting"
	// ReviewShadowReviewing: its reviewer runs; it holds a place.
	ReviewShadowReviewing = "reviewing"
	// ReviewShadowCaptured: its review was captured.
	ReviewShadowCaptured = "captured"
	// ReviewShadowFailed: it could not be decided or its reviewer could
	// not run, for Reason.
	ReviewShadowFailed = "failed"
)

// ErrReviewShadowPassExists is a second shadow pass of one shadow review
// for one real pass.
var ErrReviewShadowPassExists = errors.New("the shadow review already has a shadow pass for this pass")

// ReviewShadowPass is one shadow pass.
type ReviewShadowPass struct {
	ID      string `db:"id" json:"id"`
	TrialID string `db:"trial_id" json:"trial_id"`
	// LoopID and Pass are the real loop and the real pass it rides along.
	LoopID      string `db:"loop_id" json:"loop_id"`
	Pass        int    `db:"pass" json:"pass"`
	VariantName string `db:"variant_name" json:"variant"`
	State       string `db:"state" json:"state"`
	Reason      string `db:"reason" json:"reason,omitempty"`
	// BaselinePass is the pass it reviews the changes since: 0 is a full
	// review.
	BaselinePass int `db:"baseline_pass" json:"baseline_pass"`
	// Pins are the real pass's pinned pull requests, as JSON.
	Pins             string  `db:"pins" json:"pins"`
	ReviewerSettings string  `db:"reviewer_settings" json:"reviewer_settings,omitempty"`
	Manifest         *string `db:"manifest" json:"manifest,omitempty"`
	Prompt           *string `db:"prompt" json:"prompt,omitempty"`
	Submission       *string `db:"submission" json:"submission,omitempty"`
	Review           *string `db:"review" json:"review,omitempty"`
	ExecutionID      string  `db:"execution_id" json:"execution_id,omitempty"`
	CreatedMs        int64   `db:"created_ms" json:"created_ms"`
	UpdatedMs        int64   `db:"updated_ms" json:"updated_ms"`
}

const reviewShadowPassColumns = `id, trial_id, loop_id, pass, variant_name, state, reason, baseline_pass, pins,
	reviewer_settings, manifest, prompt, submission, review, execution_id, created_ms, updated_ms`

// InsertReviewShadowPass records a shadow pass;
// ErrReviewShadowPassExists when its shadow review already has one for
// the pass.
func (s *Store) InsertReviewShadowPass(ctx context.Context, p ReviewShadowPass) error {
	if p.CreatedMs == 0 {
		p.CreatedMs = time.Now().UnixMilli()
	}
	p.UpdatedMs = p.CreatedMs
	if p.Pins == "" {
		p.Pins = "[]"
	}
	result, err := s.db.NamedExecContext(ctx, `INSERT INTO review_shadow_passes (`+reviewShadowPassColumns+`)
		VALUES (:id, :trial_id, :loop_id, :pass, :variant_name, :state, :reason, :baseline_pass, :pins,
			:reviewer_settings, :manifest, :prompt, :submission, :review, :execution_id, :created_ms, :updated_ms)
		ON CONFLICT DO NOTHING`, p)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrReviewShadowPassExists
	}
	return nil
}

// ReviewShadowPassOf is a shadow review's shadow pass of a real pass;
// ErrNotFound for none.
func (s *Store) ReviewShadowPassOf(ctx context.Context, trialID string, pass int) (ReviewShadowPass, error) {
	var p ReviewShadowPass
	err := s.db.GetContext(ctx, &p, `SELECT `+reviewShadowPassColumns+` FROM review_shadow_passes WHERE trial_id = ? AND pass = ?`, trialID, pass)
	if errors.Is(err, sql.ErrNoRows) {
		return ReviewShadowPass{}, ErrNotFound
	}
	return p, err
}

// GetReviewShadowPass reads one shadow pass; ErrNotFound for none.
func (s *Store) GetReviewShadowPass(ctx context.Context, id string) (ReviewShadowPass, error) {
	var p ReviewShadowPass
	err := s.db.GetContext(ctx, &p, `SELECT `+reviewShadowPassColumns+` FROM review_shadow_passes WHERE id = ?`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ReviewShadowPass{}, ErrNotFound
	}
	return p, err
}

// ReviewShadowPassOfExecution is the shadow pass whose reviewer, or one of
// whose parts' reviewers (LEG-1100), runs as an execution (LEG-1092):
// where its submit_review goes. ErrNotFound for none.
func (s *Store) ReviewShadowPassOfExecution(ctx context.Context, executionID string) (ReviewShadowPass, error) {
	var p ReviewShadowPass
	if executionID == "" {
		return p, ErrNotFound
	}
	err := s.db.GetContext(ctx, &p, `SELECT `+reviewShadowPassColumns+` FROM review_shadow_passes WHERE execution_id = ?
		OR id IN (SELECT shadow_pass_id FROM review_shadow_pass_parts WHERE execution_id = ?)
		ORDER BY created_ms DESC, id DESC LIMIT 1`, executionID, executionID)
	if errors.Is(err, sql.ErrNoRows) {
		return ReviewShadowPass{}, ErrNotFound
	}
	return p, err
}

// ReviewShadowPassesOfLoop are the shadow passes riding along a real loop,
// by pass, then variant.
func (s *Store) ReviewShadowPassesOfLoop(ctx context.Context, loopID string) ([]ReviewShadowPass, error) {
	var out []ReviewShadowPass
	err := s.db.SelectContext(ctx, &out, `SELECT `+reviewShadowPassColumns+` FROM review_shadow_passes
		WHERE loop_id = ? ORDER BY pass, variant_name, id`, loopID)
	return out, err
}

// SetReviewShadowPassPlan records what a shadow pass's start decided: the
// pass it reviews since, its reviewer's settings, its manifest and its
// prompt.
func (s *Store) SetReviewShadowPassPlan(ctx context.Context, id string, baseline int, settings, manifest, prompt string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE review_shadow_passes SET baseline_pass = ?, reviewer_settings = ?, manifest = ?, prompt = ?,
		updated_ms = ? WHERE id = ?`, baseline, settings, manifest, prompt, time.Now().UnixMilli(), id)
	return err
}

// SetReviewShadowPassState sets a shadow pass's state and its reason.
func (s *Store) SetReviewShadowPassState(ctx context.Context, id, state, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE review_shadow_passes SET state = ?, reason = ?, updated_ms = ? WHERE id = ?`,
		state, reason, time.Now().UnixMilli(), id)
	return err
}

// FailInterruptedReviewShadowPasses fails, for reason, every shadow pass
// no process carries on any more: one still starting that was made before
// the caller's process began (only the goroutine that admitted it decides
// it, and that process ended), and one reviewing whose reviewer's
// execution is missing or ended; for a shadow pass of parts (LEG-1100),
// one with a part still reviewing whose reviewer's is. It returns how many
// it failed.
func (s *Store) FailInterruptedReviewShadowPasses(ctx context.Context, reason string, before time.Time) (int64, error) {
	const notRunning = `NOT EXISTS (SELECT 1 FROM executions e WHERE e.id = %s AND e.status = 'running')`
	parts := `EXISTS (SELECT 1 FROM review_shadow_pass_parts q WHERE q.shadow_pass_id = review_shadow_passes.id)`
	partGone := `EXISTS (SELECT 1 FROM review_shadow_pass_parts q WHERE q.shadow_pass_id = review_shadow_passes.id
		AND q.state = 'reviewing' AND ` + fmt.Sprintf(notRunning, "q.execution_id") + `)`
	result, err := s.db.ExecContext(ctx, `UPDATE review_shadow_passes SET state = 'failed', reason = ?, updated_ms = ?
		WHERE (state = 'starting' AND created_ms < ?) OR (state = 'reviewing' AND (
			(NOT `+parts+` AND `+fmt.Sprintf(notRunning, "review_shadow_passes.execution_id")+`) OR `+partGone+`))`,
		reason, time.Now().UnixMilli(), before.UnixMilli())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// StartReviewShadowPass records a shadow pass's reviewer, by its
// execution, and makes it reviewing.
func (s *Store) StartReviewShadowPass(ctx context.Context, id, executionID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE review_shadow_passes SET state = 'reviewing', reason = '', execution_id = ?, updated_ms = ?
		WHERE id = ?`, executionID, time.Now().UnixMilli(), id)
	return err
}

// SetReviewShadowSubmission records the shadow reviewer's submission.
func (s *Store) SetReviewShadowSubmission(ctx context.Context, id, submission string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE review_shadow_passes SET submission = ?, updated_ms = ? WHERE id = ?`,
		submission, time.Now().UnixMilli(), id)
	return err
}

// CaptureReviewShadowReview records the review a shadow pass's submission
// became, which is never posted, and makes it captured.
func (s *Store) CaptureReviewShadowReview(ctx context.Context, id, review string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE review_shadow_passes SET review = ?, state = 'captured', reason = '', updated_ms = ? WHERE id = ?`,
		review, time.Now().UnixMilli(), id)
	return err
}

// ReviewShadowTrialOf is an eval's shadow review of a real loop under a
// variant; ErrNotFound for none.
func (s *Store) ReviewShadowTrialOf(ctx context.Context, evalName, loopID, variant string) (EvalTrial, error) {
	var trial EvalTrial
	err := s.db.GetContext(ctx, &trial, `SELECT `+evalTrialColumns+` FROM eval_trials
		WHERE mode = 'review_shadow' AND eval_name = ? AND review_loop_id = ? AND variant_name = ?`, evalName, loopID, variant)
	if errors.Is(err, sql.ErrNoRows) {
		return EvalTrial{}, ErrNotFound
	}
	return trial, err
}

// reviewShadowPassesHolding counts the evals.max_concurrent places shadow
// passes hold: one for each starting or reviewing, or one for each of its
// parts (LEG-1100).
const reviewShadowPassesHolding = `(SELECT COALESCE(SUM(` + shadowPassPlaces + `), 0) FROM review_shadow_passes p WHERE p.state IN ('starting', 'reviewing'))`
