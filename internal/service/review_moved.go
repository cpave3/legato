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
	// Worked through or not, its brief is past: a flag on it would
	// interrupt the new pass.
	brief, err := c.engine.db.LatestReviewBrief(ctx, rec.ID)
	if err == nil {
		err = c.staleBrief(ctx, brief)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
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

// gateWaits says whether an approved loop's human gate waits for the
// operator: its newest brief is written and not worked through.
func (s *ReviewPassService) gateWaits(ctx context.Context, rec *store.ReviewLoop) bool {
	if rec == nil || !rec.Brief || humanGate(rec) != HumanGateReady || !approvedAtConfirm(rec) {
		return false
	}
	brief, err := s.db.LatestReviewBrief(ctx, rec.ID)
	if err != nil || brief.State != store.ReviewBriefReady {
		return false
	}
	items, err := s.db.ListReviewBriefItems(ctx, brief.ID)
	return err == nil && briefHoldsGate(rec, briefPending(items))
}

// movedWhileGated sends an approved loop back to review when the watch read
// finds a push while its human gate waits, before its steward watches
// (which re-enters review itself). Call with s.mu held.
func (s *ReviewPassService) movedWhileGated(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) (bool, error) {
	if !confirmed(loop) {
		return false, nil
	}
	rec, err := s.db.CurrentReviewLoop(ctx, l.TaskID)
	if err != nil || rec == nil || stewarding(rec) || !s.gateWaits(ctx, rec) {
		return false, nil
	}
	w, ok := s.freshWatch(rec.ID)
	if !ok || !s.movedSinceApproval(ctx, rec, w) {
		return false, nil
	}
	return true, s.reviewAgain(ctx, rec)
}

// movedUnderGate says whether a loop went on from the approval a human gate
// waits after: it went back to review, a steward stopped on a push its
// re-entry budget has no pass for, or a later pass ran.
func (c *ReviewRunCaller) movedUnderGate(ctx context.Context, step ResolvedWorkflowStep, rec *store.ReviewLoop) bool {
	if rec.State != store.ReviewLoopOpenState {
		return false
	}
	loop, err := c.engine.db.GetHandoffReview(ctx, rec.HostTask)
	if err != nil || loop == nil || loop.LoopID != rec.ID {
		return false
	}
	switch loop.Phase {
	case ReviewPhaseReady, ReviewPhaseWaitingForReviewer, ReviewPhaseReviewing:
		return true
	case ReviewPhaseStuck:
		w, ok := c.engine.freshWatch(rec.ID)
		if ok && stewarding(rec) && c.engine.movedSinceApproval(ctx, rec, w) {
			return true
		}
	}
	return c.passUnread(ctx, step.RunID, rec)
}

// gateMoved is the human gate's outputs when its loop moved on; its brief,
// about heads that are no longer the pull requests', is stale.
func (c *ReviewRunCaller) gateMoved(ctx context.Context, rec *store.ReviewLoop, brief *store.ReviewBrief) (map[string]any, error) {
	out := map[string]any{"state": ReviewReadyMoved, "loop_id": rec.ID, "brief_id": ""}
	if brief == nil {
		return out, nil
	}
	out["brief_id"] = brief.ID
	return out, c.staleBrief(ctx, brief)
}

// staleBrief marks a written brief stale.
func (c *ReviewRunCaller) staleBrief(ctx context.Context, brief *store.ReviewBrief) error {
	_, err := c.engine.db.UpdateReviewBrief(ctx, brief.ID, func(b *store.ReviewBrief) error {
		if b.State == store.ReviewBriefReady {
			b.State = store.ReviewBriefStale
		}
		return nil
	})
	return err
}
