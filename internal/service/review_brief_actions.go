package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// What the operator does with a brief's items beyond acknowledging them
// (review brief 3/3): Ask sends a question to the author agent
// (askAboutBriefItem, review_brief_queue.go); Flag sends the item back to the review loop as a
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
