package handofftest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// A push after the review approved and before the stack is marked ready
// (LEG-729) goes back for one review pass; the run never pauses.

// gated runs review-loop with a brief and ready to its human gate, holding
// on one item.
func gated(t *testing.T, extra map[string]string) (reviewRun, *store.WorkflowRunView, string) {
	t.Helper()
	r := newReviewRun(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.Draft(12, true)
	inputs := map[string]string{"brief": "true", "ready": "true"}
	for k, v := range extra {
		inputs[k] = v
	}
	view := r.toBrief(t, briefLoopInputs(inputs))
	brief := r.oneItemBrief(t, view)
	r.settle()
	if gate, ok := gateOf(r.show(t, view.Run.ID)); !ok || gate.Status != service.WorkflowStepWaiting {
		t.Fatalf("the gate %+v (found %v)", gate, ok)
	}
	return r, view, brief
}

// oneItemBrief submits the waiting briefer's brief with one item, "One".
func (r reviewRun) oneItemBrief(t *testing.T, view *store.WorkflowRunView) string {
	t.Helper()
	result, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Items: []service.SubmittedBriefItem{briefItem(service.BriefKindDecision, "One", "q1", 1)}})
	if err != nil {
		t.Fatal(err)
	}
	return result.BriefID
}

func (r reviewRun) push(head string) {
	r.worker.ReviewGitHub.Push(12, head)
	r.worker.Checkout.Change(head, "greet.go", 3, 5)
}

// reviewAgain submits the pass a push started clean, then works through the
// brief of the new head, and gives that brief.
func (r reviewRun) reviewAgain(t *testing.T, view *store.WorkflowRunView) string {
	t.Helper()
	r.settle()
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Pass != 2 || loop.Phase != service.ReviewPhaseReviewing {
		t.Fatalf("after the push: loop %+v; %s", loop, stepStates(r.show(t, view.Run.ID)))
	}
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Still right."})
	for i := 0; i < 4 && r.briefer(t, view.Run.TaskID) == nil; i++ {
		r.tick()
	}
	brief := r.oneItemBrief(t, view)
	r.acknowledge(t, brief, "One")
	r.settle()
	return brief
}

// readyAt requires #12 marked ready once, approved at head (pass 1's
// APPROVE kept, as it stands on GitHub), with no step ever paused.
func (r reviewRun) readyAt(t *testing.T, view *store.WorkflowRunView, head string) {
	t.Helper()
	view = r.show(t, view.Run.ID)
	for _, a := range view.Attempts {
		if a.Status == service.WorkflowStepPaused || a.Status == "failed" {
			t.Fatalf("%s %s: %s", a.Path, a.Status, a.Error)
		}
	}
	if posted := r.worker.ReviewGitHub.Posted(); len(posted) != 1 {
		t.Fatalf("posted %+v; want pass 1's APPROVE kept", posted)
	}
	approvedAt(t, r.worker, view.Run.TaskID, 12, head)
	if got := r.worker.ReviewGitHub.Readied(); len(got) != 1 || got[0] != 12 {
		t.Fatalf("readied %v; %s", got, stepStates(view))
	}
}

// The push lands as the operator finishes the brief, before any read of
// GitHub sees it: the ready step finds it.
func TestAPushBeforeReadyGoesBackForOnePassAndIsMarkedReadyAtTheNewHead(t *testing.T) {
	t.Parallel()
	r, view, brief := gated(t, nil)
	r.acknowledge(t, brief, "One")
	r.push("ccc333")
	r.settle()
	if got := r.worker.ReviewGitHub.Readied(); len(got) != 0 {
		t.Fatalf("readied %v at a head no one reviewed", got)
	}
	// The worked brief is stale too: a flag would interrupt the new pass.
	r.refusesStale(t, view, brief)
	r.reviewAgain(t, view)
	r.readyAt(t, view, "ccc333")
	view = r.show(t, view.Run.ID)
	if out := runOutputs(t, view); view.Run.Status != "succeeded" || out["outcome"] != "approved" || out["ready"] != true {
		t.Fatalf("run %q, outputs %v", view.Run.Status, out)
	}
}

