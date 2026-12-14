package store

import (
	"context"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// Eval budgets (LEG-920, spec LEG-905 § Budgets): what an eval's trials
// spent, read from the owning tables (trials, runs, token usage), and the
// expiry of work that waited pending on a budget for too long.

// UsageRoleScorer is the role of a judge's model requests (LEG-932): they
// are a scorer's, never the trial's, and count against
// scorer_tokens_per_day.
const UsageRoleScorer = "scorer"

// EvalTrialsStartedBetween counts an eval's trials (every eval's when
// evalName is "") that started in [from,
// to): those whose run was made then, and those queued then (pending with
// no reason) whose run is about to be. A trial skipped, or pending on a
// budget, spent nothing; nor did a rotate trial, whose run is a real run
// (LEG-925). Each shadow pass of a shadow review made then and not skipped
// counts as one (LEG-1091), or as one for each of its parts (LEG-1100); the
// shadow review's own row, which has no run, counts as none.
func (s *Store) EvalTrialsStartedBetween(ctx context.Context, evalName string, from, to time.Time) (int, error) {
	var n int
	err := s.db.GetContext(ctx, &n, `SELECT (SELECT COUNT(*) FROM eval_trials t
		LEFT JOIN workflow_runs r ON r.id = t.run_id
		WHERE (? = '' OR t.eval_name = ?) AND t.mode <> 'rotate' AND (
			(t.run_id IS NOT NULL AND r.id IS NOT NULL AND CAST(strftime('%s', r.created_at) AS INTEGER) * 1000 >= ? AND CAST(strftime('%s', r.created_at) AS INTEGER) * 1000 < ?)
			OR (t.run_id IS NULL AND t.status = 'pending' AND t.reason = '' AND t.created_ms >= ? AND t.created_ms < ?)))
		+ (SELECT COALESCE(SUM(`+shadowPassPlaces+`), 0) FROM review_shadow_passes p JOIN eval_trials t ON t.id = p.trial_id
			WHERE (? = '' OR t.eval_name = ?) AND p.state <> 'skipped' AND p.created_ms >= ? AND p.created_ms < ?)`,
		evalName, evalName, from.UnixMilli(), to.UnixMilli(), from.UnixMilli(), to.UnixMilli(), evalName, evalName, from.UnixMilli(), to.UnixMilli())
	return n, err
}

// EvalTrialTokensBetween sums the tokens (input, output, cache read and
// write) of the model requests made in [from, to) for an eval's trial runs
// (every eval's when evalName is ""):
// requests of spans whose outermost run is one of its trials' runs, or
// whose execution is one of its shadow reviewers' (LEG-1092), parts' too
// (LEG-1100), a
// judge's (UsageRoleScorer) and rotate trials' real runs (LEG-925) left
// out. Days kept only as rollups count by their local day.
func (s *Store) EvalTrialTokensBetween(ctx context.Context, evalName string, from, to time.Time) (int64, error) {
	const tokens = `input_tokens + output_tokens + cache_read_tokens + cache_write_tokens`
	// A shadow reviewer's spans name no run (its tokens are no part of the
	// real loop's): they are its shadow review's by execution (LEG-1092).
	const spans = `SELECT u.id FROM usage_spans u WHERE u.role <> '` + UsageRoleScorer + `' AND (u.root_run_id IN
		(SELECT t.run_id FROM eval_trials t WHERE (? = '' OR t.eval_name = ?) AND t.mode <> 'rotate' AND t.run_id IS NOT NULL)
		OR u.execution_id IN (SELECT p.execution_id FROM review_shadow_passes p JOIN eval_trials t ON t.id = p.trial_id
			WHERE (? = '' OR t.eval_name = ?) AND p.execution_id <> '')
		OR u.execution_id IN (SELECT q.execution_id FROM review_shadow_pass_parts q JOIN review_shadow_passes p ON p.id = q.shadow_pass_id
			JOIN eval_trials t ON t.id = p.trial_id WHERE (? = '' OR t.eval_name = ?) AND q.execution_id <> ''))`
	var n int64
	err := s.db.GetContext(ctx, &n, `SELECT
		COALESCE((SELECT SUM(`+tokens+`) FROM usage_events WHERE span_id IN (`+spans+`) AND at_ms >= ? AND at_ms < ?), 0) +
		COALESCE((SELECT SUM(`+tokens+`) FROM usage_rollups WHERE span_id IN (`+spans+`) AND day >= ? AND day < ?), 0)`,
		evalName, evalName, evalName, evalName, evalName, evalName, from.UnixMilli(), to.UnixMilli(),
		evalName, evalName, evalName, evalName, evalName, evalName, from.Format(time.DateOnly), to.Format(time.DateOnly))
	return n, err
}

// reasonsLike is a SQL condition on a reason column: it is one of the codes,
// or begins with one and a colon.
func reasonsLike(column string, codes []string) (string, []any) {
	if len(codes) == 0 {
		return "0", nil
	}
	var parts []string
	var args []any
	for _, code := range codes {
		parts = append(parts, column+` = ? OR `+column+` LIKE ?`)
		args = append(args, code, code+":%")
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// ExpirePendingEvalTrials ends the trials that began waiting on a budget
// before a time (waiting_since_ms; created_ms for one held before it was
// kept) with a reason that is one of the codes: skipped with the reason
// given. It returns the trials it ended.
func (s *Store) ExpirePendingEvalTrials(ctx context.Context, before time.Time, codes []string, reason string) ([]EvalTrial, error) {
	cond, args := reasonsLike("reason", codes)
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var expired []EvalTrial
	if err := tx.SelectContext(ctx, &expired, `SELECT `+evalTrialColumns+` FROM eval_trials
		WHERE status = 'pending' AND run_id IS NULL AND COALESCE(waiting_since_ms, created_ms) < ? AND `+cond, append([]any{before.UnixMilli()}, args...)...); err != nil {
		return nil, err
	}
	if len(expired) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(expired))
	for _, trial := range expired {
		ids = append(ids, trial.ID)
	}
	query, inArgs, err := sqlx.In(`UPDATE eval_trials SET status = 'skipped', reason = ?, updated_ms = ? WHERE id IN (?) AND status = 'pending'`,
		reason, time.Now().UnixMilli(), ids)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, tx.Rebind(query), inArgs...); err != nil {
		return nil, err
	}
	return expired, tx.Commit()
}

// ExpirePendingEvalScores ends the live scores pending since before a time
// with a reason that is one of the codes (a budget's wait, a token
// capture's): the status and reason given (skipped or unknown, never a
// fail). It returns the scores it ended, as they were.
func (s *Store) ExpirePendingEvalScores(ctx context.Context, before time.Time, codes []string, status, reason string) ([]EvalScore, error) {
	cond, args := reasonsLike("reason", codes)
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var expired []EvalScore
	if err := tx.SelectContext(ctx, &expired, `SELECT `+evalScoreColumns+` FROM eval_scores
		WHERE status = 'pending' AND superseded_at_ms IS NULL AND pending_since_ms < ? AND `+cond,
		append([]any{before.UnixMilli()}, args...)...); err != nil {
		return nil, err
	}
	if len(expired) == 0 {
		return nil, nil
	}
	ids := make([]int64, 0, len(expired))
	for _, score := range expired {
		ids = append(ids, score.ID)
	}
	now := time.Now().UnixMilli()
	query, inArgs, err := sqlx.In(`UPDATE eval_scores SET status = ?, reason = ?, pending_since_ms = NULL, scored_ms = ?, updated_ms = ?
		WHERE id IN (?) AND status = 'pending'`, status, reason, now, now, ids)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, tx.Rebind(query), inArgs...); err != nil {
		return nil, err
	}
	return expired, tx.Commit()
}
