package store

import (
	"context"
	"testing"
)

// A repeated nit is kept on its pass with the finding it repeats, and the
// lists of a loop's findings leave it out (LEG-1101).
func TestARepeatedNitIsKeptOnItsPassButNotListedAsAFinding(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, loop := loopAtPassOne(t)
	next := loop
	next.Pass, next.Phase = 2, "reviewing"
	if err := s.StartHandoffReviewPass(ctx, HandoffReviewPass{TaskID: "widget-card", Pass: 2, State: "reviewing", StartedAt: "2024-01-02T00:00:00Z"}, nil, next, 1); err != nil {
		t.Fatal(err)
	}
	findings := []HandoffReviewFinding{
		{ID: "f-posted", TaskID: "widget-card", Pass: 2, PR: 7, Severity: "nit", Title: "posted", Body: "b", Path: "a.go", Line: 40, StartLine: 30},
		{ID: "f-repeat", TaskID: "widget-card", Pass: 2, PR: 7, Severity: "nit", Title: "repeat", Body: "b", Path: "a.go", Line: 20, StartLine: 10,
			Status: ReviewFindingRepeated, Repeats: "f-earlier"},
	}
	if err := s.SubmitHandoffReviewPass(ctx, HandoffReviewPass{TaskID: "widget-card", Pass: 2, State: "submitted", Verdict: "clean"}, findings, nil); err != nil {
		t.Fatal(err)
	}
	listed, err := s.ListHandoffReviewFindings(ctx, "widget-card")
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 2 || listed[0].ID != "f-1" || listed[1].ID != "f-posted" {
		t.Fatalf("findings = %+v; want pass 1's and the posted one", listed)
	}
	l := mustLoop(t, s)
	repeated, err := s.ListReviewLoopRepeatedNits(ctx, l.LoopID)
	if err != nil {
		t.Fatal(err)
	}
	if len(repeated) != 1 || repeated[0].ID != "f-repeat" || repeated[0].Repeats != "f-earlier" || repeated[0].Pass != 2 {
		t.Fatalf("repeated = %+v", repeated)
	}
}
