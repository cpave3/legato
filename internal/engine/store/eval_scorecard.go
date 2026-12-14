package store

import (
	"context"
	"time"
)

// EvalScoredRun is a run an eval has live scores of, with what a scorecard
// groups and filters it by (LEG-914): its subject version, its trial mode
// and bound variant, when it ended, and the eval's trial of it, if any.
type EvalScoredRun struct {
	ID               string `db:"id"`
	DefinitionDigest string `db:"definition_digest"`
	TrialMode        string `db:"trial_mode"`
	VariantJSON      string `db:"variant_json"`
	CreatedAt        string `db:"created_at"`
	// EndedAt is when it ended (UTC, SQLite's form), "" when it has not.
	EndedAt string `db:"ended_at"`
	// The eval's trial of the run: "" when it has none.
	TrialRowMode string `db:"trial_row_mode"`
	TrialStatus  string `db:"trial_status"`
	TrialVariant string `db:"trial_variant"`
	TrialReason  string `db:"trial_reason"`
	// TrialStage is a staged pure eval's trial's stage, "" for none.
	TrialStage string `db:"trial_stage"`
}

// EvalScoredRuns are the runs an eval has live scores of that ended at or
// after since (all when nil), the newest first, at most limit; truncated
// says more were left out.
func (s *Store) EvalScoredRuns(ctx context.Context, evalName string, since *time.Time, limit int) (runs []EvalScoredRun, truncated bool, err error) {
	sinceText := ""
	if since != nil {
		sinceText = since.UTC().Format("2006-01-02 15:04:05")
	}
	err = s.db.SelectContext(ctx, &runs, `SELECT r.id, r.definition_digest, r.trial_mode, r.variant_json, r.created_at,
		`+runEndedAt+` AS ended_at, COALESCE(t.mode, '') AS trial_row_mode, COALESCE(t.status, '') AS trial_status,
		COALESCE(t.variant_name, '') AS trial_variant, COALESCE(t.reason, '') AS trial_reason, COALESCE(t.stage, '') AS trial_stage
		FROM workflow_runs r LEFT JOIN eval_trials t ON t.run_id = r.id AND t.eval_name = ?
		WHERE r.id IN (SELECT DISTINCT run_id FROM eval_scores WHERE eval_name = ? AND superseded_at_ms IS NULL)
		AND (? = '' OR datetime(COALESCE(NULLIF(`+runEndedAt+`, ''), r.created_at)) >= datetime(?))
		ORDER BY datetime(COALESCE(NULLIF(`+runEndedAt+`, ''), r.created_at)) DESC, r.id DESC LIMIT ?`,
		evalName, evalName, sinceText, sinceText, limit+1)
	if err != nil {
		return nil, false, err
	}
	if len(runs) > limit {
		return runs[:limit], true, nil
	}
	return runs, false, nil
}