// The push lands while the gate waits: the watch read finds it, the gate
// releases into a new pass, and its brief is stale, so it takes no more
// outcomes and cannot be completed. Without a steward too.
func TestAPushWhileTheBriefGateWaitsGoesBackAndTheOldBriefIsStale(t *testing.T) {
	t.Parallel()
	r, view, old := gated(t, nil)
	r.watchTick()
	if gate, _ := gateOf(r.show(t, view.Run.ID)); gate.Status != service.WorkflowStepWaiting {
		t.Fatalf("with nothing pushed, the gate is %q", gate.Status)
	}

	r.push("ccc333")
	r.watchTick()

	view = r.show(t, view.Run.ID)
	if gate := stepByPath(t, view, "review/0/gate"); gate.Status != "succeeded" || stepOutputs(t, gate)["state"] != service.ReviewReadyMoved {
		t.Fatalf("the gate %+v", gate)
	}
	if brief, err := r.worker.Store.GetReviewBrief(context.Background(), old); err != nil || brief.State != store.ReviewBriefStale {
		t.Fatalf("the old brief %+v, %v", brief, err)
	}
	r.refusesStale(t, view, old)

	brief := r.reviewAgain(t, view)
	r.readyAt(t, view, "ccc333")
	// The new brief is compared with the stale one, whose item it has too.
	if got, err := r.worker.Store.GetReviewBrief(context.Background(), brief); err != nil || got.PreviousID != old {
		t.Fatalf("the new brief %+v, %v; want it compared with %s", got, err, old)
	}
}

// refusesStale requires a stale brief to be out of the queue and to take
// neither an outcome nor Complete.
func (r reviewRun) refusesStale(t *testing.T, view *store.WorkflowRunView, briefID string) {
	t.Helper()
	ctx := context.Background()
	if queued, err := r.worker.Store.ListQueuedReviewBriefs(ctx); err != nil || len(queued) != 0 {
		t.Fatalf("queued %+v, %v", queued, err)
	}
	items, _ := r.worker.Store.ListReviewBriefItems(ctx, briefID)
	reviews := service.NewReviewService(r.worker.Store, nil, nil)
	for _, outcome := range []string{service.BriefAcknowledged, service.BriefFlagged} {
		if _, err := reviews.SetBriefItemOutcome(ctx, briefID, items[0].ID, outcome, "x"); !errors.Is(err, service.ErrBriefStale) {
			t.Fatalf("%s on a stale brief: %v", outcome, err)
		}
	}
	if err := reviews.CompleteBrief(ctx, r.loopRecord(t, view).ID, briefID); !errors.Is(err, service.ErrBriefStale) {
		t.Fatalf("completing a stale brief: %v", err)
	}
}

func stepByPath(t *testing.T, view *store.WorkflowRunView, path string) store.WorkflowStep {
	t.Helper()
	for _, s := range view.Steps {
		if s.Path == path {
			return s
		}
	}
	t.Fatalf("no step %s: %s", path, stepStates(view))
	return store.WorkflowStep{}
}

// GitHub refusing to mark it ready still pauses for the operator; a push
// made meanwhile goes back for a pass when they Retry.
func TestAReadyGitHubRefusesPausesAndARetryAfterAPushReviewsItFirst(t *testing.T) {
	t.Parallel()
	r, view, brief := gated(t, nil)
	r.worker.ReviewGitHub.RefuseReady(12)
	r.acknowledge(t, brief, "One")
	r.settle()
	ready := stepByPath(t, r.show(t, view.Run.ID), "review/0/ready")
	if ready.Status != service.WorkflowStepPaused || ready.ErrorCode != service.ReviewRefusalReadyFailed {
		t.Fatalf("ready %q (%s): %s", ready.Status, ready.ErrorCode, ready.Error)
	}

	r.worker.ReviewGitHub.RefuseReady(0)
	r.push("ccc333")
	if _, err := r.runs.Workflows.StepAction(context.Background(), view.Run.ID, ready.Path, service.PausedRetry, ""); err != nil {
		t.Fatal(err)
	}
	r.reviewAgain(t, view)
	view = r.show(t, view.Run.ID)
	if got := r.worker.ReviewGitHub.Readied(); len(got) != 1 || view.Run.Status != "succeeded" {
		t.Fatalf("run %q, readied %v: %s", view.Run.Status, got, stepStates(view))
	}
}

