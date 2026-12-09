package store

import (
	"context"
	"errors"
	"testing"
)

// LEG-1040: a pass refused because another of its loop is in flight is told
// by name, never as the index's constraint; and a stray pass ends only while
// it is in flight under the execution it was read with.
func TestANewPassOverOneInFlightIsRefusedByName(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, loop := loopAtPassOne(t)
	pass2 := HandoffReviewPass{TaskID: "widget-card", Pass: 2, State: "reviewing", ExecutionID: "ex-2", StartedAt: "2024-01-02T00:00:00Z"}
	pinned := []HandoffReviewPR{{TaskID: "widget-card", Pass: 2, Repo: "acme/widget", Number: 7, Branch: "b", HeadSHA: "bbb"}}
	next := loop
	next.Pass, next.Phase = 2, "reviewing"
	if err := s.StartHandoffReviewPass(ctx, pass2, pinned, next, 5); err != nil {
		t.Fatal(err)
	}

	pass3 := pass2
	pass3.Pass, pass3.ExecutionID = 3, "ex-3"
	next.Pass = 3
	err := s.StartHandoffReviewPass(ctx, pass3, pinned, next, 5)
	var inFlight *ReviewPassInFlightError
	if !errors.As(err, &inFlight) || !errors.Is(err, ErrReviewPassInFlight) || inFlight.Pass != 2 || inFlight.State != "reviewing" || inFlight.ExecutionID != "ex-2" {
		t.Fatalf("starting pass 3 over pass 2: %v", err)
	}

	if ended, err := s.EndStrayHandoffReviewPass(ctx, "widget-card", 2, "ex-other", "gone", "2024-01-03T00:00:00Z"); err != nil || ended {
		t.Fatalf("ended under another execution: %v, %v", ended, err)
	}
	if ended, err := s.EndStrayHandoffReviewPass(ctx, "widget-card", 2, "ex-2", "gone", "2024-01-03T00:00:00Z"); err != nil || !ended {
		t.Fatalf("ended: %v, %v", ended, err)
	}
	if got, _ := s.GetHandoffReviewPass(ctx, "widget-card", 2); got.State != "unable" || got.Reason != "gone" || got.EndedAt == "" {
		t.Fatalf("pass 2 = %+v", got)
	}
	if ended, _ := s.EndStrayHandoffReviewPass(ctx, "widget-card", 2, "ex-2", "again", "2024-01-04T00:00:00Z"); ended {
		t.Fatal("an ended pass ended again")
	}
	if err := s.StartHandoffReviewPass(ctx, pass3, pinned, next, 5); err != nil {
		t.Fatalf("starting pass 3 after: %v", err)
	}
}
