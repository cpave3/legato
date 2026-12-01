package service

import (
	"context"
	"log"

	"github.com/cpave3/legato/internal/engine/store"
)

// What the author of a run's loop waiting for it is doing, as the loop reads
// it (LEG-543): whether the wait is the operator's or the author agent's.
const (
	// runAuthorPerson: the branch's owner, a person, is the author.
	runAuthorPerson = "person"
	// runAuthorFixing: the agent author is working or in the background.
	runAuthorFixing = "fixing"
	// runAuthorWaiting: the agent author waits on the operator.
	runAuthorWaiting = "waiting"
	// runAuthorStopped: the agent author is idle or failed with findings
	// still unanswered after it was told of them, or it ended.
	runAuthorStopped = "stopped"
	// runAuthorSettled: the agent author is idle with nothing left to
	// answer, or not yet told of the pass: the loop moves on by itself.
	runAuthorSettled = "settled"
	// runAuthorAway: the loop could not tell the author, and waits for it
	// to come back (review_reconcile.go).
	runAuthorAway = "away"
)

// authorState is what the author of a loop waiting for it is doing; "" when
// the loop does not wait for its author.
func (c *ReviewRunCaller) authorState(ctx context.Context, run *reviewRun, loop *store.HandoffReview) string {
	if loop == nil || loop.Phase != ReviewPhaseWaitingForAuthor {
		return ""
	}
	if run.AuthorTask == "" {
		return runAuthorPerson
	}
	if loop.AwaySince != "" {
		return runAuthorAway
	}
	session, err := c.authorSession(ctx, run.AuthorTask)
	if err != nil || session == nil {
		return runAuthorStopped
	}
	switch session.Activity {
	case store.ActivityWorking, store.ActivityBackground:
		return runAuthorFixing
	case store.ActivityWaiting:
		return runAuthorWaiting
	}
	if loop.DeliveredPass < loop.Pass {
		return runAuthorSettled
	}
	items, err := currentItems(ctx, c.engine.db, loop)
	if err != nil {
		return runAuthorSettled
	}
	for _, item := range items {
		if item.Kind != ItemNit && item.Answer == "" {
			return runAuthorStopped
		}
	}
	return runAuthorSettled
}

// authorNeedsYou says the loop's wait for its author is the operator's: a
// person author, an agent author waiting on the operator, or one stopped
// for longer than the quiet time with no turn since, which covers the gap
// between its turns and between a push and the next pass.
func (c *ReviewRunCaller) authorNeedsYou(ctx context.Context, taskID string, run *reviewRun, state string) bool {
	switch state {
	case runAuthorPerson, runAuthorWaiting:
		return true
	case runAuthorStopped:
		stop, ok, err := c.engine.db.ReviewLoopAuthorStop(ctx, taskID)
		if err != nil || !ok || c.engine.opts.Now().Sub(stop.Since) < c.engine.config().QuietTime {
			return false
		}
		mark, err := c.engine.db.TaskActivityMark(ctx, run.AuthorTask)
		return err == nil && mark == stop.Mark
	}
	return false
}

// noteAuthor keeps, on the loop, when a loop's agent author was first seen stopped, and
// starts again when it worked since (a turn between ticks moves its
// activity mark). Once the quiet time has passed it says the run changed,
// so its page and the rail show that it needs the operator. Each tick
// calls it.
func (c *ReviewRunCaller) noteAuthor(ctx context.Context, taskID string, run *reviewRun) {
	loop, err := c.engine.db.GetHandoffReview(ctx, taskID)
	if err != nil {
		return
	}
	stopped := c.authorState(ctx, run, loop) == runAuthorStopped
	var mark int64
	if stopped {
		if mark, err = c.engine.db.TaskActivityMark(ctx, run.AuthorTask); err != nil {
			return
		}
	}
	kept, ok, err := c.engine.db.ReviewLoopAuthorStop(ctx, taskID)
	if err != nil {
		return
	}
	stop, tell := c.nextStop(kept, ok, stopped, mark)
	if err := c.engine.db.SetReviewLoopAuthorStop(ctx, taskID, stop); err != nil {
		log.Printf("review passes: %s: keeping that its author stopped: %v", taskID, err)
		return
	}
	if tell {
		c.Changed(taskID)
	}
}

// nextStop is what is kept of an author that is stopped, or not, at an
// activity mark, and whether the loop says so now.
func (c *ReviewRunCaller) nextStop(kept store.AuthorStop, known, stopped bool, mark int64) (stop store.AuthorStop, tell bool) {
	now := c.engine.opts.Now()
	switch {
	case !stopped:
		return store.AuthorStop{}, false
	case !known || kept.Mark != mark:
		return store.AuthorStop{Since: now, Mark: mark}, false
	}
	tell = !kept.Told && now.Sub(kept.Since) >= c.engine.config().QuietTime
	kept.Told = kept.Told || tell
	return kept, tell
}

// authorReason is why a loop's wait for its author needs the operator.
func authorReason(state string) string {
	switch state {
	case runAuthorPerson:
		return "Review waits on the branch's author"
	case runAuthorWaiting:
		return "Review waits on its author agent, which waits for you"
	}
	return "Review waits on its author agent, which stopped with findings unanswered"
}

// authorSession is an author task's agent session: the agent service's, or,
// in a process that has none (legato review-pass list), its record, which is
// all the agent service reads.
func (c *ReviewRunCaller) authorSession(ctx context.Context, taskID string) (*store.AgentSession, error) {
	if c.engine.opts.Agents == nil {
		return slotSession(ctx, c.engine.db, taskID)
	}
	return c.engine.opts.Agents.GetAgentSession(ctx, taskID)
}