// reentered runs a stewarded review-loop with a brief to the gate of its
// first re-entry: approved and ready at bbb222, then reviewed at ccc333.
func reentered(t *testing.T) (reviewRun, *store.WorkflowRunView, string) {
	t.Helper()
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	r.worker.ReviewGitHub.Draft(12, true)
	view := r.toBrief(t, briefLoopInputs(map[string]string{"brief": "true", "ready": "true", "agent_author": "true", "steward": "true"}))
	r.acknowledge(t, r.oneItemBrief(t, view), "One")
	r.settle()
	r.push("ccc333")
	r.watchTick()
	r.settle()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Still right."})
	for i := 0; i < 4 && r.briefer(t, view.Run.TaskID) == nil; i++ {
		r.tick()
	}
	result, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Items: []service.SubmittedBriefItem{briefItem(service.BriefKindDecision, "Two", "q2", 1)}})
	if err != nil {
		t.Fatal(err)
	}
	r.settle()
	if gate := stepByPath(t, r.show(t, view.Run.ID), "steward/0/gate"); gate.Status != service.WorkflowStepWaiting {
		t.Fatalf("the steward's gate %+v", gate)
	}
	return r, view, result.BriefID
}

func TestAPushWhileTheStewardsGateWaitsReEntersReview(t *testing.T) {
	t.Parallel()
	r, view, brief := reentered(t)
	r.push("ddd444")
	r.watchTick()
	r.settle()
	view = r.show(t, view.Run.ID)
	if gate := stepByPath(t, view, "steward/0/gate"); stepOutputs(t, gate)["state"] != service.ReviewReadyMoved {
		t.Fatalf("the gate %+v: %s", gate, stepStates(view))
	}
	if ready := stepByPath(t, view, "steward/0/ready"); ready.Status != "skipped" {
		t.Fatalf("ready %q", ready.Status)
	}
	if got, _ := r.worker.Store.GetReviewBrief(context.Background(), brief); got.State != store.ReviewBriefStale {
		t.Fatalf("the brief is %s", got.State)
	}
	if rec, loop := r.record(t, view), r.loopPhase(t, view.Run.TaskID); rec.Reentries != 2 || loop.Pass != 3 || loop.Phase != service.ReviewPhaseReviewing {
		t.Fatalf("re-entries %d, loop %+v", rec.Reentries, loop)
	}
}

