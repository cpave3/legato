package handofftest

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// LEG-777: a steward's re-entry posts a COMMENT, not an APPROVE, on a layer
// whose counted check fails, even when its head did not change, and is
// approved without waiting on the check. Its ready step refuses saying
// why, and runs again by itself once the check settles and the layer's
// APPROVE is posted: at most once per approval.

var passingGo = service.CheckResult{Name: "go", State: service.CheckPassing}

// stewardedStack is a stewarded review-loop with ready on the stack #21,
// #22, whose agent author is board-1's, approved and marked ready at
// sha21 and sha22, its steward watching.
func stewardedStack(t *testing.T, opts ReviewPassOptions, extra map[string]string) (reviewRun, *store.WorkflowRunView) {
	t.Helper()
	r := readyStack(t, opts)
	withBoardAuthor(t, r)
	ctx := context.Background()
	if _, err := service.AddTaskBranches(ctx, r.worker.Store, "board-1", "acme/widget", []string{"stack/one", "stack/two"}); err != nil {
		t.Fatal(err)
	}
	for number, branch := range map[int]string{21: "stack/one", 22: "stack/two"} {
		if err := r.worker.Store.SetTaskBranchPR(ctx, "board-1", "acme/widget", branch, &store.PRMeta{Repo: "acme/widget", Branch: branch, PRNumber: number, State: "OPEN"}); err != nil {
			t.Fatal(err)
		}
	}
	inputs := map[string]string{"repo": "acme/widget", "pr_number": "22", "agent_author": "true", "steward": "true", "ready": "true"}
	for k, v := range extra {
		inputs[k] = v
	}
	view, err := r.runs.StartReviewLoop(ctx, inputs)
	if err != nil {
		t.Fatal(err)
	}
	return r, view
}

// reenterWithFailingBottom pushes the top, fails the bottom's counted check
// at its unchanged head (as ci/stack does while the top rebuilds), and
// reviews the re-entry clean: #21 gets a COMMENT, #22 an APPROVE.
func (r reviewRun) reenterWithFailingBottom(t *testing.T, view *store.WorkflowRunView) {
	t.Helper()
	r.worker.ReviewGitHub.SetChecks("sha21", failingGo)
	r.worker.ReviewGitHub.Push(22, "sha22b")
	r.worker.Checkout.Change("sha22b", "greet.go", 3, 5)
	r.watchTick()
	r.tick()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "#21 is unchanged."})
	r.settle()
	// #22's pass 1 APPROVE still stands on GitHub, so pass 2, which found
	// nothing new in it, keeps it (LEG-1113).
	if got := postedEvents(r.worker.ReviewGitHub.Posted()); strings.Join(got, " ") != "#21 APPROVE #22 APPROVE #21 COMMENT" {
		t.Fatalf("posted %v", got)
	}
}

// pausedReady is the run's ready step paused not_approved_at_heads.
func (r reviewRun) pausedReady(t *testing.T, view *store.WorkflowRunView, path string) store.WorkflowStep {
	t.Helper()
	ready := stepByPath(t, r.show(t, view.Run.ID), path)
	if ready.Status != service.WorkflowStepPaused || ready.ErrorCode != service.ReviewRefusalNotApprovedAtHeads {
		t.Fatalf("%s %q (%s): %s; %s", path, ready.Status, ready.ErrorCode, ready.Error, stepStates(r.show(t, view.Run.ID)))
	}
	return ready
}

func TestAReEntrysFailingCheckOnAnUnchangedLayerRefusesReadyNamingItThenReadiesOnceItSettles(t *testing.T) {
	t.Parallel()
	r, view := stewardedStack(t, ReviewPassOptions{}, nil)
	r.tick()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	r.settle()
	r.reenterWithFailingBottom(t, view)

	ready := r.pausedReady(t, view, "steward/0/ready")
	if !strings.Contains(ready.Error, "#21's counted check go fails at sha21") || strings.Contains(ready.Error, "withheld") {
		t.Fatalf("ready refused with %q", ready.Error)
	}

	r.worker.ReviewGitHub.SetChecks("sha21", passingGo)
	for range 3 {
		r.reconcileTick()
	}
	view = r.show(t, view.Run.ID)
	if ready := stepByPath(t, view, "steward/0/ready"); ready.Status != "succeeded" {
		t.Fatalf("ready %q (%s): %s", ready.Status, ready.ErrorCode, ready.Error)
	}
	if got := postedEvents(r.worker.ReviewGitHub.Posted()); got[len(got)-1] != "#21 APPROVE" {
		t.Fatalf("posted %v; want #21's APPROVE once its check settled", got)
	}
	if fixes := r.fixes(t, view); strings.Count(fixes, "ran the paused ready step again") != 1 || !strings.Contains(fixes, "pass 2") {
		t.Fatalf("fixes:\n%s", fixes)
	}
}

