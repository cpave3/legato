package service

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// The card a new loop's reviewer and briefer run on (LEG-774): the work's
// own card when they can start there, else the run's own task.
func TestANewLoopsReviewerRunsOnTheWorksCardWhenItCanStartThere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := storetest.New(t)
	for _, id := range []string{"run", "author", "linked", "away", "busy", "busy-run"} {
		if err := db.CreateTask(ctx, store.Task{ID: id, Title: id, Status: "Doing"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.InsertAwayTask(ctx, store.AwayTask{HandoffID: "ho-1", TaskID: "away", WorkerInstanceID: "srv-1", WorkerTaskID: "w-1",
		State: store.AwayAway, Purpose: HandoffMakeChange, Kind: "local", CreatedAt: "2026-11-12T00:00:00Z", UpdatedAt: "2026-11-12T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.OpenReviewLoop(ctx, store.ReviewLoopOpen{Loop: store.ReviewLoop{OwnerKind: store.ReviewLoopOwnerRun, RunID: "wr-busy", StepPath: "review",
		HostTask: "busy-run", SlotTask: "busy", Repo: "o/r"}}); err != nil {
		t.Fatal(err)
	}
	caller := NewReviewRunCaller(NewReviewPassService(db, ReviewPassOptions{}), ReviewRunOptions{})
	for _, tc := range []struct{ name, author, linked, want string }{
		{"the agent author's card", "author", "linked", "author"},
		{"the card the pull request is linked to", "", "linked", "linked"},
		{"no card", "", "", "run"},
		{"a card away on a worker, where no agent starts", "away", "", "run"},
		{"a card whose slots another open loop uses", "busy", "", "run"},
		{"a card that is gone", "gone", "", "run"},
	} {
		if got := caller.reviewerCard(ctx, "run", tc.author, tc.linked); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
