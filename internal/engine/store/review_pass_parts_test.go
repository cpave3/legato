package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func twoParts() []ReviewPassPart {
	return []ReviewPassPart{
		{Part: 1, Slot: "reviewer-1", Group: `{"name":"a","prs":[7]}`, State: "reviewing", ExecutionID: "ex-a", StartedAt: "t1", Prompt: "brief a"},
		{Part: 2, Slot: "reviewer-2", Group: `{"name":"b","prs":[7]}`, State: "reviewing", ExecutionID: "ex-b", StartedAt: "t1", Prompt: "brief b"},
	}
}

func TestReviewPassPartsAreRecordedReadAndUpdatedOneByOne(t *testing.T) {
	t.Parallel()
	s := reviewedRun(t)
	ctx := context.Background()
	if err := s.SetReviewPassParts(ctx, "run-task", 1, twoParts()); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReviewPassParts(ctx, "run-task", 1)
	if err != nil || !reflect.DeepEqual(got, twoParts()) {
		t.Fatalf("got %+v, %v", got, err)
	}
	second := got[1]
	second.State, second.Submission, second.Deaths = "submitted", `{"summary":"b"}`, 1
	if err := s.UpdateReviewPassPart(ctx, "run-task", 1, second); err != nil {
		t.Fatal(err)
	}
	got, _ = s.ReviewPassParts(ctx, "run-task", 1)
	if !reflect.DeepEqual(got, []ReviewPassPart{twoParts()[0], second}) {
		t.Fatalf("after the update: %+v", got)
	}
	if err := s.UpdateReviewPassPart(ctx, "run-task", 1, ReviewPassPart{Part: 3}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("updating a part the pass lacks: %v; want ErrNotFound", err)
	}
	if err := s.SetReviewPassParts(ctx, "run-task", 2, twoParts()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("recording parts of an unknown pass: %v; want ErrNotFound", err)
	}
}

func TestAPartsReviewerIsFoundByItsExecution(t *testing.T) {
	t.Parallel()
	s := reviewedRun(t)
	ctx := context.Background()
	if err := s.SetReviewPassParts(ctx, "run-task", 1, twoParts()); err != nil {
		t.Fatal(err)
	}
	host, err := s.ReviewLoopHostOfReviewer(ctx, "run-task", "ex-b")
	if err != nil || host != "run-task" {
		t.Fatalf("host = %q, %v", host, err)
	}
}

func TestAPassPinnedAgainLosesItsDiscardedParts(t *testing.T) {
	t.Parallel()
	s := reviewedRun(t)
	ctx := context.Background()
	if err := s.SetReviewPassParts(ctx, "run-task", 1, twoParts()); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateHandoffReviewPass(ctx, HandoffReviewPass{TaskID: "run-task", Pass: 1, State: "discarded"}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertHandoffReviewPass(ctx, HandoffReviewPass{TaskID: "run-task", Pass: 1, State: "reviewing"}, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ReviewPassParts(ctx, "run-task", 1); err != nil || len(got) != 0 {
		t.Fatalf("the re-pinned pass has %v, %v; want none", got, err)
	}
}

// A closed loop's part reviewers are swept as its one reviewer is, each in
// its own slot.
func TestAClosedLoopsPartReviewersAreAmongItsReviewers(t *testing.T) {
	t.Parallel()
	s := reviewedRun(t)
	ctx := context.Background()
	if err := s.SetReviewPassParts(ctx, "run-task", 1, twoParts()); err != nil {
		t.Fatal(err)
	}
	loop, err := s.CurrentReviewLoop(ctx, "run-task")
	if err != nil || loop == nil {
		t.Fatalf("loop %v, %v", loop, err)
	}
	if _, _, err := s.CloseReviewLoop(ctx, loop.ID, "cancelled", "2026-11-25T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	got, err := s.ClosedLoopReviewers(ctx, "2026-11-24T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	want := []ClosedLoopReviewer{
		{LoopID: loop.ID, SlotTask: "run-task", Slot: "reviewer-1", ExecutionID: "ex-a"},
		{LoopID: loop.ID, SlotTask: "run-task", Slot: "reviewer-2", ExecutionID: "ex-b"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
