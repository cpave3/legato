package handofftest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// A flagged item goes back to the review loop as a blocking item: the
// author is told, the loop is no longer approved, the gate waits for the
// author's round and gives ready, and the review loop takes another pass.
func TestAFlaggedBriefItemGoesBackToTheLoopAndTheReviewTakesAnotherPass(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	ctx := context.Background()
	view := r.toBrief(t, briefLoopInputs(map[string]string{"agent_author": "true", "brief": "true"}))
	task := view.Run.TaskID
	result, err := r.submitBrief(t, task, service.BriefSubmission{Items: []service.SubmittedBriefItem{briefItem(service.BriefKindDecision, "Retries forever", "q1", 3)}})
	if err != nil {
		t.Fatal(err)
	}
	r.settle()
	if gate, _ := gateOf(r.show(t, view.Run.ID)); gate.Status != service.WorkflowStepWaiting {
		t.Fatalf("the gate is %q", gate.Status)
	}
	items, _ := r.worker.Store.ListReviewBriefItems(ctx, result.BriefID)
	outcomes := service.NewBriefOutcomes(r.worker.Store)
	if _, err := outcomes.SetBriefItemOutcome(ctx, result.BriefID, items[0].ID, service.BriefFlagged, "Bound the retries."); err != nil {
		t.Fatal(err)
	}
	rec := r.loopRecord(t, r.show(t, view.Run.ID))
	loopItem, err := r.worker.Store.GetReviewLoopItem(ctx, rec.ID, "brief-"+items[0].ID)
	if err != nil || loopItem.Kind != service.ItemBrief || loopItem.Pass != rec.Pass || loopItem.Path != "greet.go" || !strings.Contains(loopItem.Body, "Bound the retries.") {
		t.Fatalf("loop item %+v, %v", loopItem, err)
	}
	if rec.ConfirmedAt != "" {
		t.Fatal("the loop is still approved after a flag")
	}
	if items, _ := r.worker.Store.ListReviewBriefItems(ctx, result.BriefID); items[0].LoopItemID != loopItem.ID || items[0].Outcome != service.BriefFlagged {
		t.Fatalf("brief item %+v", items[0])
	}
	r.settle()
	if typed := r.worker.typedTo("legato-board-1"); !strings.Contains(typed, "1 item the operator flagged in the review brief") {
		t.Fatalf("the author was not told: %q", typed)
	}
	if gate, _ := gateOf(r.show(t, view.Run.ID)); gate.Status != service.WorkflowStepWaiting {
		t.Fatalf("the gate is %q while the author works", gate.Status)
	}
	// Done is refused while the item is unanswered.
	if err := service.RefuseUnansweredReview(ctx, r.worker.Store, task); !errors.Is(err, service.ErrReviewItemsOpen) {
		t.Fatalf("Done with a flagged item open: %v", err)
	}
	// The author disputes it with a reply: the round ends, and the review
	// loop takes pass 2.
	if err := service.AnswerReviewItem(ctx, r.worker.Store, "board-1", loopItem.ID, service.AnswerReplied, "A bound would drop real retries.", r.worker.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if loop := r.loopPhase(t, task); loop.Pass != 2 || !r.reviewer(t, task) {
		t.Fatalf("no pass 2 after the flag: pass %d, phase %q", loop.Pass, loop.Phase)
	}
	// Nothing of the brief item went to GitHub.
	for _, c := range r.worker.ReviewGitHub.Comments() {
		if strings.Contains(c, "A bound would drop") {
			t.Fatalf("the answer to a brief item was posted: %q", c)
		}
	}
	// Pass 2 clean: a brief of what changed follows, and the flag is asked
	// again of the item as it now is.
	r.submit(t, task, service.ReviewSubmission{Summary: "Still fine."})
	for i := 0; i < 6 && r.briefer(t, task) == nil; i++ {
		r.tick()
	}
	second, err := r.submitBrief(t, task, service.BriefSubmission{Items: []service.SubmittedBriefItem{briefItem(service.BriefKindDecision, "Retries forever", "q1", 3)}})
	if err != nil {
		t.Fatal(err)
	}
	brief, _ := r.worker.Store.GetReviewBrief(ctx, second.BriefID)
	again, _ := r.worker.Store.ListReviewBriefItems(ctx, second.BriefID)
	if brief.Revision != 2 || brief.PreviousID != result.BriefID || again[0].Change != service.BriefChangeUnchanged || again[0].Outcome != "" ||
		again[0].PriorOutcome != service.BriefFlagged || again[0].PriorRevision != 1 {
		t.Fatalf("second brief rev %d, items %+v", brief.Revision, again)
	}
	// The item the author disputed is back unchanged: it holds the gate
	// until the operator decides on it again.
	r.settle()
	view = r.show(t, view.Run.ID)
	if gate, _ := gateOf(view); gate.Status != service.WorkflowStepWaiting || view.Run.Status == "succeeded" {
		t.Fatalf("the repeated item let the run through: gate %q, run %q", gate.Status, view.Run.Status)
	}
	if _, err := outcomes.SetBriefItemOutcome(ctx, second.BriefID, again[0].ID, service.BriefAcknowledged, "the dispute stands"); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if view = r.show(t, view.Run.ID); view.Run.Status != "succeeded" {
		t.Fatalf("run %q after the acknowledgement: %s", view.Run.Status, view.Run.Error)
	}
}

func TestAFlagOnAnEndedLoopIsRefused(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	ctx := context.Background()
	view := r.toBrief(t, briefLoopInputs(map[string]string{"brief": "true", "human_gate": "none"}))
	result, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Items: []service.SubmittedBriefItem{briefItem(service.BriefKindDecision, "One", "q1", 1)}})
	if err != nil {
		t.Fatal(err)
	}
	r.settle()
	if view = r.show(t, view.Run.ID); view.Run.Status != "succeeded" {
		t.Fatalf("run %q", view.Run.Status)
	}
	items, _ := r.worker.Store.ListReviewBriefItems(ctx, result.BriefID)
	if _, err := service.NewBriefOutcomes(r.worker.Store).SetBriefItemOutcome(ctx, result.BriefID, items[0].ID, service.BriefFlagged, "x"); !errors.Is(err, service.ErrBriefLoopEnded) {
		t.Fatalf("a flag on an ended loop: %v", err)
	}
	if items, _ := r.worker.Store.ListReviewBriefItems(ctx, result.BriefID); items[0].Outcome != "" {
		t.Fatalf("the refused flag was recorded: %+v", items[0])
	}
}

