package service

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// Shadow reviews on the scorecard (LEG-1093): an eval of review-loop in
// mode shadow scores no run, so its shadow reviews' outcomes are a section
// of their own, by variant, each shadow review with its evidence. The
// filters that apply are the variant (its name), the mode (shadow) and
// the period (when each was scored).

// ScorecardShadowReviews are one variant's scored shadow reviews.
type ScorecardShadowReviews struct {
	Variant string `json:"variant"`
	// Preset is the review preset the variant's newest shadow review froze
	// (LEG-1094); "" until one resolved it.
	Preset  string             `json:"preset,omitempty"`
	Reviews int                `json:"reviews"`
	Counts  ShadowReviewCounts `json:"counts"`
	// Confirmed is the share of the shadow's findings something other than
	// the shadow confirmed (any label but unconfirmed); Recall the share of
	// the real loops' findings it matched. Each nil with nothing to share.
	Confirmed *float64 `json:"confirmed"`
	Recall    *float64 `json:"recall"`
	// Thin is fewer than MinScorecardN shadow reviews.
	Thin     bool                     `json:"thin"`
	Outcomes []ScorecardShadowOutcome `json:"outcomes"`
}

// ScorecardShadowOutcome is one shadow review's outcome with its evidence
// (ShadowReviewEvidence).
type ScorecardShadowOutcome struct {
	store.ReviewShadowOutcome
	Evidence json.RawMessage `json:"evidence"`
}

// shadowReviews are an eval's scored shadow reviews by variant, the newest
// EvalScorecardMaxRuns, under the filter; scored says it has one under no
// filter.
func (c *EvalScorecards) shadowReviews(ctx context.Context, name string, filter EvalScorecardFilter) (rows []ScorecardShadowReviews, scored bool, err error) {
	outcomes, err := c.db.ReviewShadowOutcomesOfEval(ctx, name)
	if err != nil {
		return nil, false, err
	}
	byVariant := map[string]*ScorecardShadowReviews{}
	kept := 0
	for _, o := range outcomes {
		if kept == EvalScorecardMaxRuns || !shadowOutcomeMatches(o, filter) {
			continue
		}
		kept++
		row := byVariant[o.VariantName]
		if row == nil {
			row = &ScorecardShadowReviews{Variant: o.VariantName, Outcomes: []ScorecardShadowOutcome{}}
			byVariant[o.VariantName] = row
		}
		row.add(o)
		if row.Preset == "" {
			if row.Preset, err = c.trialPreset(ctx, o.TrialID); err != nil {
				return nil, false, err
			}
		}
	}
	out := make([]ScorecardShadowReviews, 0, len(byVariant))
	for _, row := range byVariant {
		row.rate()
		out = append(out, *row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Variant < out[j].Variant })
	return out, len(outcomes) > 0, nil
}

// trialPreset is the review preset a shadow review froze; "" for none, or
// a trial no longer there.
func (c *EvalScorecards) trialPreset(ctx context.Context, trialID string) (string, error) {
	trial, err := c.db.GetEvalTrial(ctx, trialID)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	return trial.ReviewPreset, err
}

// shadowOutcomeMatches says an outcome is under the filter.
func shadowOutcomeMatches(o store.ReviewShadowOutcome, filter EvalScorecardFilter) bool {
	if filter.Variant != "" && filter.Variant != o.VariantName {
		return false
	}
	if filter.Mode != "" && filter.Mode != store.TrialShadow {
		return false
	}
	return filter.Since == nil || !time.UnixMilli(o.ScoredMs).Before(*filter.Since)
}

func (row *ScorecardShadowReviews) add(o store.ReviewShadowOutcome) {
	row.Reviews++
	row.Counts = row.Counts.Plus(ShadowReviewCounts{ConfirmedByReviewer: o.ConfirmedByReviewer, FixedByAuthor: o.FixedByAuthor,
		RaisedByPerson: o.RaisedByPerson, Unconfirmed: o.Unconfirmed, Matched: o.Matched, Missed: o.Missed})
	evidence := json.RawMessage(o.EvidenceJSON)
	if !json.Valid(evidence) {
		evidence = json.RawMessage("{}")
	}
	row.Outcomes = append(row.Outcomes, ScorecardShadowOutcome{ReviewShadowOutcome: o, Evidence: evidence})
}

// rate fills the rates and thinness from the counts.
func (row *ScorecardShadowReviews) rate() {
	c := row.Counts
	row.Confirmed = share(c.ShadowFindings()-c.Unconfirmed, c.ShadowFindings())
	row.Recall = share(c.Matched, c.Matched+c.Missed)
	row.Thin = row.Reviews < MinScorecardN
}

// share is n of of, nil when of is 0.
func share(n, of int) *float64 {
	if of == 0 {
		return nil
	}
	v := float64(n) / float64(of)
	return &v
}
