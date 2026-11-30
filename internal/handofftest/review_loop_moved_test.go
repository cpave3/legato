package handofftest

import (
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

// readyAt requires #12 marked ready once, after an APPROVE at head, with no
// step ever paused.
func (r reviewRun) readyAt(t *testing.T, view *store.WorkflowRunView, head string) {
	t.Helper()
	view = r.show(t, view.Run.ID)
	for _, a := range view.Attempts {
		if a.Status == service.WorkflowStepPaused || a.Status == "failed" {
			t.Fatalf("%s %s: %s", a.Path, a.Status, a.Error)
		}
	}
	posted := r.worker.ReviewGitHub.Posted()
	if len(posted) != 2 || posted[1].Event != service.ReviewApprove || posted[1].CommitID != head {
		t.Fatalf("posted %+v; want pass 2's APPROVE at %s", posted, head)
	}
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
	r.reviewAgain(t, view)
	r.readyAt(t, view, "ccc333")
	view = r.show(t, view.Run.ID)
	if out := runOutputs(t, view); view.Run.Status != "succeeded" || out["outcome"] != "approved" || out["ready"] != true {
		t.Fatalf("run %q, outputs %v", view.Run.Status, out)
	}
}
