package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// The human gate (review brief 2/3): github.pr.review.wait with mode brief
// waits until the operator has worked through the loop's newest brief:
// every item it still has acknowledged or flagged. An asked item still
// holds it; an unchanged item keeps an acknowledgement from the brief
// before, so a re-entry's brief holds only on what is new or still open.
// A loop that ends (its pull requests closed) releases it.

// ReviewRefusalBriefNotWorked: github.pr.ready on a loop whose human gate
// is ready while its brief is not worked through.
const ReviewRefusalBriefNotWorked = "brief_not_worked"

// briefPending counts a brief's items that still hold its gate: every item
// the brief still has with no acknowledgement or flag. An unchanged item
// keeps only the acknowledgement it had, so a re-entry's brief holds only on
// what is new, changed, or was asked about or flagged and is still there.
func briefPending(items []store.ReviewBriefItem) int {
	n := 0
	for _, item := range items {
		if briefItemPending(item) {
			n++
		}
	}
	return n
}

// briefItemPending says an item still holds its brief's gate.
func briefItemPending(item store.ReviewBriefItem) bool {
	return item.Change != BriefChangeResolved && item.Outcome != BriefAcknowledged && item.Outcome != BriefFlagged
}

// briefHold is the loop's newest brief and how many of its items still hold
// its gate; a brief still being written holds it whole (pending -1). Nil
// when the loop has none.
func (c *ReviewRunCaller) briefHold(ctx context.Context, rec *store.ReviewLoop) (*store.ReviewBrief, int, error) {
	brief, err := c.engine.db.LatestReviewBrief(ctx, rec.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if brief.State != store.ReviewBriefReady {
		return brief, -1, nil
	}
	items, err := c.engine.db.ListReviewBriefItems(ctx, brief.ID)
	if err != nil {
		return nil, 0, err
	}
	return brief, briefPending(items), nil
}

// observeBrief completes the human gate (state approved) once the loop's
// newest brief is worked through, or when the loop has none; it waits
// meanwhile. A loop that went back to review under it (a push) releases it
// as moved, its brief stale (LEG-729).
func (c *ReviewRunCaller) observeBrief(ctx context.Context, step ResolvedWorkflowStep, rec *store.ReviewLoop) (map[string]any, error) {
	if rec.State != store.ReviewLoopOpenState {
		// A loop that ended (its pull requests closed, the operator ended
		// it) holds nothing: the gate says how, as a wait does. One closed
		// approved still waits on its brief.
		if state := endedState(rec); state != "" && state != ReviewOutcomeApproved {
			return map[string]any{"state": state, "loop_id": rec.ID, "brief_id": ""}, nil
		}
	}
	brief, pending, err := c.briefHold(ctx, rec)
	if err != nil {
		return nil, err
	}
	if brief != nil && pending >= 0 {
		// A flagged item sent the loop back to its author: the gate waits
		// for the author's round as a wait does, then gives ready, so the
		// review loop runs another pass, a confirm and a brief of what
		// changed (review brief 3/3).
		if out, flagged, err := c.flaggedRound(ctx, rec, brief); flagged || err != nil {
			return out, err
		}
	}
	if c.movedUnderGate(ctx, step, rec) {
		return c.gateMoved(ctx, rec, brief)
	}
	if pending != 0 {
		return nil, nil
	}
	out := map[string]any{"state": ReviewConfirmApproved, "loop_id": rec.ID, "brief_id": ""}
	if brief != nil {
		out["brief_id"] = brief.ID
	}
	return out, nil
}

// briefNeedTitle is what a brief asks of the operator: "PR #12: 3 things
// need you", or "nothing needs you".
func briefNeedTitle(numbers []int, count int) string {
	subject := "PR"
	switch len(numbers) {
	case 0:
	case 1:
		subject = fmt.Sprintf("PR #%d", numbers[0])
	default:
		subject = fmt.Sprintf("PRs #%d–#%d", numbers[0], numbers[len(numbers)-1])
	}
	switch count {
	case 0:
		return subject + ": nothing needs you"
	case 1:
		return subject + ": 1 thing needs you"
	}
	return fmt.Sprintf("%s: %d things need you", subject, count)
}

// briefStaleTitle is a stale brief's: it asks nothing of the operator.
func briefStaleTitle(numbers []int) string {
	return strings.TrimSuffix(briefNeedTitle(numbers, 0), ": nothing needs you") + ": pushed to since this brief; a new one follows the review"
}

// BriefLink is where the operator reads a brief: the ready tour that
// carries it in the review queue, at the brief, else the loop's own brief
// entry.
func BriefLink(ctx context.Context, db *store.Store, brief *store.ReviewBrief) string {
	if brief == nil {
		return ""
	}
	if tourID, shown := briefShownInTour(ctx, db, brief); shown {
		return "/review/" + tourID + "#brief"
	}
	return "/review/brief/" + brief.LoopID
}

// ReviewBriefGateDetails is where a human gate stands, for the run page and
// its needs-you item.
type ReviewBriefGateDetails struct {
	BriefID string `json:"brief_id,omitempty"`
	Pending int    `json:"pending"`
	Title   string `json:"title"`
	URL     string `json:"url,omitempty"`
}

// briefGate is the human gate of a step's loop: its brief, what holds it,
// and its words.
func (c *ReviewRunCaller) briefGate(ctx context.Context, step ResolvedWorkflowStep) (ReviewBriefGateDetails, bool) {
	rec, err := ownedStepLoop(ctx, c.engine.db, step, true)
	if err != nil {
		return ReviewBriefGateDetails{}, false
	}
	brief, pending, err := c.briefHold(ctx, rec)
	if err != nil || brief == nil {
		return ReviewBriefGateDetails{}, false
	}
	layers, _ := c.engine.db.ListReviewLoopPRs(ctx, rec.ID)
	details := ReviewBriefGateDetails{BriefID: brief.ID, Pending: pending, URL: BriefLink(ctx, c.engine.db, brief)}
	if pending < 0 {
		details.Title = briefNeedTitle(layerNumbers(layers), 0)
		details.Title = strings.TrimSuffix(details.Title, ": nothing needs you") + ": the brief is being written"
	} else {
		details.Title = briefNeedTitle(layerNumbers(layers), pending)
	}
	return details, true
}

// briefNeed is the human gate's needs-you item: how many of the brief's
// items need the operator, while any does.
func (c *ReviewRunCaller) briefNeed(ctx context.Context, step ResolvedWorkflowStep) WorkflowStepNeed {
	details, ok := c.briefGate(ctx, step)
	if !ok || details.Pending <= 0 {
		return WorkflowStepNeed{}
	}
	reason := details.Title + ". Acknowledge or flag each item of the review brief"
	if details.URL != "" {
		reason += " (" + details.URL + ")"
	}
	return WorkflowStepNeed{Reason: reason, Signal: AttentionSignalWorkflowReviewBrief}
}

// briefNotWorked refuses github.pr.ready on a loop whose human gate is
// ready while its newest brief holds it.
func (c *ReviewRunCaller) briefNotWorked(ctx context.Context, rec *store.ReviewLoop) error {
	if !rec.Brief || humanGate(rec) != HumanGateReady {
		return nil
	}
	brief, pending, err := c.briefHold(ctx, rec)
	if err != nil || brief == nil || pending == 0 {
		return err
	}
	if pending < 0 {
		return reviewRefused(ReviewRefusalBriefNotWorked, "review loop %s's brief %s is still being written: the stack is marked ready once you work through it", rec.ID, brief.ID)
	}
	return reviewRefused(ReviewRefusalBriefNotWorked, "review loop %s's brief %s has %d %s to acknowledge or flag before the stack is marked ready", rec.ID, brief.ID, pending, plural(pending, "item", "items"))
}

// BriefPending is how many items of a loop's newest brief still hold its
// human gate: -1 while it is written, 0 when it is worked through or the
// loop has none.
func (c *ReviewRunCaller) BriefPending(ctx context.Context, rec *store.ReviewLoop) (int, error) {
	_, pending, err := c.briefHold(ctx, rec)
	return pending, err
}

// flaggedRound is the human gate of a brief with a flagged item while the
// loop is not approved again: true, and the gate's outputs once the
// author's round ends (state ready, closed or stuck), nil before.
func (c *ReviewRunCaller) flaggedRound(ctx context.Context, rec *store.ReviewLoop, brief *store.ReviewBrief) (map[string]any, bool, error) {
	items, err := c.engine.db.ListReviewBriefItems(ctx, brief.ID)
	if err != nil {
		return nil, false, err
	}
	flagged := false
	for _, item := range items {
		flagged = flagged || (item.Outcome == BriefFlagged && item.LoopItemID != "" && item.Change != BriefChangeResolved)
	}
	if !flagged {
		return nil, false, nil
	}
	if loop, err := c.engine.db.GetHandoffReview(ctx, rec.HostTask); err != nil || loop == nil || confirmed(loop) {
		return nil, false, err
	}
	if rec.State != store.ReviewLoopOpenState {
		if state := endedState(rec); state != "" {
			return map[string]any{"state": state, "loop_id": rec.ID, "brief_id": brief.ID}, true, nil
		}
		return nil, true, nil
	}
	result, err := c.engine.Wait(ctx, rec.ID)
	if err != nil {
		return nil, true, err
	}
	switch result.State {
	case ReviewWaitReady, ReviewWaitClosed, ReviewWaitStuck:
		return map[string]any{"state": result.State, "loop_id": rec.ID, "brief_id": brief.ID}, true, nil
	}
	return nil, true, nil
}
