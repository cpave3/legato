package handofftest

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// A push to an approved pull request that only rebases it keeps its
// approval (LEG-1039): no reviewer starts, the approval is carried to the
// new head, and ready and the steward go on. A rebase that changed a patch,
// or a commit added, is reviewed as before, the rebase's range-diff in the
// brief.

// rebasedApproved is an approved, stewarded #12 (approved at bbb222) whose
// author rebased it onto a newer main as ccc333. The steward has read the
// push but not yet acted on it.
func rebasedApproved(t *testing.T, how func(r reviewRun)) (reviewRun, string, int) {
	t.Helper()
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	view := r.stewarded(t, draftStewardInputs)
	spawned := len(r.worker.Tmux.Spawned())
	r.worker.ReviewGitHub.Rebase(12, "ccc333", "main-2")
	how(r)
	r.watchTick()
	r.tick()
	r.tick()
	return r, view.Run.ID, spawned
}

func TestARebaseOnlyPushKeepsTheApprovalWithNoPass(t *testing.T) {
	t.Parallel()
	r, runID, spawned := rebasedApproved(t, func(r reviewRun) { r.worker.Checkout.RebaseOnly("bbb222", "ccc333") })
	ctx := context.Background()
	view := r.show(t, runID)
	task := view.Run.TaskID

	if got := len(r.worker.Tmux.Spawned()); got != spawned {
		t.Fatalf("%d agents started for a rebase only", got-spawned)
	}
	if q := r.worker.Checkout.RebaseQueries(); len(q) == 0 || q[0] != (service.RebaseQuery{OldHead: "bbb222", NewHead: "ccc333", Base: "main-2"}) {
		t.Fatalf("compared %+v", q)
	}
	loop := r.loopPhase(t, task)
	if loop.Phase != service.ReviewPhaseClean {
		t.Fatalf("loop %+v; want it approved", loop)
	}
	rec := r.record(t, view)
	if rec.CleanPass != rec.Pass || rec.Pass != 2 || rec.Reentries != 0 {
		t.Fatalf("clean pass %d of %d, %d re-entries; want pass 2 approved and no re-entry used", rec.CleanPass, rec.Pass, rec.Reentries)
	}
	if layer := r.layerRecord(t, view, 12); layer.CleanHead != "ccc333" {
		t.Fatalf("approved at %s; want ccc333", layer.CleanHead)
	}
	pass, err := r.worker.Store.GetHandoffReviewPass(ctx, task, 2)
	if err != nil || pass.State != service.ReviewPassPosted || pass.ExecutionID != "" ||
		!strings.Contains(pass.Summary, "Rebase only") || !strings.Contains(pass.Summary, "range-diff empty") {
		t.Fatalf("pass 2 %+v, %v; want it recorded as a rebase only, with no reviewer", pass, err)
	}
	// It carries the approved pass's configuration fingerprint too, so a
	// later pass whose baseline it is is not widened for want of one
	// (LEG-1082).
	if approved, _ := r.worker.Store.GetHandoffReviewPass(ctx, task, 1); approved == nil || approved.ConfigFingerprint == nil ||
		pass.ConfigFingerprint == nil || *pass.ConfigFingerprint != *approved.ConfigFingerprint {
		t.Fatalf("pass 2's fingerprint %v; want pass 1's", pass.ConfigFingerprint)
	}
	// GitHub's approval stands: nothing more is posted.
	if posted := r.worker.ReviewGitHub.Posted(); len(posted) != 1 {
		t.Fatalf("posted %+v; want only pass 1's approval", posted)
	}
	// The push made it a draft; the carried approval makes it ready again.
	wantFlips(t, r, "draft 12", "ready 12", "draft 12", "ready 12")
	if view = r.show(t, runID); view.Run.Status != "running" || !r.watching(t, view) {
		t.Fatalf("run %q not watching again: %s", view.Run.Status, stepStates(view))
	}
}

func TestARebaseOnlyPushWhoseApprovalGitHubDismissedIsApprovedAgainWithNoAgent(t *testing.T) {
	t.Parallel()
	r, runID, spawned := rebasedApproved(t, func(r reviewRun) {
		r.worker.Checkout.RebaseOnly("bbb222", "ccc333")
		// Branch protection dismisses stale approvals on a push.
		r.worker.ReviewGitHub.DismissApproval(12)
	})
	if got := len(r.worker.Tmux.Spawned()); got != spawned {
		t.Fatalf("%d agents started for a rebase only", got-spawned)
	}
	posted := r.worker.ReviewGitHub.Posted()
	if len(posted) != 2 {
		t.Fatalf("posted %+v; want the approval posted again", posted)
	}
	again := posted[1]
	if again.Event != service.ReviewApprove || again.CommitID != "ccc333" {
		t.Fatalf("posted %+v; want an APPROVE at ccc333", again)
	}
	for _, want := range []string{"Rebase only", "bbb222", "ccc333"} {
		if !strings.Contains(again.Summary, want) {
			t.Fatalf("the approval's body %q does not say %q", again.Summary, want)
		}
	}
	view := r.show(t, runID)
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Phase != service.ReviewPhaseClean {
		t.Fatalf("loop %+v; want it approved", loop)
	}
	if layer := r.layerRecord(t, view, 12); layer.CleanHead != "ccc333" || layer.ReviewID != 2 {
		t.Fatalf("layer %+v; want it approved at ccc333 by the new review", layer)
	}
}

