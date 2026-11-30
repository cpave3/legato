package handofftest

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// LEG-741: what a nudge does about a review loop.

// A loop's author is told at once, and the loop's own count of what it was
// told stays.
func TestANudgeTellsALoopsAuthor(t *testing.T) {
	t.Parallel()
	r, view := nativeAuthored(t)
	bridge := newNativeBridge(t)
	r.bind(t, bridge)
	r.oneFinding(t, view)
	before := r.loopPhase(t, view.Run.TaskID)
	if err := r.worker.Reviews.NudgeAuthor(context.Background(), r.record(t, view).ID, service.WorkNudgeTag+" go on"); err != nil {
		t.Fatal(err)
	}
	if bridge.heard(service.WorkNudgeTag+" go on") != 1 {
		t.Fatalf("told %v", bridge.told)
	}
	if after := r.loopPhase(t, view.Run.TaskID); after.Phase != before.Phase || after.DeliveredPass != before.DeliveredPass {
		t.Fatalf("%+v, then %+v", before, after)
	}
}

// A pass that is under way is not started again.
func TestAPassUnderWayIsNotStartedAgain(t *testing.T) {
	t.Parallel()
	r, view := nativeAuthored(t)
	if err := r.worker.Reviews.StartDuePass(context.Background(), r.record(t, view).ID); err == nil {
		t.Fatal("started a pass while one reviews")
	}
}

// When a loop's author stopped is kept on the loop, so an engine that starts
// again goes on counting.
func TestWhenAnAuthorStoppedOutlivesTheEngine(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	view, _ := agentPassOne(t, r)
	r.authorActivity(t, store.ActivityWorking)
	r.authorActivity(t, "idle")
	r.tick()
	first, ok, err := r.worker.Store.ReviewLoopAuthorStop(context.Background(), view.Run.TaskID)
	if err != nil || !ok {
		t.Fatalf("stopped: %v, %v", ok, err)
	}
	r.worker.Clock.Advance(time.Minute)
	r.tick()
	if again, ok, err := r.worker.Store.ReviewLoopAuthorStop(context.Background(), view.Run.TaskID); err != nil || !ok || !again.Since.Equal(first.Since) {
		t.Fatalf("stopped at %s, then %s (%v, %v)", first.Since, again.Since, ok, err)
	}
}
