package handofftest

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// LEG-1040: a pass left in flight after its reviewer ended, while its loop
// moved on, held the loop's one in-flight row, and every later pass failed
// on idx_review_loop_passes_in_flight.

// strayPass leaves pass 1 reviewing while its loop is in phase, its
// reviewer stopped unless keep is set, as the loop of AG-11271 was.
func strayPass(t *testing.T, r reviewed, phase string, keep bool) store.HandoffReviewPass {
	t.Helper()
	ctx := context.Background()
	r.finish(t)
	loop := r.loop(t)
	if loop.Phase != service.ReviewPhaseReviewing || loop.Pass != 1 {
		t.Fatalf("before: %+v", loop)
	}
	if !keep {
		if err := r.worker.Agents.(service.SlotAgents).KillAgentInSlot(ctx, r.card, service.SlotReviewer); err != nil {
			t.Fatal(err)
		}
	}
	loop.Phase, loop.Reason = phase, ""
	if phase == service.ReviewPhaseStuck {
		loop.Reason = "held for the test"
	}
	if err := r.worker.Store.SaveHandoffReview(ctx, loop); err != nil {
		t.Fatal(err)
	}
	return r.pass(t, 1)
}

func (r reviewed) pass(t *testing.T, n int) store.HandoffReviewPass {
	t.Helper()
	pass, err := r.worker.Store.GetHandoffReviewPass(context.Background(), r.card, n)
	if err != nil {
		t.Fatalf("pass %d: %v", n, err)
	}
	return *pass
}

// A reviewer that ended while its loop was not watching it (the loop is not
// reviewing) ends its pass unable, with why, so the pass holds no slot and
// no later pass is refused.
func TestAPassWhoseReviewerEndedWhileTheLoopMovedOnEndsUnable(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	strayPass(t, r, service.ReviewPhaseStuck, false)

	r.tick()

	pass := r.pass(t, 1)
	if pass.State != service.ReviewPassUnable || pass.EndedAt == "" || !strings.Contains(pass.Reason, "reviewer") {
		t.Fatalf("pass 1 = %+v", pass)
	}
	if loop := r.loop(t); loop.Phase != service.ReviewPhaseStuck || loop.Reason != "held for the test" {
		t.Fatalf("the loop's own phase changed: %+v", loop)
	}
	if n, err := r.worker.Store.ReviewPassesInFlight(context.Background()); err != nil || n != 0 {
		t.Fatalf("in flight: %d, %v", n, err)
	}
}

// A loop that wants its next pass while an earlier one is in flight with
// no reviewer running (its execution gone) ends that pass and starts the
// next, on the tick as on the nudge.
func TestTheNextPassStartsOverAPassWhoseReviewerIsGone(t *testing.T) {
	t.Parallel()
	for _, nudge := range []bool{false, true} {
		name := "tick"
		if nudge {
			name = "nudge"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			r := newReviewed(t, ReviewPassOptions{})
			pass := strayPass(t, r, service.ReviewPhaseReady, false)
			pass.ExecutionID = "ex-gone"
			if err := r.worker.Store.UpdateHandoffReviewPass(ctx, pass); err != nil {
				t.Fatal(err)
			}
			if nudge {
				if err := r.worker.Reviews.StartDuePass(ctx, r.loop(t).LoopID); err != nil {
					t.Fatalf("Start the pass: %v", err)
				}
				r.worker.Settle()
			} else {
				r.tick()
			}
			if old := r.pass(t, 1); old.State != service.ReviewPassUnable || old.EndedAt == "" || old.Reason == "" {
				t.Fatalf("pass 1 = %+v", old)
			}
			if loop := r.loop(t); loop.Phase != service.ReviewPhaseReviewing || loop.Pass != 2 {
				t.Fatalf("loop %+v", loop)
			}
			if next := r.pass(t, 2); next.State != service.ReviewPassReviewing || next.ExecutionID != r.reviewer(t).ExecutionID {
				t.Fatalf("pass 2 = %+v", next)
			}
		})
	}
}

// A pass whose reviewer still runs is never ended by the self-heal: the
// next pass waits for it, and says so rather than failing on the index.
func TestAPassWhoseReviewerRunsIsNeverEnded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := newReviewed(t, ReviewPassOptions{})
	strayPass(t, r, service.ReviewPhaseReady, true)
	reviewer := r.reviewer(t)

	err := r.worker.Reviews.StartDuePass(ctx, r.loop(t).LoopID)
	r.worker.Settle()
	r.tick()

	if pass := r.pass(t, 1); pass.State != service.ReviewPassReviewing || pass.EndedAt != "" {
		t.Fatalf("pass 1 = %+v", pass)
	}
	if r.reviewer(t).ExecutionID != reviewer.ExecutionID {
		t.Fatal("the running reviewer was replaced")
	}
	// The loop reviews pass 1 again, under watchReviewer's timeout.
	if loop := r.loop(t); loop.Pass != 1 || loop.Phase != service.ReviewPhaseReviewing {
		t.Fatalf("loop %+v", loop)
	}
	if err == nil || strings.Contains(err.Error(), "UNIQUE") || !strings.Contains(err.Error(), "reviewer") {
		t.Fatalf("Start the pass: %v", err)
	}
}

// A submitted pass the loop left behind is posted, not refused over: the
// loop goes back to posting it, and the posting retry takes it from there.
func TestASubmittedPassTheLoopLeftIsPostedFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := newReviewed(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.FailPosts(1, false)
	r.finish(t)
	if _, err := r.submit(t, service.ReviewSubmission{Summary: "Solid fix."}); err != nil {
		t.Fatal(err)
	}
	if pass := r.pass(t, 1); pass.State != service.ReviewPassSubmitted {
		t.Fatalf("pass 1 = %+v", pass)
	}
	loop := r.loop(t)
	loop.Phase = service.ReviewPhaseReady
	if err := r.worker.Store.SaveHandoffReview(ctx, loop); err != nil {
		t.Fatal(err)
	}

	r.tick()
	r.tick()

	if pass := r.pass(t, 1); pass.State != service.ReviewPassPosted {
		t.Fatalf("pass 1 = %+v", pass)
	}
	if loop := r.loop(t); loop.Pass != 1 || loop.Phase != service.ReviewPhaseClean {
		t.Fatalf("loop %+v", loop)
	}
}
