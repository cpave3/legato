package handofftest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

var failingGo = service.CheckResult{Name: "go", State: service.CheckFailing, Summary: "tests failed"}

func TestAnAgentAuthoredRunGetsAFailingCheckAndIsNotApprovedUntilItIsSettled(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	r.worker.ReviewGitHub.SetChecks("bbb222", failingGo)
	ctx := context.Background()
	view := r.start(t, agentAuthored)
	task := view.Run.TaskID
	r.tick()

	r.submit(t, task, service.ReviewSubmission{Summary: "Looks right."})
	r.tick()

	if posted := r.worker.ReviewGitHub.Posted(); len(posted) != 1 || posted[0].Event != service.ReviewComment {
		t.Fatalf("posted %+v", posted)
	}
	if run := r.show(t, view.Run.ID); run.Run.Status != "running" {
		t.Fatalf("run %q with a failing check", run.Run.Status)
	}
	if loop := r.loopPhase(t, task); loop.Phase != service.ReviewPhaseWaitingForAuthor {
		t.Fatalf("loop %+v", loop)
	}
	feedback, err := service.ReviewFeedback(ctx, r.worker.Store, "board-1")
	if err != nil || len(feedback.Items) != 1 || feedback.Items[0].ID != "k-12-go" {
		t.Fatalf("feedback %+v, %v", feedback, err)
	}
	r.worker.Clock.Advance(3 * time.Minute) // new items wait for a quiet time
	r.tick()
	if typed := r.worker.typedTo("legato-board-1"); !strings.Contains(typed, "[legato review pass] 1 failing check on your pull requests") {
		t.Fatalf("typed to the author: %q", typed)
	}

	// The author answers that the check is flaky: the run ends approved,
	// and the pull request is approved.
	if err := service.AnswerReviewItem(ctx, r.worker.Store, "board-1", "k-12-go", service.AnswerReplied, "A flaky test, tracked in #99.", r.worker.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	r.tick()
	r.tick()
	if posted := r.worker.ReviewGitHub.Posted(); len(posted) != 2 || posted[1].Event != service.ReviewApprove {
		t.Fatalf("posted %+v", posted)
	}
	view = r.show(t, view.Run.ID)
	if view.Run.Status != "succeeded" || outputs(t, view, "review")["outcome"] != "approved" {
		t.Fatalf("run %q: %+v", view.Run.Status, outputs(t, view, "review"))
	}
}

func TestAPersonAuthoredRunGetsNoCheckItems(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.SetChecks("bbb222", failingGo)
	view := r.start(t, pr12)
	r.tick()

	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})

	if posted := r.worker.ReviewGitHub.Posted(); len(posted) != 1 || posted[0].Event != service.ReviewApprove {
		t.Fatalf("posted %+v", posted)
	}
	if items, _ := r.worker.Store.ListHandoffReviewItems(context.Background(), view.Run.TaskID); len(items) != 0 {
		t.Fatalf("items %+v", items)
	}
	if run := r.show(t, view.Run.ID); run.Run.Status != "succeeded" {
		t.Fatalf("run %q", run.Run.Status)
	}
}

var (
	failingWeb = service.CheckResult{Name: "web", State: service.CheckFailing, Summary: "tests failed"}
	pendingWeb = service.CheckResult{Name: "web", State: service.CheckPending}
	passingWeb = service.CheckResult{Name: "web", State: service.CheckPassing}
)

var cleanPassInputs = map[string]string{"repo": "acme/widget", "pr_number": "12", "agent_author": "true", "steward": "true", "ready": "true"}

