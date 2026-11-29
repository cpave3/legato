package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// What the operator does with a brief's items beyond acknowledging them
// (review brief 3/3): Ask sends a question to the author through the
// review tour's Q&A; Flag sends the item back to the review loop as a
// blocking finding, so the author fixes it, a pass reviews the fix, the
// loop confirms it, and a brief of what changed follows.

// ErrBriefLoopEnded refuses a flag on a brief whose review loop has ended:
// there is no loop to send it back to.
var ErrBriefLoopEnded = fmt.Errorf("%w: the review loop has ended; request a follow-up plan instead", ErrBriefOutcome)

// briefLoopItemID is the review loop item a flagged brief item makes.
func briefLoopItemID(itemID string) string { return "brief-" + itemID }

// flag sends a brief item back to its review loop: a blocking item (kind
// brief) of the loop's current pass, which the author must answer; the
// loop no longer approved, waiting for its author again, and the round
// delivered anew, so the engine tells the author on its next tick. Only an
// open loop of the brief's newest revision with an agent author takes it.
// It writes only the database, so any Legato on the data folder can flag.
func (b *BriefOutcomes) flag(ctx context.Context, brief *store.ReviewBrief, item store.ReviewBriefItem, note string) error {
	rec, err := b.db.GetReviewLoop(ctx, brief.LoopID)
	if err != nil {
		return err
	}
	if rec.State != store.ReviewLoopOpenState {
		return ErrBriefLoopEnded
	}
	if !rec.AgentAuthor {
		return fmt.Errorf("%w: the loop's author is a person, whom Legato does not send items; request a follow-up plan instead", ErrBriefOutcome)
	}
	if newest, err := b.db.LatestReviewBrief(ctx, rec.ID); err == nil && newest.ID != brief.ID {
		return fmt.Errorf("%w: brief %s replaced this one; flag its items there", ErrBriefOutcome, newest.ID)
	}
	view := briefItemView(item)
	var body strings.Builder
	fmt.Fprintf(&body, "The operator flagged this item of the review brief (%s): change it.\n\n", BriefKindLabel(view.Kind))
	fmt.Fprintf(&body, "**Why a person looked:** %s\n\n**How it is checked:** %s\n", view.WhyHuman, view.Check)
	if note != "" {
		fmt.Fprintf(&body, "\n**What the operator wants:** %s\n", note)
	}
	loopItem := store.ReviewLoopItem{LoopID: rec.ID, ID: briefLoopItemID(item.ID), Kind: ItemBrief, Pass: rec.Pass, Repo: rec.Repo,
		Title: "Flagged in the review brief: " + view.Title, Body: body.String(), SourceID: item.ID}
	if len(view.Anchors) > 0 {
		a := view.Anchors[0]
		loopItem.PR, loopItem.Path, loopItem.Line = a.PR, a.Path, a.EndLine
	} else if layers, err := b.db.ListReviewLoopPRs(ctx, rec.ID); err == nil && len(layers) > 0 {
		loopItem.PR = layers[len(layers)-1].Number
	}
	if err := b.db.UpsertReviewLoopItem(ctx, loopItem); err != nil {
		return err
	}
	if _, err := b.db.UpdateHostedReviewLoop(ctx, rec.HostTask, func(t *store.ReviewLoopTx) error {
		if t.Loop.ID != rec.ID {
			return errors.New("the task hosts another review loop now")
		}
		t.Loop.Phase, t.Loop.Reason, t.Loop.ConfirmedAt = ReviewPhaseWaitingForAuthor, "", ""
		// The round is told again: the engine delivers it on its tick.
		if t.Loop.DeliveredPass >= t.Loop.Pass {
			t.Loop.DeliveredPass = t.Loop.Pass - 1
		}
		return nil
	}); err != nil {
		return err
	}
	return b.db.SetReviewBriefItemLoopItem(ctx, brief.ID, item.ID, loopItem.ID)
}

// askAboutBriefItem asks the author about a brief item through the review
// tour's Q&A: the question is kept on the tour, beside its first step, with
// the item it is about, and goes to the task's agent with the line a step's
// question gets. An agent that is not running gets it when it starts.
func (r *ReviewService) askAboutBriefItem(ctx context.Context, brief *store.ReviewBrief, item store.ReviewBriefItem, question string) error {
	if brief.TaskID == "" {
		return fmt.Errorf("%w: the brief is about no task, so there is no review tour to ask through", ErrBriefOutcome)
	}
	tour, err := r.store.GetDefaultReviewTour(ctx, brief.TaskID)
	if err != nil {
		return fmt.Errorf("%w: the task has no review tour to ask through", ErrBriefOutcome)
	}
	steps, err := r.store.ListReviewSteps(ctx, tour.ID)
	if err != nil || len(steps) == 0 {
		return fmt.Errorf("%w: the task's review tour has no step to ask beside", ErrBriefOutcome)
	}
	step := steps[0]
	body := fmt.Sprintf("About the review brief's item %q (%s): %s", item.Title, BriefKindLabel(item.Kind), question)
	line := fmt.Sprintf(
		"[legato review] Question on the review brief's item %q: %s — Reply in Markdown through this safe stdin command:\n\nlegato review answer %s --file - <<'LEGATO_ANSWER'\n<your Markdown answer>\nLEGATO_ANSWER\n\nThe quoted heredoc delimiter prevents shell interpretation. Use fenced code blocks where useful.",
		item.Title, question, step.ID)
	message, err := r.store.InsertReviewMessage(ctx, store.ReviewMessage{
		TaskID: brief.TaskID, TourID: tour.ID, StepID: step.ID, Kind: "question", Author: "user", Body: body, BriefItemID: item.ID,
	}, false)
	if err != nil {
		return err
	}
	_, delivered, err := r.interactions.Enqueue(ctx, "review", tour.ID, "", step.ID, "question", line, brief.TaskID)
	if err != nil {
		return err
	}
	if delivered {
		if err := r.store.MarkReviewMessageDelivered(ctx, message.ID); err != nil {
			return err
		}
	}
	r.publish(tour.ID, step.ID, "question")
	return nil
}
