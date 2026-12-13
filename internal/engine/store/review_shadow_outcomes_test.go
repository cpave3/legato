package store

import (
	"context"
	"testing"
)

// A push is kept per loop and earlier pass, the last read winning.
func TestAShadowPushIsKeptPerLoopAndPass(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	if err := s.PutReviewShadowPush(ctx, ReviewShadowPush{LoopID: "rl-1", Pass: 1, Changed: `{"7":{"a.go":[[1,2]]}}`}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutReviewShadowPush(ctx, ReviewShadowPush{LoopID: "rl-1", Pass: 1, Changed: `{"7":{"a.go":[[3,4]]}}`, Unread: `["#8: gone"]`}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutReviewShadowPush(ctx, ReviewShadowPush{LoopID: "rl-2", Pass: 1}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReviewShadowPushesOfLoop(ctx, "rl-1")
	if err != nil || len(got) != 1 || got[0].Changed != `{"7":{"a.go":[[3,4]]}}` || got[0].Unread != `["#8: gone"]` {
		t.Fatalf("pushes %+v, %v", got, err)
	}
}

// A shadow review is to score once its loop closed and until it has an
// outcome, which is written once.
func TestAShadowReviewIsScoredOnceItsLoopClosed(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	loop := mustOpen(t, s, runLoop(t, s, "wr-1", "acme/widget", 7))
	reviewShadowTrial(t, s, "et-1", "presets", loop.ID, "scoped")
	if due, err := s.ReviewShadowTrialsToScore(ctx); err != nil || len(due) != 0 {
		t.Fatalf("an open loop's shadow review is not due: %+v, %v", due, err)
	}
	if _, _, err := s.CloseReviewLoop(ctx, loop.ID, "approved", "2026-12-12T10:00:00Z"); err != nil {
		t.Fatal(err)
	}
	due, err := s.ReviewShadowTrialsToScore(ctx)
	if err != nil || len(due) != 1 || due[0].Trial.ID != "et-1" || due[0].LoopOutcome != "approved" || due[0].ClosedAt != "2026-12-12T10:00:00Z" {
		t.Fatalf("due %+v, %v", due, err)
	}
	out := ReviewShadowOutcome{TrialID: "et-1", EvalName: "presets", VariantName: "scoped", LoopID: loop.ID, LoopOutcome: "approved",
		ConfirmedByReviewer: 1, FixedByAuthor: 2, RaisedByPerson: 3, Unconfirmed: 4, Matched: 5, Missed: 6, EvidenceJSON: `{"x":1}`}
	if written, err := s.InsertReviewShadowOutcome(ctx, out); err != nil || !written {
		t.Fatalf("written %v, %v", written, err)
	}
	out.Matched = 9
	if written, err := s.InsertReviewShadowOutcome(ctx, out); err != nil || written {
		t.Fatalf("a second outcome: written %v, %v", written, err)
	}
	if due, err := s.ReviewShadowTrialsToScore(ctx); err != nil || len(due) != 0 {
		t.Fatalf("a scored shadow review is not due: %+v, %v", due, err)
	}
	got, err := s.ReviewShadowOutcomesOfEval(ctx, "presets")
	if err != nil || len(got) != 1 || got[0].Matched != 5 || got[0].Missed != 6 || got[0].EvidenceJSON != `{"x":1}` || got[0].ScoredMs == 0 {
		t.Fatalf("outcomes %+v, %v", got, err)
	}
}
