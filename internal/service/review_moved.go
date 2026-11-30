package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// A push between a loop's approval and its ready step (LEG-729): the
// approval no longer stands at GitHub's heads, so the loop goes back to
// review for one more pass, and its brief and gate after that, as
// configured. Two places find it: github.pr.ready with on_moved review,
// and, while the human gate waits, the watch read (review_watch.go).
//
// Until the steward watches, this is the review's own moved-head rule, as
// Confirm's moved: it counts no re-entry. Once it watches, the re-entry is
// the steward's (watching).

// ReviewReadyMoved is github.pr.ready's state, and the human gate's, when
// the loop goes back to review because the pull requests moved on.
const ReviewReadyMoved = "moved"

// errReviewHeadMoved is a ready step refused because a head on GitHub is
// not the one approved, or the loop went back to review since.
var errReviewHeadMoved = errors.New("a head moved since the approval")

// movedOn refuses a ready step (not_approved_at_heads) because the pull
// requests moved on from what the review approved.
func movedOn(format string, args ...any) error {
	return &WorkflowStepError{Code: ReviewRefusalNotApprovedAtHeads, Err: errReviewHeadMoved,
		Message: ReviewRefusalNotApprovedAtHeads + ": " + fmt.Sprintf(format, args...)}
}

// reviewsMoved says whether a ready step sends a loop whose heads moved
// back to review (on_moved: review).
func reviewsMoved(step ResolvedWorkflowStep) bool {
	mode, _ := step.With["on_moved"].(string)
	return mode == workflowengine.ReadyOnMovedReview
}

// passUnread says whether a loop went on to a pass the run's steps have not
// read: one that started while a step of it was paused, say.
func (c *ReviewRunCaller) passUnread(ctx context.Context, runID string, rec *store.ReviewLoop) bool {
	consumed := c.consumedPass(ctx, runID, rec.ID)
	return consumed > 0 && rec.Pass > consumed
}

// readyOrMoved marks a ready step's stack ready. With on_moved review, a
// stack that moved on since the approval sends the loop back to review
// instead of failing the step; every other refusal fails it.
func (c *ReviewRunCaller) readyOrMoved(ctx context.Context, step ResolvedWorkflowStep, rec *store.ReviewLoop) (map[string]any, error) {
	review := reviewsMoved(step) && rec.State == store.ReviewLoopOpenState
	if review && c.passUnread(ctx, step.RunID, rec) {
		return c.readyMoved(ctx, rec)
	}
	outputs, err := c.markStackReady(ctx, rec)
	if review && errors.Is(err, errReviewHeadMoved) {
		return c.readyMoved(ctx, rec)
	}
	return outputs, err
}

// readyMoved is the ready step's outputs when its stack moved on since the
// approval: the loop goes back to review first.
func (c *ReviewRunCaller) readyMoved(ctx context.Context, rec *store.ReviewLoop) (map[string]any, error) {
	if err := c.engine.backToReview(ctx, rec.ID); err != nil {
		return nil, err
	}
	return map[string]any{"ready": false, "flipped": []int{}, "state": ReviewReadyMoved, "loop_id": rec.ID}, nil
}

// backToReview sends an approved loop whose head moved back to review: the
// tick starts the pass. A loop no longer approved is on its way already; a
// steward's watch is made due, and re-enters review itself.
func (s *ReviewPassService) backToReview(ctx context.Context, loopID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, err := s.openLoopByID(ctx, loopID)
	if err != nil {
		return err
	}
	if stewarding(rec) {
		s.forgetWatch(rec.ID)
		return nil
	}
	loop, err := s.db.GetHandoffReview(ctx, rec.HostTask)
	if err != nil || loop == nil || loop.LoopID != rec.ID || !confirmed(loop) {
		return err
	}
	return s.reviewAgain(ctx, rec)
}

// reviewAgain makes an approved loop due for a pass, unless the operator or
// its author moved it on meanwhile (a flagged brief item, another process).
func (s *ReviewPassService) reviewAgain(ctx context.Context, rec *store.ReviewLoop) error {
	if _, err := s.db.UpdateHostedReviewLoop(ctx, rec.HostTask, func(t *store.ReviewLoopTx) error {
		if t.Loop.ID == rec.ID && t.Loop.Phase == ReviewPhaseClean {
			t.Loop.Phase, t.Loop.Reason = ReviewPhaseReady, ""
		}
		return nil
	}); err != nil {
		return err
	}
	s.changed(rec.HostTask)
	return nil
}
