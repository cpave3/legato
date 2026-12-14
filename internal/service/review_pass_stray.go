package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/cpave3/legato/internal/engine/store"
)

// LEG-1040: a pass in flight (reviewing, submitted, posting) whose loop
// moved on without it holds the loop's one in-flight row
// (idx_review_loop_passes_in_flight) and one of the reviewer slots. The
// engine watches only the current pass of a reviewing loop (watchReviewer),
// so nothing else ends such a pass. These are the passes it settles.

// errPassInFlight is a pass that cannot start yet: an earlier one of its
// loop is still in flight and goes on (its reviewer still runs, or it was
// submitted and is posted first).
type errPassInFlight struct {
	pass int
	why  string
}

func (e *errPassInFlight) Error() string {
	return fmt.Sprintf("pass %d is still in flight: %s; the next pass starts after it", e.pass, e.why)
}

// settleStrayPasses ends a loop's in-flight passes whose reviewer is gone
// and that the engine does not watch, as unable with why (on every tick,
// and so on the first after a restart for reviewers that ended while
// Legato was down). A reviewing loop's current pass is left to
// watchReviewer, which runs it once more if its reviewer died. A pass whose
// reviewer still runs is never ended, and a submitted pass is left for its
// post: it returns the earliest such pass.
func (s *ReviewPassService) settleStrayPasses(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) (*store.HandoffReviewPass, error) {
	passes, err := s.db.ListHandoffReviewPasses(ctx, l.TaskID)
	if err != nil {
		return nil, err
	}
	var held *store.HandoffReviewPass
	for i := range passes {
		pass := passes[i]
		if !strayCandidate(loop, pass) {
			continue
		}
		if pass.State != ReviewPassReviewing || s.reviewerRuns(ctx, l, pass) {
			held = cmp.Or(held, &pass)
			continue
		}
		if err := s.endStray(ctx, l, loop, pass); err != nil {
			return nil, err
		}
	}
	return held, nil
}

// strayCandidate says whether pass is in flight (reviewing, submitted,
// posting) and not the current pass of a reviewing loop, which the engine
// watches.
func strayCandidate(loop *store.HandoffReview, pass store.HandoffReviewPass) bool {
	switch pass.State {
	case ReviewPassReviewing, ReviewPassSubmitted, store.ReviewLoopPassPosting:
		return loop.Phase != ReviewPhaseReviewing || pass.Pass != loop.Pass
	}
	return false
}

// endStray ends a stray pass whose reviewer is gone, unable.
func (s *ReviewPassService) endStray(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass store.HandoffReviewPass) error {
	reason := fmt.Sprintf("the reviewer of pass %d ended without submitting while the loop was %s", pass.Pass, words(loop.Phase))
	ended, err := s.db.EndStrayHandoffReviewPass(ctx, l.TaskID, pass.Pass, pass.ExecutionID, reason, s.now())
	if ended {
		log.Printf("review passes: %s: pass %d was in flight with no reviewer (execution %q); ended it unable", l.TaskID, pass.Pass, pass.ExecutionID)
		s.changed(l.TaskID)
	}
	return err
}

// clearForPass makes room for a loop's next pass (ready calls it before
// taking a slot): stray passes end, and a pass still in flight is
// errPassInFlight. When that pass is the loop's current one, the loop goes
// back to reviewing it, so its reviewer's submission or its post goes on
// under watchReviewer, with its timeout and its retries.
func (s *ReviewPassService) clearForPass(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) error {
	held, err := s.settleStrayPasses(ctx, l, loop)
	if err != nil || held == nil {
		return err
	}
	why := "it was submitted and is posted first"
	if held.State == ReviewPassReviewing {
		why = "its reviewer still runs"
	}
	if held.Pass == loop.Pass {
		s.setWaiting(l.TaskID, "")
		loop.Phase, loop.Reason, loop.QueuedAt = ReviewPhaseReviewing, "", ""
		if err := s.saveChanged(ctx, loop); err != nil {
			return err
		}
	}
	return &errPassInFlight{pass: held.Pass, why: why}
}

// reviewerRuns says whether pass's reviewer still runs: the loop's
// reviewer slot has a running agent, and it is the pass's execution (or the
// pass names none yet).
func (s *ReviewPassService) reviewerRuns(ctx context.Context, l ReviewLoop, pass store.HandoffReviewPass) bool {
	if running, parts := s.partsRunning(ctx, l, pass); parts {
		return running // a pass of review parts runs while any part's reviewer does (LEG-1098)
	}
	session, err := s.opts.Agents.GetAgentSessionInSlot(ctx, s.reviewerTask(ctx, l.TaskID), SlotReviewer)
	if err != nil || session == nil {
		return false
	}
	return pass.ExecutionID == "" || session.ExecutionID == pass.ExecutionID
}

// startRefused is why a pass that ready meant to start did not, kept as the
// loop's reason so its pass_unstarted stall (and so Attention) names it.
// A slot taken meanwhile or a pass in flight is not a refusal: the loop
// waits for those.
func (s *ReviewPassService) startRefused(ctx context.Context, loop *store.HandoffReview, pass int, err error) error {
	// A pass another process put in flight since clearForPass: the next
	// pass waits for it.
	var held *store.ReviewPassInFlightError
	if errors.As(err, &held) {
		return &errPassInFlight{pass: held.Pass, why: "it is " + held.State}
	}
	if err == nil || loop.Phase != ReviewPhaseReady {
		return err
	}
	reason := fmt.Sprintf("Legato could not start pass %d: %v", pass, err)
	if loop.Reason != reason {
		loop.Reason = reason
		if saveErr := s.saveChanged(ctx, loop); saveErr != nil {
			return errors.Join(err, saveErr)
		}
	}
	return err
}