// Post to PR: the first post makes a comment as the reviewer App, the next
// updates it, and one deleted on GitHub is posted again.
func TestABriefIsPostedOnceAndThenUpdatedInPlace(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	ctx := context.Background()
	view := r.toBrief(t, briefLoopInputs(map[string]string{"brief": "true", "human_gate": "none"}))
	result, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Items: []service.SubmittedBriefItem{briefItem(service.BriefKindIrreversible, "Migration 168 @everyone", "migration", 1)}})
	if err != nil {
		t.Fatal(err)
	}
	posts, err := r.worker.Reviews.PostBrief(ctx, result.BriefID)
	if err != nil || len(posts) != 1 || posts[0].PR != 12 || posts[0].CommentID == 0 {
		t.Fatalf("first post %+v, %v", posts, err)
	}
	comments := r.worker.ReviewGitHub.Comments()
	if len(comments) != 1 || !strings.HasPrefix(comments[0], "reviewer: ## Review brief") || !strings.Contains(comments[0], "Irreversible or wide: Migration 168") ||
		strings.Contains(comments[0], "@everyone") || !strings.Contains(comments[0], "https://github.com/acme/widget/blob/bbb222/greet.go#L1-L3") {
		t.Fatalf("comments %q", comments)
	}
	again, err := r.worker.Reviews.PostBrief(ctx, result.BriefID)
	if err != nil || again[0].CommentID != posts[0].CommentID || len(r.worker.ReviewGitHub.Comments()) != 1 || r.worker.ReviewGitHub.CommentUpdates() != 1 {
		t.Fatalf("second post %+v, %v; comments %d, updates %d", again, err, len(r.worker.ReviewGitHub.Comments()), r.worker.ReviewGitHub.CommentUpdates())
	}
	loopID := r.loopIDOfBrief(t, result.BriefID)
	r.worker.ReviewGitHub.DeleteComment(posts[0].CommentID, service.CommentMarker{Kind: service.MarkerBrief, Key: "brief:" + loopID + ":12"})
	third, err := r.worker.Reviews.PostBrief(ctx, result.BriefID)
	if err != nil || third[0].CommentID == posts[0].CommentID || len(r.worker.ReviewGitHub.Comments()) != 2 {
		t.Fatalf("a post after the comment was deleted %+v, %v", third, err)
	}
	if saved, err := r.worker.Store.ReviewBriefPost(ctx, loopID, 12); err != nil || saved.CommentID != third[0].CommentID {
		t.Fatalf("saved post %+v, %v", saved, err)
	}
}