// Past the re-entry limit the push has no pass: the gate releases, so the
// run's watch asks the operator, instead of the gate holding a stale brief.
func TestAPushPastTheReEntryLimitReleasesTheStewardsGate(t *testing.T) {
	t.Parallel()
	r, view, brief := reentered(t)
	ctx := context.Background()
	if _, err := r.worker.Store.UpdateHostedReviewLoop(ctx, view.Run.TaskID, func(tx *store.ReviewLoopTx) error {
		tx.Loop.MaxReentries = 1
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.push("ddd444")
	r.watchTick()
	r.settle()
	view = r.show(t, view.Run.ID)
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Phase != service.ReviewPhaseStuck || !r.watching(t, view) {
		t.Fatalf("loop %+v: %s", loop, stepStates(view))
	}
	if got, _ := r.worker.Store.GetReviewBrief(ctx, brief); got.State != store.ReviewBriefStale {
		t.Fatalf("the brief is %s", got.State)
	}
}

// The steward's ready finds the push before its watch read does.
func TestAPushBeforeTheStewardsReadyReEntersReview(t *testing.T) {
	t.Parallel()
	r, view, brief := reentered(t)
	r.acknowledge(t, brief, "Two")
	r.push("ddd444")
	r.settle()
	view = r.show(t, view.Run.ID)
	if ready := stepByPath(t, view, "steward/0/ready"); ready.Status != "succeeded" || stepOutputs(t, ready)["state"] != service.ReviewReadyMoved {
		t.Fatalf("ready %+v: %s", ready, stepStates(view))
	}
	r.refusesStale(t, view, brief)
	if rec, loop := r.record(t, view), r.loopPhase(t, view.Run.TaskID); rec.Reentries != 2 || loop.Pass != 3 || loop.Phase != service.ReviewPhaseReviewing {
		t.Fatalf("re-entries %d, loop %+v", rec.Reentries, loop)
	}
}

// A re-entry's pass that ran while the steward's ready was paused is read
// by the run after a Retry: a brief and its gate at the new head, then ready.
func TestAPassThatRanWhileTheStewardsReadyWasPausedIsBriefedBeforeReady(t *testing.T) {
	t.Parallel()
	r, view, brief := reentered(t)
	r.worker.ReviewGitHub.RefuseReady(12)
	r.acknowledge(t, brief, "Two")
	r.settle()
	ready := stepByPath(t, r.show(t, view.Run.ID), "steward/0/ready")
	if ready.Status != service.WorkflowStepPaused {
		t.Fatalf("ready %q", ready.Status)
	}
	r.push("ddd444")
	r.watchTick()
	r.settle()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Right again."})
	r.settle()
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Pass != 3 || loop.Phase != service.ReviewPhaseClean {
		t.Fatalf("loop %+v", loop)
	}

	r.worker.ReviewGitHub.RefuseReady(0)
	if _, err := r.runs.Workflows.StepAction(context.Background(), view.Run.ID, ready.Path, service.PausedRetry, ""); err != nil {
		t.Fatal(err)
	}
	r.settle()
	view = r.show(t, view.Run.ID)
	if got := r.worker.ReviewGitHub.Readied(); len(got) != 1 {
		t.Fatalf("readied %v before the new head's brief", got)
	}
	if step := stepByPath(t, view, "steward/1/brief"); step.Status != service.WorkflowStepWaiting {
		t.Fatalf("brief %q: %s", step.Status, stepStates(view))
	}
}

// Without on_moved a push before ready fails the step: a workflow with no
// pass to come must not go on past a head no one reviewed.
func TestWithoutOnMovedAPushBeforeReadyFailsTheStep(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.Draft(12, true)
	view := r.startFile(t, strings.Replace(readyAfterBriefFile, "human_gate: ready", "human_gate: none", 1), nil)
	r.tick()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	for i := 0; i < 4 && r.briefer(t, view.Run.TaskID) == nil; i++ {
		r.tick()
	}
	r.push("ccc333")
	r.oneItemBrief(t, view)
	r.settle()
	if ready := stepOf(t, r.show(t, view.Run.ID), "ready"); ready.ErrorCode != service.ReviewRefusalNotApprovedAtHeads || len(r.worker.ReviewGitHub.Readied()) != 0 {
		t.Fatalf("ready %q (%s): %s", ready.Status, ready.ErrorCode, ready.Error)
	}
}

// An approval a pass kept across a push (LEG-1113) is the one the ready
// check counts: dismissed on GitHub, it marks nothing ready.
func TestAKeptApprovalDismissedAfterAPushMarksNothingReady(t *testing.T) {
	t.Parallel()
	r, view, brief := gated(t, nil)
	r.acknowledge(t, brief, "One")
	r.push("ccc333")
	r.settle()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Still right."})
	for i := 0; i < 4 && r.briefer(t, view.Run.TaskID) == nil; i++ {
		r.tick()
	}
	approvedAt(t, r.worker, view.Run.TaskID, 12, "ccc333")
	if posted := r.worker.ReviewGitHub.Posted(); len(posted) != 1 {
		t.Fatalf("posted %+v; want pass 1's APPROVE kept", posted)
	}
	// A new item, so the gate waits for it.
	result, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Items: []service.SubmittedBriefItem{briefItem(service.BriefKindDecision, "Two", "q2", 1)}})
	if err != nil {
		t.Fatal(err)
	}
	r.settle()
	if got := r.worker.ReviewGitHub.Readied(); len(got) != 0 {
		t.Fatalf("readied %v before the gate", got)
	}
	// Dismissed while the gate waits, when the watch reads the loop.
	if id := r.worker.ReviewGitHub.DismissApproval(12); id != 1 {
		t.Fatalf("dismissed %d; want pass 1's APPROVE", id)
	}
	r.watchTick()
	if layer := r.layerRecord(t, view, 12); !layer.ApprovalDismissed || layer.ReviewID != 1 {
		t.Fatalf("the kept approval's dismissal not recorded: %+v", layer)
	}
	r.acknowledge(t, result.BriefID, "Two")
	r.settle()
	if got := r.worker.ReviewGitHub.Readied(); len(got) != 0 {
		t.Fatalf("readied %v on a dismissed approval; %s", got, stepStates(r.show(t, view.Run.ID)))
	}
	if ready := stepByPath(t, r.show(t, view.Run.ID), "review/1/ready"); ready.Status != service.WorkflowStepPaused || ready.ErrorCode != service.ReviewRefusalNotApprovedAtHeads {
		t.Fatalf("ready %q (%s): %s", ready.Status, ready.ErrorCode, ready.Error)
	}
}
