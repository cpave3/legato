package service

import (
	"context"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// The run page's review loop (spec LEG-559 stories 11–13, 20, 23; LEG-594):
// what ReviewRunDetails says beyond the phase and the reviews, read from
// the loop record, so a process without the review engine shows it too.

// recordDetails adds the loop record's part to a run's loop details: its
// ID, outcome, reviewer, findings and layers; the steward while it
// watches; that legato-reviews' approval still stands while it is held or
// stuck; the actions its waiting step takes; and whether its author agent
// was left running.
func (c *ReviewRunCaller) recordDetails(ctx context.Context, d *ReviewRunDetails, taskID string, loop *store.HandoffReview) {
	db := c.engine.db
	rec, err := db.CurrentReviewLoop(ctx, taskID)
	if err != nil || rec == nil || (loop.LoopID != "" && loop.LoopID != rec.ID) {
		return
	}
	d.LoopID = rec.ID
	if rec.State != store.ReviewLoopOpenState {
		d.Outcome = rec.Outcome
	}
	d.Reviewer, d.ReviewerModel = rec.Reviewer, rec.ReviewerModel
	if rec.ReviewerTier != "" {
		d.Reviewer += ":" + rec.ReviewerTier
	}
	d.Preset, d.PresetDigest = loopPreset(rec)
	d.Passes = shippingPasses(ctx, db, rec.ID)
	d.ShadowReviews = shadowReviewsOf(ctx, db, rec.ID)
	if findings, err := db.ListReviewLoopFindings(ctx, rec.ID); err == nil {
		counts := countFindings(findings)
		d.Findings = &counts
	}
	layers, _ := db.ListReviewLoopPRs(ctx, rec.ID)
	statuses := layerStatusViews(ctx, db, rec.Repo, layers)
	for _, layer := range layers {
		d.Layers = append(d.Layers, runLayer(rec.Repo, layer, statuses[layer.Number]))
	}
	run, _ := c.run(ctx, taskID)
	if stewarding(rec) {
		d.Steward = &ReviewStewardView{Held: rec.Held, LastWake: rec.LastWake, LastWakeAt: rec.LastWakeAt,
			Reentries: rec.Reentries, MaxReentries: rec.MaxReentries, IdleDeadline: rec.IdleDeadline}
		switch {
		case loop.Phase == ReviewPhaseStuck:
		case rec.Held:
			d.Summary = "Held"
		case confirmed(loop):
			d.Summary = "Stewarding"
		}
		if (rec.Held || loop.Phase == ReviewPhaseStuck) && approvalStands(loop) {
			// As the Attention items say it: a layer a person dismissed or
			// closed is left out (approvalStandsText).
			d.ApprovalStands = c.engine.approvalStandsText(ctx, rec)
		}
	}
	c.reconcileDetails(ctx, d, rec, loop)
	d.Actions = loopActions(rec, loop, run)
	if run != nil && !run.handoff && run.AuthorTask != "" {
		d.AuthorTask = run.AuthorTask
		d.AuthorLeftRunning = c.authorLeftRunning(ctx, rec, run.AuthorTask)
	}
}

// reconcileDetails adds what the reconciler says of a loop: that it waits
// for its author to come back, and what it did about it.
func (c *ReviewRunCaller) reconcileDetails(ctx context.Context, d *ReviewRunDetails, rec *store.ReviewLoop, loop *store.HandoffReview) {
	if fixes, err := c.engine.db.ListReviewLoopFixes(ctx, rec.ID, reviewFixesShown); err == nil {
		d.Fixes = fixes
	}
	if loop.AwaySince == "" || rec.State != store.ReviewLoopOpenState || rec.Held {
		return
	}
	d.AuthorAway = &ReviewAuthorAway{Since: loop.AwaySince, Why: loop.AwayWhy}
	if !strings.HasPrefix(d.Summary, authorAwaySummary) {
		// Reviewing or stewarding otherwise, as its phase has it.
		d.Summary = authorAwaySummary
	}
}

// loopActions are the operator's actions a loop's waiting step takes now, as
// the state engine has them (WorkLoopFact.takes).
func loopActions(rec *store.ReviewLoop, loop *store.HandoffReview, run *reviewRun) []string {
	if rec.State != store.ReviewLoopOpenState || run == nil {
		return nil
	}
	fact := WorkLoopFact{Phase: loop.Phase, Stewarding: stewarding(rec), Held: rec.Held, Approved: confirmed(loop), ApprovalStands: approvalStands(loop), AuthorTask: run.AuthorTask}
	if run.handoff {
		fact.HandoffID = rec.HandoffID
	}
	return fact.takes()
}

// authorLeftRunning says a loop's author agent still runs after the loop
// was ended stuck, ended, or cancelled, or its run failed: the parent's
// agent.stop stops it only after merged, closed or idle.
func (c *ReviewRunCaller) authorLeftRunning(ctx context.Context, rec *store.ReviewLoop, authorTask string) bool {
	left := false
	if rec.State != store.ReviewLoopOpenState {
		switch rec.Outcome {
		case ReviewOutcomeStuck, ReviewOutcomeEnded, ReviewOutcomeCancelled:
			left = true
		}
	} else if view, err := c.engine.db.GetWorkflowRun(ctx, rec.RunID); err == nil && view.Run.Status == "failed" {
		left = true
	}
	if !left || c.engine.opts.Agents == nil {
		return false
	}
	session, err := c.engine.opts.Agents.GetAgentSession(ctx, authorTask)
	return err == nil && session != nil
}
