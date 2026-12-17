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
// clean. It returns the run.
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

	// Answered --fixed before the push, it still holds the loop with its
	// author: the answer stands, and nothing is repaired.
	if err := service.AnswerReviewItem(context.Background(), r.worker.Store, "board-1", "k-12-web", service.AnswerFixed, "Fixed the flaky test.", r.worker.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	r.tick()
	r.tick()
	if loop := r.loopPhase(t, task); loop.Phase != service.ReviewPhaseWaitingForAuthor {
		t.Fatalf("phase %q after a --fixed answer with no push", loop.Phase)
	}
	if item, err := r.worker.Store.GetHandoffReviewItem(context.Background(), task, "k-12-web"); err != nil || item.Answer != service.AnswerFixed {
		t.Fatalf("item %+v, %v; want the --fixed answer kept", item, err)
	}
	if fixes := r.pageDetails(t, view.Run.ID).Fixes; len(fixes) != 0 {
		t.Fatalf("fixes %+v; nothing was repaired", fixes)
	}
}

// parkAfterCleanPass puts a loop where #754's was before LEG-1115: back with
// its author after a clean pass, told of nothing, while the check that
// failed on the older head still runs at the reviewed one.
func (r reviewRun) parkAfterCleanPass(t *testing.T, task string) {
	t.Helper()
	loop := r.loopPhase(t, task)
	loop.Phase, loop.DeliveredPass, loop.ConfirmClean = service.ReviewPhaseWaitingForAuthor, loop.Pass, false
	if err := r.worker.Store.SaveHandoffReview(context.Background(), loop); err != nil {
		t.Fatal(err)
	}
}

// A loop parked so heals once its check passes: the reconciler finds the
// round empty, confirms the clean pass again and approves it once, as
// the same pass (LEG-1115).
func TestALoopParkedWithItsAuthorAfterACleanPassIsApprovedOnceItsCheckPasses(t *testing.T) {
	t.Parallel()
	r, view := cleanPassBesideAnOldCheck(t)
	task := view.Run.TaskID
	r.parkAfterCleanPass(t, task)

	r.worker.ReviewGitHub.SetChecks("ccc333", passingWeb)
	for range 3 {
		r.worker.Clock.Advance(2 * time.Minute)
		r.tick()
	}

	posted := r.worker.ReviewGitHub.Posted()
	if len(posted) != 3 || posted[2].Event != service.ReviewApprove || posted[2].CommitID != "ccc333" {
		t.Fatalf("posted %+v; want one APPROVE at ccc333", posted)
	}
	view = r.show(t, view.Run.ID)
	if confirm := stepsOf(view, "confirm"); len(confirm) == 0 || confirm[0].Status != "succeeded" {
		t.Fatalf("confirm did not finish: %s", stepStates(view))
	}
	if loop := r.loopPhase(t, task); loop.Pass != 2 {
		t.Fatalf("pass %d; the approval is pass 2's", loop.Pass)
	}
	if fixes := r.pageDetails(t, view.Run.ID).Fixes; len(fixes) == 0 || !strings.Contains(fixes[len(fixes)-1].Text, "Pass 2 was clean") {
		t.Fatalf("fixes %+v; want the repair noted", fixes)
	}

	for range 3 {
		r.worker.Clock.Advance(2 * time.Minute)
		r.tick()
	}
	if again := r.worker.ReviewGitHub.Posted(); len(again) != 3 {
		t.Fatalf("posted again: %+v", again[3:])
	}
}

// A parked loop whose head moved is reviewed again, not approved at the old
// head (LEG-1115).
func TestALoopParkedAfterACleanPassWhoseHeadMovedIsReviewedAgain(t *testing.T) {
	t.Parallel()
	r, view := cleanPassBesideAnOldCheck(t)
	task := view.Run.TaskID
	r.parkAfterCleanPass(t, task)

	r.worker.ReviewGitHub.SetChecks("ccc333", passingWeb)
	r.worker.ReviewGitHub.Push(12, "ddd444")
	r.worker.Checkout.Change("ddd444", "greet.go", 3, 5)
	for i := 0; i < 5 && r.loopPhase(t, task).Pass < 3; i++ {
		r.worker.Clock.Advance(2 * time.Minute)
		r.tick()
	}

	if loop := r.loopPhase(t, task); loop.Pass != 3 {
		t.Fatalf("loop %+v; want pass 3 on ddd444", loop)
	}
	for _, p := range r.worker.ReviewGitHub.Posted() {
		if p.Event == service.ReviewApprove {
			t.Fatalf("approved %+v after the head moved", p)
		}
	}
	view = r.show(t, view.Run.ID)
	if confirm := stepsOf(view, "confirm"); len(confirm) == 0 || confirm[0].Status != "succeeded" || stepOutputs(t, confirm[0])["state"] != service.ReviewConfirmMoved {
		t.Fatalf("confirm: %s", stepStates(view))
	}
}

// While its approval waits for a check, the work says so; once nothing
// holds it back and GitHub still has no approval, the work stalls, healing,
// with the reason (LEG-1115).
func TestACleanPassGitHubHasNoApprovalForStallsWithTheReason(t *testing.T) {
	t.Parallel()
	r, _ := cleanPassBesideAnOldCheck(t)
	if got := oneShippingLoop(t, r.shipping(t)).Work; got == nil || got.Reason != "Review pass 2 is clean: not approved on GitHub yet" {
		t.Fatalf("while web runs: work %+v", got)
	}

	r.worker.ReviewGitHub.RefusePosts(100)
	r.worker.ReviewGitHub.SetChecks("ccc333", passingWeb)
	for range 4 {
		r.worker.Clock.Advance(2 * time.Minute)
		r.tick()
	}

	got := oneShippingLoop(t, r.shipping(t)).Work
	if got == nil || got.State != service.WorkStalledHealing ||
		!strings.Contains(got.Reason, "Approved in Legato, not on GitHub: pass 2 was clean at ccc333, but #12 has no approval from legato-reviews there") {
		t.Fatalf("work %+v", got)
	}
}
