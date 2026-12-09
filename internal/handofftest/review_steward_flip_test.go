package handofftest

import (
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/service"
)

// The steward and a repository's CI that skips its jobs on a draft must not
// flip an approved pull request between draft and ready for ever (LEG-1038):
// a counted check fails on the approved head, the steward makes it a draft,
// CI skips (or cancels) its jobs on the draft, and that is no result for the
// head. The pull request stays a draft at that head, and its author is told
// which check failed, until a push or a real re-run of the check.

// failingBackend is a counted check that failed at a head, with its run.
var failingBackend = service.CheckResult{Name: "Backend tests", State: service.CheckFailing, Conclusion: "FAILURE",
	URL: "https://github.com/acme/widget/actions/runs/500/job/600", RunID: 600}

func TestACheckSkippedOrCancelledOnTheDraftKeepsItADraftAndTellsTheAuthor(t *testing.T) {
	t.Parallel()
	for name, later := range map[string]service.WatchCheck{
		"skipped":   {Name: "Backend tests", State: service.CheckPassing, Conclusion: "SKIPPED", SuiteID: 2, RunID: 700},
		"cancelled": {Name: "Backend tests", State: service.CheckFailing, Conclusion: "CANCELLED", SuiteID: 2, RunID: 700},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newReviewRun(t, ReviewPassOptions{})
			withBoardAuthor(t, r)
			view := r.stewarded(t, draftStewardInputs)
			r.worker.ReviewGitHub.SetCheckRunDetails(600, "1 test failed", "Tests/Contracts.cs:41: CompletingAPrerequisite_StampsTheUnlock failed")
			r.worker.ReviewGitHub.SetChecks("bbb222", failingBackend)
			r.watchTick()
			wantFlips(t, r, "draft 12", "ready 12", "draft 12")

			// The draft's run: every job skipped, or the run cancelled, at
			// the same head. Nothing is settled.
			r.worker.ReviewGitHub.AddWatchRuns("bbb222", later)
			for range 5 {
				r.watchTick()
			}
			wantFlips(t, r, "draft 12", "ready 12", "draft 12")

			// The author is told once which check failed, where, and what it
			// reported.
			r.worker.Clock.Advance(3 * time.Minute)
			r.tick()
			r.watchTick()
			typed := r.worker.typedTo("legato-board-1")
			if n := strings.Count(typed, "[legato steward] 1 failing check"); n != 1 {
				t.Fatalf("the author was told %d times; typed %q", n, typed)
			}
			for _, want := range []string{"Backend tests: FAILURE on bbb222", failingBackend.URL, "CompletingAPrerequisite_StampsTheUnlock"} {
				if !strings.Contains(typed, want) {
					t.Errorf("the author was not told %q: %q", want, typed)
				}
			}
			if loop := r.loopPhase(t, view.Run.TaskID); loop.Phase != service.ReviewPhaseClean {
				t.Fatalf("loop %+v; want the approval to stand", loop)
			}
		})
	}
}

// A push after the failure is the normal re-entry: a draft already, a new
// pass, then ready once approved at the new head.
func TestAPushAfterACheckFailedReviewsTheNewHeadAndMarksItReady(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	view := r.stewarded(t, draftStewardInputs)
	r.worker.ReviewGitHub.SetChecks("bbb222", failingBackend)
	r.watchTick()
	r.worker.ReviewGitHub.AddWatchRuns("bbb222", service.WatchCheck{Name: "Backend tests", State: service.CheckPassing, Conclusion: "SKIPPED", SuiteID: 2})
	r.watchTick()
	wantFlips(t, r, "draft 12", "ready 12", "draft 12")

	// The push, and its CI on the draft: skipped, which at a head with no
	// other run of the check is no failure.
	r.worker.ReviewGitHub.Push(12, "ccc333")
	r.worker.ReviewGitHub.SetChecks("ccc333", service.CheckResult{Name: "Backend tests", State: service.CheckPassing, Conclusion: "SKIPPED"})
	r.worker.Checkout.Change("ccc333", "greet.go", 3, 5)
	r.watchTick()
	r.tick()
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Pass != 2 {
		t.Fatalf("after the push: loop %+v; want a second pass", loop)
	}
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Fixed."})
	r.tick()
	r.tick()
	r.tick()
	wantFlips(t, r, "draft 12", "ready 12", "draft 12", "ready 12")
}

// A check that fails again each time the steward marks the pull request
// ready at one head (flaky, or failing only when ready) is marked ready
// again twice; the third time the steward stops, the loop is stuck for the
// operator, and Watch again lets it mark it ready once more.
func TestTheStewardMarksAPRReadyAgainAtOneHeadTwiceThenIsStuck(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	view := r.stewarded(t, draftStewardInputs)
	task := view.Run.TaskID
	passing := service.CheckResult{Name: "Backend tests", State: service.CheckPassing, Conclusion: "SUCCESS"}
	flips := []string{"draft 12", "ready 12"}
	for range 2 {
		r.worker.ReviewGitHub.SetChecks("bbb222", failingBackend)
		r.watchTick()
		r.worker.ReviewGitHub.SetChecks("bbb222", passing) // a re-run passes
		r.watchTick()
		r.watchTick()
		flips = append(flips, "draft 12", "ready 12")
		wantFlips(t, r, flips...)
	}

	r.worker.ReviewGitHub.SetChecks("bbb222", failingBackend)
	r.watchTick()
	r.worker.ReviewGitHub.SetChecks("bbb222", passing)
	r.watchTick()
	r.watchTick()
	flips = append(flips, "draft 12")
	wantFlips(t, r, flips...)
	loop := r.loopPhase(t, task)
	if loop.Phase != service.ReviewPhaseStuck || !strings.Contains(loop.Reason, "marked it ready again 2 times at bbb222") {
		t.Fatalf("loop %+v; want it stuck at the ready-again budget", loop)
	}

	if err := r.stewardAct(t, r.show(t, view.Run.ID), "watch_again"); err != nil {
		t.Fatal(err)
	}
	r.watchTick()
	r.watchTick()
	wantFlips(t, r, append(flips, "ready 12")...)
	if loop := r.loopPhase(t, task); loop.Phase != service.ReviewPhaseClean {
		t.Fatalf("after Watch again: loop %+v", loop)
	}
}