func TestReviewPassesBriefPostPostsABriefOnceItIsWritten(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{BriefPost: true})
	view := r.toBrief(t, briefLoopInputs(map[string]string{"brief": "true", "human_gate": "none"}))
	if _, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Nothing: "A rename."}); err != nil {
		t.Fatal(err)
	}
	r.settle()
	comments := r.worker.ReviewGitHub.Comments()
	if len(comments) != 1 || !strings.Contains(comments[0], "Nothing needs a human.") {
		t.Fatalf("comments %q", comments)
	}
	if view = r.show(t, view.Run.ID); view.Run.Status != "succeeded" {
		t.Fatalf("run %q", view.Run.Status)
	}
}

// stackBriefFile reviews the stack under #22 and writes two briefs.
const stackBriefFile = `schema_version: 2
name: stack-brief
title: Stack brief
steps:
  - id: open
    title: Open
    type: github.pr.review.open
    with: {repo: acme/widget, pr_number: 22}
  - id: pass
    title: Pass
    type: github.pr.review.pass
    with: {loop: "${{ steps.open.outputs.loop_id }}"}
  - id: confirm
    title: Confirm
    type: github.pr.review.confirm
    with: {loop: "${{ steps.open.outputs.loop_id }}"}
  - id: brief
    title: Brief
    type: github.pr.review.brief
    with: {loop: "${{ steps.open.outputs.loop_id }}"}
  - id: again
    title: Brief again
    type: github.pr.review.brief
    with: {loop: "${{ steps.open.outputs.loop_id }}"}
`

// A lower pull request's comment is brought up to date when its items
// resolve, instead of claiming them still.
func TestPostingALaterBriefUpdatesALowerPullRequestsComment(t *testing.T) {
	r := readyStack(t, ReviewPassOptions{})
	ctx := context.Background()
	view := r.startFile(t, stackBriefFile, nil)
	task := view.Run.TaskID
	r.tick()
	r.submit(t, task, service.ReviewSubmission{Summary: "Looks right."})
	for i := 0; i < 6 && r.briefer(t, task) == nil; i++ {
		r.tick()
	}
	lower := briefItem(service.BriefKindUnverified, "Check the lower layer", "q1", 1)
	lower.Anchors[0].PR = 21
	first, err := r.submitBrief(t, task, service.BriefSubmission{Items: []service.SubmittedBriefItem{lower}})
	if err != nil {
		t.Fatal(err)
	}
	if posts, err := r.worker.Reviews.PostBrief(ctx, first.BriefID); err != nil || len(posts) != 2 {
		t.Fatalf("first post %+v, %v", posts, err)
	}
	if comments := r.worker.ReviewGitHub.Comments(); len(comments) != 2 || !strings.Contains(comments[0], "Check the lower layer") {
		t.Fatalf("comments %q", comments)
	}
	r.tick() // the first brief completes, and the second starts
	for i := 0; i < 6 && r.briefer(t, task) == nil; i++ {
		r.tick()
	}
	second, err := r.submitBrief(t, task, service.BriefSubmission{Nothing: "The lower layer was checked."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.worker.Reviews.PostBrief(ctx, second.BriefID); err != nil {
		t.Fatal(err)
	}
	comments := r.worker.ReviewGitHub.Comments()
	if len(comments) != 2 || strings.Contains(comments[0], "Check the lower layer") || !strings.Contains(comments[0], "Nothing needs a human") || r.worker.ReviewGitHub.CommentUpdates() != 2 {
		t.Fatalf("comments %q, updates %d", comments, r.worker.ReviewGitHub.CommentUpdates())
	}
}