func TestARebaseThatChangedAPatchStartsAPassWithTheRangeDiff(t *testing.T) {
	// Not parallel: it reads its reviewer's brief file (board-1's).
	r, runID, spawned := rebasedApproved(t, func(r reviewRun) {
		r.worker.Checkout.Rebase("bbb222", "ccc333", service.RebaseComparison{Why: "the patch of 1 of 1 commits changed",
			RangeDiff: "1:  aaa111 ! 1:  ccc333 Greet\n    @@ greet.go\n    -+\treturn \"hi\"\n    ++\treturn \"hello\"\n"})
	})
	view := r.show(t, runID)
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Pass != 2 || loop.Phase != service.ReviewPhaseReviewing {
		t.Fatalf("loop %+v; want pass 2 reviewing", loop)
	}
	spawns := r.worker.Tmux.Spawned()
	if len(spawns) != spawned+1 {
		t.Fatalf("%d agents started; want the reviewer", len(spawns)-spawned)
	}
	brief := briefOf(t, spawns[len(spawns)-1])
	for _, want := range []string{"the patch of 1 of 1 commits changed", "return \"hello\"", "Review only the patches the range-diff shows changed"} {
		if !strings.Contains(brief, want) {
			t.Fatalf("the brief does not say %q: %s", want, brief)
		}
	}
}

func TestAPushThatAddsACommitStartsAPassAsBefore(t *testing.T) {
	t.Parallel()
	r, runID, spawned := rebasedApproved(t, func(r reviewRun) {}) // nothing recorded: new commits
	view := r.show(t, runID)
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Pass != 2 || loop.Phase != service.ReviewPhaseReviewing {
		t.Fatalf("loop %+v; want pass 2 reviewing", loop)
	}
	if got := len(r.worker.Tmux.Spawned()); got != spawned+1 {
		t.Fatalf("%d agents started; want the reviewer", got-spawned)
	}
	if rec := r.record(t, view); rec.Reentries != 1 {
		t.Fatalf("%d re-entries; want 1", rec.Reentries)
	}
}

func TestARestackWhereOnlyTheTopLayerChangedReviewsOnlyTheTopLayer(t *testing.T) {
	// Not parallel: it reads its reviewer's brief file (board-1's).
	r := stewardStack(t)
	r.stewarded(t, map[string]string{"repo": "acme/widget", "pr_number": "23", "agent_author": "true", "steward": "true"})
	spawned := len(r.worker.Tmux.Spawned())

	// main moves on; the author restacks the three layers. Only the top's
	// patch changed (a conflict resolved).
	r.worker.Checkout.RebaseOnly("sha21", "sha21-b")
	r.worker.Checkout.RebaseOnly("sha22", "sha22-b")
	r.worker.Checkout.Rebase("sha23", "sha23-b", service.RebaseComparison{Why: "the patch of 1 of 1 commits changed", RangeDiff: "1:  sha23 ! 1:  sha23-b Top\n"})
	r.worker.ReviewGitHub.Rebase(21, "sha21-b", "main-2")
	r.worker.ReviewGitHub.Rebase(22, "sha22-b", "sha21-b")
	r.worker.ReviewGitHub.Rebase(23, "sha23-b", "sha22-b")
	r.watchTick()
	r.tick()
	r.tick()

	queries := map[string]service.RebaseQuery{}
	for _, q := range r.worker.Checkout.RebaseQueries() {
		queries[q.NewHead] = q
	}
	// Each layer is judged by its own range: the middle one against the
	// bottom's old and new heads.
	if q := queries["sha22-b"]; q != (service.RebaseQuery{OldHead: "sha22", NewHead: "sha22-b", Base: "sha21-b", OldBase: "sha21"}) {
		t.Fatalf("the middle layer was compared as %+v", q)
	}
	spawns := r.worker.Tmux.Spawned()
	if len(spawns) != spawned+1 {
		t.Fatalf("%d agents started; want the reviewer", len(spawns)-spawned)
	}
	brief := briefOf(t, spawns[len(spawns)-1])
	for _, want := range []string{"#21 and #22 only rebased", "do not review them again", "#23: the patch of 1 of 1 commits changed"} {
		if !strings.Contains(brief, want) {
			t.Fatalf("the brief does not say %q: %s", want, brief)
		}
	}
}
