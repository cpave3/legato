package handofftest

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// LEG-774: a review loop on work that has a card runs its reviewer as the
// card's reviewer slot, beside the card's own agent, not on the run's task.

func TestALoopOnACardsPullRequestRunsItsReviewerOnTheCardBesideItsAgent(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	ctx := context.Background()
	author, err := r.worker.Store.GetAgentSessionInSlot(ctx, "board-1", store.SlotMain)
	if err != nil {
		t.Fatal(err)
	}

	view := r.startLoop(t, agentAuthored)
	r.tick()
	host := view.Run.TaskID

	reviewer, err := r.worker.Store.GetAgentSessionInSlot(ctx, "board-1", service.SlotReviewer)
	if err != nil || reviewer.TmuxSession != "legato-board-1_reviewer" {
		t.Fatalf("reviewer on the card = %+v, %v", reviewer, err)
	}
	if _, err := r.worker.Store.GetAgentSessionInSlot(ctx, host, service.SlotReviewer); err == nil {
		t.Fatal("a reviewer runs on the run's own task too")
	}
	// The card's own agent is the one it had, still running.
	if main, err := r.worker.Store.GetAgentSessionInSlot(ctx, "board-1", store.SlotMain); err != nil || main.ExecutionID != author.ExecutionID || main.Status != "running" {
		t.Fatalf("the card's agent = %+v, %v; want %s running", main, err, author.ExecutionID)
	}
	// The reviewer's stage is its own place's: nothing of it lands on the
	// card's main place.
	events, err := r.worker.Store.ListWorkStageEvents(ctx, store.WorkStagePlace{TaskID: "board-1", Slot: store.SlotMain}, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.ExecutionID == reviewer.ExecutionID {
			t.Fatalf("the reviewer set the card's main stage: %+v", e)
		}
	}
	// The loop is still the run's: its host task keys it.
	rec, err := r.worker.Store.CurrentReviewLoop(ctx, host)
	if err != nil || rec == nil || rec.SlotTask != "board-1" {
		t.Fatalf("loop = %+v, %v", rec, err)
	}

	// The reviewer on the card submits, and the run's loop takes it.
	result, err := r.worker.Reviews.Submit(ctx, "board-1", reviewer.ExecutionID, service.ReviewSubmission{Summary: "One problem.", Findings: []service.SubmittedFinding{blockingFinding}})
	if err != nil || len(result.Findings) != 1 {
		t.Fatalf("submit from the card's reviewer = %+v, %v", result, err)
	}
	r.worker.Settle()
	if loop := r.loopPhase(t, host); loop.Phase != service.ReviewPhaseWaitingForAuthor {
		t.Fatalf("loop = %+v", loop)
	}
	if _, err := r.worker.Store.GetAgentSessionInSlot(ctx, "board-1", service.SlotReviewer); err == nil {
		t.Fatal("the reviewer still runs after it submitted")
	}
	if main, err := r.worker.Store.GetAgentSessionInSlot(ctx, "board-1", store.SlotMain); err != nil || main.ExecutionID != author.ExecutionID || main.Status != "running" {
		t.Fatalf("after the pass, the card's agent = %+v, %v", main, err)
	}
}

func TestALoopOnAPullRequestNoCardTracksRunsItsReviewerOnTheRunsTask(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	ctx := context.Background()
	view := r.startLoop(t, pr12)
	r.tick()
	host := view.Run.TaskID
	if reviewer, err := r.worker.Store.GetAgentSessionInSlot(ctx, host, service.SlotReviewer); err != nil || reviewer.TmuxSession != "legato-"+host+"_reviewer" {
		t.Fatalf("reviewer = %+v, %v", reviewer, err)
	}
	if rec, err := r.worker.Store.CurrentReviewLoop(ctx, host); err != nil || rec == nil || rec.SlotTask != host {
		t.Fatalf("loop = %+v, %v", rec, err)
	}
}

func TestALoopOnACardsPullRequestRunsItsBrieferOnTheCard(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	ctx := context.Background()
	view := r.toBrief(t, briefLoopInputs(map[string]string{"agent_author": "true", "brief": "true", "human_gate": "none"}))
	host := view.Run.TaskID

	briefer, err := r.worker.Store.GetAgentSessionInSlot(ctx, "board-1", service.SlotBriefer)
	if err != nil || briefer.TmuxSession != "legato-board-1_briefer" {
		t.Fatalf("briefer on the card = %+v, %v", briefer, err)
	}
	if _, err := r.worker.Store.GetAgentSessionInSlot(ctx, host, service.SlotBriefer); err == nil {
		t.Fatal("a briefer runs on the run's own task too")
	}
	result, err := r.worker.Reviews.SubmitBrief(ctx, "board-1", briefer.ExecutionID, service.BriefSubmission{Nothing: "A one-line greeting fix."})
	if err != nil || result.Count != 0 {
		t.Fatalf("submit from the card's briefer = %+v, %v", result, err)
	}
	r.worker.Settle()
	if _, err := r.worker.Store.GetAgentSessionInSlot(ctx, "board-1", service.SlotBriefer); err == nil {
		t.Fatal("the briefer still runs after it submitted")
	}
	if main, err := r.worker.Store.GetAgentSessionInSlot(ctx, "board-1", "main"); err != nil || main.Status != "running" {
		t.Fatalf("the card's agent = %+v, %v", main, err)
	}
}
