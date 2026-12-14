package service

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// Shadow review outcomes reach the scorecard per variant, with each
// shadow review's evidence (LEG-1093).
func TestShadowReviewOutcomesReachTheScorecardPerVariant(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := storetest.New(t)
	old := time.Now().Add(-48 * time.Hour).UnixMilli()
	for _, o := range []store.ReviewShadowOutcome{
		{TrialID: "et-1", EvalName: "presets", VariantName: "scoped", LoopID: "rl-1", ConfirmedByReviewer: 2, Unconfirmed: 2, Matched: 1, Missed: 1,
			EvidenceJSON: `{"passes":[]}`},
		{TrialID: "et-2", EvalName: "presets", VariantName: "scoped", LoopID: "rl-2", FixedByAuthor: 1, RaisedByPerson: 1, Matched: 2, ScoredMs: old},
		{TrialID: "et-3", EvalName: "presets", VariantName: "strict", LoopID: "rl-1", Unconfirmed: 1, Missed: 2},
		{TrialID: "et-4", EvalName: "other", VariantName: "scoped", LoopID: "rl-1", Matched: 9},
	} {
		if _, err := db.InsertReviewShadowOutcome(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	cards := NewEvalScorecards(db, EvalScorecardOptions{})
	card, err := cards.Scorecard(ctx, "presets", EvalScorecardFilter{})
	if err != nil {
		t.Fatalf("an eval with only shadow reviews has a scorecard: %v", err)
	}
	if len(card.ShadowReviews) != 2 || card.ShadowReviews[0].Variant != "scoped" || card.ShadowReviews[1].Variant != "strict" {
		t.Fatalf("shadow reviews %+v", card.ShadowReviews)
	}
	scoped := card.ShadowReviews[0]
	want := ShadowReviewCounts{ConfirmedByReviewer: 2, FixedByAuthor: 1, RaisedByPerson: 1, Unconfirmed: 2, Matched: 3, Missed: 1}
	if scoped.Reviews != 2 || scoped.Counts != want || !scoped.Thin || len(scoped.Outcomes) != 2 {
		t.Fatalf("scoped %+v", scoped)
	}
	if scoped.Confirmed == nil || *scoped.Confirmed != 4.0/6 || scoped.Recall == nil || *scoped.Recall != 0.75 {
		t.Fatalf("scoped rates %v, %v", scoped.Confirmed, scoped.Recall)
	}
	if string(scoped.Outcomes[0].Evidence) != `{"passes":[]}` || scoped.Outcomes[0].TrialID != "et-1" {
		t.Fatalf("the newest outcome first, with its evidence: %+v", scoped.Outcomes[0])
	}
	if strict := card.ShadowReviews[1]; strict.Confirmed == nil || *strict.Confirmed != 0 || *strict.Recall != 0 {
		t.Fatalf("strict %+v", strict)
	}

	since := time.Now().Add(-time.Hour)
	card, err = cards.Scorecard(ctx, "presets", EvalScorecardFilter{Variant: "scoped", Since: &since})
	if err != nil || len(card.ShadowReviews) != 1 || card.ShadowReviews[0].Reviews != 1 {
		t.Fatalf("filtered %+v, %v", card, err)
	}
	if card, err = cards.Scorecard(ctx, "presets", EvalScorecardFilter{Mode: "pure"}); err != nil || len(card.ShadowReviews) != 0 {
		t.Fatalf("a pure scorecard has no shadow reviews: %+v, %v", card, err)
	}
}

// A shadow review row names the review preset its variant's shadow reviews
// froze, so each preset variant reads as a row of its own (LEG-1094).
func TestAShadowReviewRowNamesItsPreset(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := storetest.New(t)
	for _, trial := range []store.EvalTrial{
		{ID: "et-1", EvalName: "presets", Mode: store.EvalTrialReviewShadow, VariantName: "scoped", Status: "applied", ReviewPreset: "scoped", ReviewLoopID: "rl-1"},
		{ID: "et-2", EvalName: "presets", Mode: store.EvalTrialReviewShadow, VariantName: "strict", Status: "applied", ReviewLoopID: "rl-1"},
	} {
		if err := db.InsertEvalTrial(ctx, trial); err != nil {
			t.Fatal(err)
		}
	}
	for _, o := range []store.ReviewShadowOutcome{
		{TrialID: "et-1", EvalName: "presets", VariantName: "scoped", LoopID: "rl-1", Matched: 1},
		{TrialID: "et-2", EvalName: "presets", VariantName: "strict", LoopID: "rl-1", Missed: 1},
	} {
		if _, err := db.InsertReviewShadowOutcome(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	card, err := NewEvalScorecards(db, EvalScorecardOptions{}).Scorecard(ctx, "presets", EvalScorecardFilter{})
	if err != nil || len(card.ShadowReviews) != 2 {
		t.Fatalf("%+v, %v", card, err)
	}
	if card.ShadowReviews[0].Preset != "scoped" || card.ShadowReviews[1].Preset != "" {
		t.Errorf("presets %q, %q", card.ShadowReviews[0].Preset, card.ShadowReviews[1].Preset)
	}
}