// cleanPassBesideAnOldCheck runs #754's loop (LEG-1115) to its clean pass 2:
// pass 1 had a finding and web failed at bbb222; the author answered only
// the finding and pushed ccc333, where web still runs when pass 2 posts
// clean. It returns the run and pass 1's finding.
func cleanPassBesideAnOldCheck(t *testing.T) (reviewRun, *store.WorkflowRunView) {
	t.Helper()
	ctx := context.Background()
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	r.worker.ReviewGitHub.SetChecks("bbb222", failingWeb)
	view := r.startLoop(t, cleanPassInputs)
	task := view.Run.TaskID
	r.tick()
	result := r.submit(t, task, service.ReviewSubmission{Summary: "One problem.", Findings: []service.SubmittedFinding{blockingFinding}})
	r.tick()
	finding := result.Findings[0]
	if err := service.AnswerReviewItem(ctx, r.worker.Store, "board-1", finding, service.AnswerFixed, "Guarded.", r.worker.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	r.worker.ReviewGitHub.Push(12, "ccc333")
	r.worker.Checkout.Change("ccc333", "greet.go", 3, 5)
	r.worker.ReviewGitHub.SetChecks("ccc333", pendingWeb)
	for i := 0; i < 4 && r.loopPhase(t, task).Pass < 2; i++ {
		r.worker.Clock.Advance(2 * time.Minute)
		r.tick()
	}
	if loop := r.loopPhase(t, task); loop.Pass != 2 || loop.Phase != service.ReviewPhaseReviewing {
		t.Fatalf("no pass 2: %+v", loop)
	}
	r.submit(t, task, service.ReviewSubmission{Summary: "Fixed.", Rulings: []service.SubmittedRuling{{Finding: finding, Status: "resolved", Reason: "guarded"}}})
	r.tick()
	return r, view
}

// #754 (LEG-1115): a clean pass while a check that failed on an older head
// still runs at the reviewed head is a COMMENT now and an APPROVE once the
// check settles. The loop waits on the check, saying so, and never goes
// back to an author who owes nothing.
func TestACleanPassWaitsForACheckStillRunningAtItsHeadAndApprovesOnceItPasses(t *testing.T) {
	t.Parallel()
	r, view := cleanPassBesideAnOldCheck(t)
	task := view.Run.TaskID

	if posted := r.worker.ReviewGitHub.Posted(); len(posted) != 2 || posted[1].Event != service.ReviewComment || posted[1].CommitID != "ccc333" {
		t.Fatalf("posted %+v; want pass 2 held at a COMMENT", posted)
	}
	r.worker.Clock.Advance(3 * time.Minute)
	r.tick()
	loop := r.loopPhase(t, task)
	if loop.Phase != service.ReviewPhaseClean {
		t.Fatalf("while web runs: phase %q; want clean, waiting on the check", loop.Phase)
	}
	if d := r.pageDetails(t, view.Run.ID); !strings.Contains(d.Summary, "web") || !strings.Contains(d.Summary, "ccc333") {
		t.Fatalf("run page summary %q; want it to name the check and the head", d.Summary)
	}

	r.worker.ReviewGitHub.SetChecks("ccc333", passingWeb)
	r.worker.Clock.Advance(2 * time.Minute)
	r.tick()
	r.tick()
	r.tick()

	posted := r.worker.ReviewGitHub.Posted()
	if len(posted) != 3 || posted[2].Event != service.ReviewApprove || posted[2].CommitID != "ccc333" {
		t.Fatalf("posted %+v; want one later APPROVE at ccc333", posted)
	}
	view = r.show(t, view.Run.ID)
	if confirm := stepsOf(view, "confirm"); len(confirm) == 0 || confirm[0].Status != "succeeded" {
		t.Fatalf("confirm did not finish: %s", stepStates(view))
	}
	if loop := r.loopPhase(t, task); loop.Pass != 2 {
		t.Fatalf("pass %d; the approval is pass 2's", loop.Pass)
	}
	if !r.watching(t, view) {
		t.Fatalf("not ready and stewarded: %s", stepStates(view))
	}
}

// The other side of LEG-1115: once the check fails at the head the clean
// pass reviewed, it is the author's again.
func TestACheckThatFailsAtTheCleanPassesHeadGoesBackToTheAuthor(t *testing.T) {
	t.Parallel()
	r, view := cleanPassBesideAnOldCheck(t)
	task := view.Run.TaskID

	r.worker.ReviewGitHub.SetChecks("ccc333", failingWeb)
	r.worker.Clock.Advance(2 * time.Minute)
	r.tick()
	r.tick()

	if loop := r.loopPhase(t, task); loop.Phase != service.ReviewPhaseWaitingForAuthor {
		t.Fatalf("phase %q; want the failing check back with the author", loop.Phase)
	}
	item, err := r.worker.Store.GetHandoffReviewItem(context.Background(), task, "k-12-web")
	if err != nil || item.Closed || item.SourceID != "ccc333" {
		t.Fatalf("item %+v, %v; want it open at ccc333", item, err)
	}
	if posted := r.worker.ReviewGitHub.Posted(); len(posted) != 2 {
		t.Fatalf("posted %+v; want no APPROVE", posted)
	}
}