// With a brief and its human gate, the operator worked through the brief of
// these heads: the retry marks them ready, without the operator's Retry.
func TestAGatedStewardsReadyPausedOnAFailingCheckRunsAgainByItself(t *testing.T) {
	t.Parallel()
	r, view := stewardedStack(t, ReviewPassOptions{}, map[string]string{"brief": "true"})
	r.tick()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	r.workBrief(t, view, "One")

	r.worker.ReviewGitHub.SetChecks("sha21", failingGo)
	r.worker.ReviewGitHub.Push(22, "sha22b")
	r.worker.Checkout.Change("sha22b", "greet.go", 3, 5)
	r.watchTick()
	r.tick()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "#21 is unchanged."})
	r.workBrief(t, view, "Two")
	r.pausedReady(t, view, "steward/0/ready")
	readied := len(r.worker.ReviewGitHub.Readied())

	r.worker.ReviewGitHub.SetChecks("sha21", passingGo)
	for range 3 {
		r.reconcileTick()
	}
	view = r.show(t, view.Run.ID)
	if ready := stepByPath(t, view, "steward/0/ready"); ready.Status != "succeeded" || len(r.worker.ReviewGitHub.Readied()) <= readied {
		t.Fatalf("ready %q (%s): %s; readied %v; fixes:\n%s", ready.Status, ready.ErrorCode, ready.Error, r.worker.ReviewGitHub.Readied(), r.fixes(t, view))
	}
	if fixes := r.fixes(t, view); strings.Contains(fixes, "stays yours") {
		t.Fatalf("fixes:\n%s", fixes)
	}
}

// workBrief waits for the briefer, submits a brief of one item titled
// title, and acknowledges it, so the gate lets the run on.
func (r reviewRun) workBrief(t *testing.T, view *store.WorkflowRunView, title string) {
	t.Helper()
	for i := 0; i < 4 && r.briefer(t, view.Run.TaskID) == nil; i++ {
		r.tick()
	}
	item := briefItem(service.BriefKindDecision, title, "q-"+title, 1)
	item.Anchors[0].PR = 22
	result, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Items: []service.SubmittedBriefItem{item}})
	if err != nil {
		t.Fatal(err)
	}
	r.settle()
	r.acknowledge(t, result.BriefID, title)
	r.settle()
}

// A retry the same approval refuses again stays paused: the reconciler runs
// a paused ready step again at most once per approval.
func TestAPausedReadyRunsAgainAtMostOncePerApproval(t *testing.T) {
	t.Parallel()
	// While armed, a hold comes as soon as the reconciler has run the step
	// again: the retried attempt is refused, as when GitHub changes between
	// the reconciler's read and the step's.
	var armed atomic.Bool
	var store_ *store.Store
	retried := func(ctx context.Context, loopID string) bool {
		fixes, _ := store_.ListReviewLoopFixes(ctx, loopID, 10)
		for _, fix := range fixes {
			if strings.Contains(fix.Text, "ran the paused ready step again") {
				return true
			}
		}
		return false
	}
	hold := func(ctx context.Context, loopID string, _ int) bool { return armed.Load() && retried(ctx, loopID) }
	r, view := stewardedStack(t, ReviewPassOptions{HoldApproval: hold}, nil)
	store_ = r.worker.Store
	armed.Store(true)
	r.tick()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	r.settle()
	r.reenterWithFailingBottom(t, view)
	r.pausedReady(t, view, "steward/0/ready")

	r.worker.ReviewGitHub.SetChecks("sha21", passingGo)
	r.settle()
	r.reconcileTick()
	r.settle()
	if ready := r.pausedReady(t, view, "steward/0/ready"); ready.LatestAttempt != 2 || !strings.Contains(ready.Error, "held") {
		t.Fatalf("ready attempt %d: %s", ready.LatestAttempt, ready.Error)
	}

	// The hold goes; the approval is the same one: nothing runs it again.
	armed.Store(false)
	for range 4 {
		r.reconcileTick()
	}
	if ready := r.pausedReady(t, view, "steward/0/ready"); ready.LatestAttempt != 2 {
		t.Fatalf("ran again %d times for one approval", ready.LatestAttempt-1)
	}
}

// The approval the ready check counts is the one whose dismissal counts: an
// earlier APPROVE a later COMMENT left standing, dismissed on GitHub, is no
// approval, even while its replacement cannot be posted.
func TestADismissedApprovalALaterCommentLeftStandingDoesNotMarkReady(t *testing.T) {
	t.Parallel()
	r, view := stewardedStack(t, ReviewPassOptions{}, nil)
	r.tick()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	r.settle()
	r.reenterWithFailingBottom(t, view)
	r.pausedReady(t, view, "steward/0/ready")
	readied := len(r.worker.ReviewGitHub.Readied())

	if id := r.worker.ReviewGitHub.DismissApproval(21); id != 1 {
		t.Fatalf("dismissed review %d; want pass 1's APPROVE of #21", id)
	}
	r.worker.ReviewGitHub.FailPosts(100, false)
	r.worker.ReviewGitHub.SetChecks("sha21", passingGo)
	for range 4 {
		r.watchTick()
		r.reconcileTick()
	}
	if got := r.worker.ReviewGitHub.Readied(); len(got) != readied {
		t.Fatalf("readied %v on a dismissed approval", got)
	}
	if layer := r.layerRecord(t, view, 21); !layer.ApprovalDismissed {
		t.Fatalf("#21's dismissed approval not recorded: %+v", layer)
	}
	if ready := r.pausedReady(t, view, "steward/0/ready"); ready.LatestAttempt != 1 {
		t.Fatalf("ready ran again on a dismissed approval: attempt %d: %s", ready.LatestAttempt, ready.Error)
	}
}
