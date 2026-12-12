package store

import (
	"context"
	"strings"
	"time"
)

// Shadow review outcomes (LEG-1093, spec LEG-1055 phase 3): once a real
// loop closes, each shadow review riding along with it is scored from the
// loop's history. review_shadow_pushes keeps what the author's pushes
// changed, read while the loop's checkout is there; review_shadow_outcomes
// keeps each shadow review's counts and evidence.

// ReviewShadowPush is what the author's push after a pass changed: the
// lines of the pass's pinned heads it changed, by pull request and path.
type ReviewShadowPush struct {
	LoopID string `db:"loop_id"`
	// Pass is the earlier pass, whose heads the lines are in.
	Pass int `db:"pass"`
	// Changed is {"<pr>": {"<path>": [[start, end], ...]}}; Unread lists
	// the pull requests whose change could not be read.
	Changed   string `db:"changed"`
	Unread    string `db:"unread"`
	CreatedMs int64  `db:"created_ms"`
}

// PutReviewShadowPush keeps a push, over one read before for the same
// loop and pass (the pass pinned again).
func (s *Store) PutReviewShadowPush(ctx context.Context, p ReviewShadowPush) error {
	if p.Changed == "" {
		p.Changed = "{}"
	}
	if p.Unread == "" {
		p.Unread = "[]"
	}
	p.CreatedMs = time.Now().UnixMilli()
	_, err := s.db.NamedExecContext(ctx, `INSERT INTO review_shadow_pushes (loop_id, pass, changed, unread, created_ms)
		VALUES (:loop_id, :pass, :changed, :unread, :created_ms)
		ON CONFLICT (loop_id, pass) DO UPDATE SET changed = excluded.changed, unread = excluded.unread, created_ms = excluded.created_ms`, p)
	return err
}

// ReviewShadowPushesOfLoop are a loop's pushes, by pass.
func (s *Store) ReviewShadowPushesOfLoop(ctx context.Context, loopID string) ([]ReviewShadowPush, error) {
	var out []ReviewShadowPush
	err := s.db.SelectContext(ctx, &out, `SELECT loop_id, pass, changed, unread, created_ms FROM review_shadow_pushes
		WHERE loop_id = ? ORDER BY pass`, loopID)
	return out, err
}

// ReviewShadowOutcome is a shadow review scored: each of its findings'
// labels counted, each real finding matched or missed, and the evidence.
type ReviewShadowOutcome struct {
	TrialID             string `db:"trial_id" json:"trial_id"`
	EvalName            string `db:"eval_name" json:"eval"`
	VariantName         string `db:"variant_name" json:"variant"`
	LoopID              string `db:"loop_id" json:"loop_id"`
	LoopOutcome         string `db:"loop_outcome" json:"loop_outcome"`
	ConfirmedByReviewer int    `db:"confirmed_by_reviewer" json:"confirmed_by_reviewer"`
	FixedByAuthor       int    `db:"fixed_by_author" json:"fixed_by_author"`
	RaisedByPerson      int    `db:"raised_by_person" json:"raised_by_person"`
	Unconfirmed         int    `db:"unconfirmed" json:"unconfirmed"`
	Matched             int    `db:"matched" json:"matched"`
	Missed              int    `db:"missed" json:"missed"`
	EvidenceJSON        string `db:"evidence_json" json:"-"`
	ScoredMs            int64  `db:"scored_ms" json:"scored_ms"`
}

const reviewShadowOutcomeColumns = `trial_id, eval_name, variant_name, loop_id, loop_outcome, confirmed_by_reviewer,
	fixed_by_author, raised_by_person, unconfirmed, matched, missed, evidence_json, scored_ms`

// InsertReviewShadowOutcome writes a shadow review's outcome, and says
// whether it wrote: a shadow review is scored once, the first writer's
// kept.
func (s *Store) InsertReviewShadowOutcome(ctx context.Context, o ReviewShadowOutcome) (bool, error) {
	if o.EvidenceJSON == "" {
		o.EvidenceJSON = "{}"
	}
	if o.ScoredMs == 0 {
		o.ScoredMs = time.Now().UnixMilli()
	}
	result, err := s.db.NamedExecContext(ctx, `INSERT INTO review_shadow_outcomes (`+reviewShadowOutcomeColumns+`)
		VALUES (:trial_id, :eval_name, :variant_name, :loop_id, :loop_outcome, :confirmed_by_reviewer,
			:fixed_by_author, :raised_by_person, :unconfirmed, :matched, :missed, :evidence_json, :scored_ms)
		ON CONFLICT (trial_id) DO NOTHING`, o)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// ReviewShadowOutcomesOfEval are an eval's scored shadow reviews, the
// newest first.
func (s *Store) ReviewShadowOutcomesOfEval(ctx context.Context, evalName string) ([]ReviewShadowOutcome, error) {
	var out []ReviewShadowOutcome
	err := s.db.SelectContext(ctx, &out, `SELECT `+reviewShadowOutcomeColumns+` FROM review_shadow_outcomes
		WHERE eval_name = ? ORDER BY scored_ms DESC, trial_id`, evalName)
	return out, err
}

// ReviewShadowTrialToScore is a shadow review whose real loop closed and
// that has no outcome yet.
type ReviewShadowTrialToScore struct {
	Trial       EvalTrial
	LoopOutcome string
	ClosedAt    string
}

// ReviewShadowTrialsToScore are the shadow reviews whose real loop closed
// and that have no outcome yet, the oldest first.
func (s *Store) ReviewShadowTrialsToScore(ctx context.Context) ([]ReviewShadowTrialToScore, error) {
	var rows []struct {
		EvalTrial
		LoopOutcome string `db:"loop_outcome"`
		ClosedAt    string `db:"loop_closed_at"`
	}
	err := s.db.SelectContext(ctx, &rows, `SELECT `+prefixColumns("t.", evalTrialColumns)+`, l.outcome AS loop_outcome, l.closed_at AS loop_closed_at
		FROM eval_trials t JOIN review_loops l ON l.id = t.review_loop_id
		WHERE t.mode = 'review_shadow' AND l.state = 'closed'
			AND NOT EXISTS (SELECT 1 FROM review_shadow_outcomes o WHERE o.trial_id = t.id)
		ORDER BY t.created_ms, t.id`)
	if err != nil {
		return nil, err
	}
	out := make([]ReviewShadowTrialToScore, 0, len(rows))
	for _, r := range rows {
		out = append(out, ReviewShadowTrialToScore{Trial: r.EvalTrial, LoopOutcome: r.LoopOutcome, ClosedAt: r.ClosedAt})
	}
	return out, nil
}

// prefixColumns is a column list with each column named through alias.
func prefixColumns(alias, columns string) string {
	parts := strings.Split(columns, ",")
	for i, c := range parts {
		parts[i] = alias + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}
