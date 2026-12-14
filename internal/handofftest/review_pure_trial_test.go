package handofftest

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

// Review steps in pure eval trials (LEG-1088): a pure trial of review-loop
// reviews its fixture's pull requests, with every write captured and no
// GitHub request.

// pureWorld is a trial's world: a git repository with main, pr-7 (a.go
// changed), pr-8 on it (b.go changed) and pr-7-fix, the scripted push.
func pureWorld(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lines := func(n int, extra string) string {
		var b strings.Builder
		for i := 1; i <= n; i++ {
			b.WriteString("line\n")
		}
		return b.String() + extra
	}
	git("init", "-q", "-b", "main")
	write("a.go", lines(10, ""))
	write("b.go", lines(10, ""))
	git("add", ".")
	git("commit", "-q", "-m", "base")
	git("checkout", "-q", "-b", "pr-7")
	write("a.go", lines(10, "bug\n"))
	git("commit", "-q", "-am", "pr 7")
	git("checkout", "-q", "-b", "pr-8")
	write("b.go", lines(10, "more\n"))
	git("commit", "-q", "-am", "pr 8")
	git("checkout", "-q", "-b", "pr-7-fix", "pr-7")
	write("a.go", lines(10, "fixed\n"))
	git("commit", "-q", "-am", "fix")
	git("checkout", "-q", "main")
	return dir
}

// startPureReview starts review-loop as a pure trial on a two-pull stacked
// fixture with one scripted push after pass 1, as EvalPure would.
func startPureReview(t *testing.T, r reviewRun, world string) (*store.WorkflowRunView, string) {
	t.Helper()
	ctx := context.Background()
	c := workflowengine.EvalCase{Name: "stack", Fixture: workflowengine.Fixture{Repo: "acme/widget", Ref: "main",
		Pulls: []workflowengine.FixturePull{
			{Number: 7, Title: "Add a", BaseRef: "main", HeadRef: "pr-7"},
			{Number: 8, Title: "Add b", BaseRef: "pr-7", HeadRef: "pr-8"},
		},
		Pushes: []workflowengine.FixturePush{{AfterPass: 1, Pull: 7, HeadRef: "pr-7-fix"}}}}
	e := workflowengine.Eval{Name: "review-stack", Kind: "pure", Subject: workflowengine.EvalSubject{Workflow: workflowengine.ReviewLoopWorkflowName},
		Cases: []workflowengine.EvalCase{c}}
	snapshot, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	trial := store.EvalTrial{ID: "et-review", EvalName: e.Name, EvalJSON: string(snapshot), Mode: store.TrialPure, Status: store.EvalTrialPending,
		CaseName: c.Name, Repeat: 1, WorldDir: world}
	if err := r.worker.Store.InsertEvalTrial(ctx, trial); err != nil {
		t.Fatal(err)
	}
	view, err := r.runs.Workflows.StartEvalRun(ctx, workflowengine.BuiltInReviewLoop(), map[string]string{"repo": "acme/widget", "pr_number": "8"},
		service.EvalRunOptions{TrialMode: store.TrialPure, Recorded: func(runID string) error {
			_, err := r.worker.Store.SetEvalTrialRun(ctx, trial.ID, runID)
			return err
		}})
	if err != nil {
		t.Fatal(err)
	}
	return view, trial.ID
}

func TestAPureTrialOfReviewLoopReviewsItsFixtureCapturingEveryReviewAndCallingNoGitHub(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	r.worker.Checkout.File("a.go", 11)
	r.worker.Checkout.File("b.go", 11)
	calls := r.worker.ReviewGitHub.SeamCalls()
	view, _ := startPureReview(t, r, pureWorld(t))
	if view.Run.Status != "running" {
		t.Fatalf("run %q: %s", view.Run.Status, view.Run.Error)
	}
	runID := view.Run.ID
	r.tick()
	r.tick()
	host := view.Run.TaskID
	rec, err := r.worker.Store.CurrentReviewLoop(context.Background(), host)
	if err != nil || rec == nil {
		t.Fatalf("no loop: %v (run %+v)", err, r.show(t, runID).Run)
	}
	if rec.Repo != service.TrialReviewRepo(runID, "acme/widget") {
		t.Fatalf("the loop names %s", rec.Repo)
	}
	// Pass 1: a blocking finding on each; the scripted push moves #7, whose
	// fix is #8's too.
	r.submit(t, host, service.ReviewSubmission{Summary: "One problem.", Findings: []service.SubmittedFinding{
		{PR: 7, Severity: "blocking", Title: "A bug", Body: "The new line is a bug.", FailureScenario: "a.go ends in bug.",
			Place: &service.ReviewPlace{Path: "a.go", Line: 11}},
		{PR: 8, Severity: "blocking", Title: "Uses the bug", Body: "more builds on #7's bug.", FailureScenario: "b.go relies on a.go's bug.",
			Place: &service.ReviewPlace{Path: "b.go", Line: 11}}}})
	for range 4 {
		r.tick()
	}
	// Pass 2: clean, both findings resolved.
	findings, err := r.worker.Store.ListHandoffReviewFindings(context.Background(), host)
	if err != nil || len(findings) != 2 {
		t.Fatalf("findings %+v (%v)", findings, err)
	}
	var rulings []service.SubmittedRuling
	for _, f := range findings {
		if f.Severity == "blocking" {
			rulings = append(rulings, service.SubmittedRuling{Finding: f.ID, Status: "resolved", Reason: "the bug line is gone"})
		}
	}
	r.submit(t, host, service.ReviewSubmission{Summary: "Fixed.", Rulings: rulings})
	for range 4 {
		r.tick()
	}

	got := r.show(t, runID)
	if got.Run.Status != "succeeded" {
		t.Fatalf("run %q at %s: %s", got.Run.Status, got.Run.CurrentStepID, got.Run.Error)
	}
	var out struct {
		Outcome string `json:"outcome"`
		Passes  int    `json:"passes"`
	}
	if err := json.Unmarshal([]byte(got.Run.OutputsJSON), &out); err != nil || out.Outcome != service.ReviewOutcomeApproved || out.Passes != 2 {
		t.Fatalf("outputs %s (%v)", got.Run.OutputsJSON, err)
	}
	effects, err := r.worker.Store.ListCapturedWorkflowStepEffects(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	reviews := map[string][]int{} // pass step path -> pull requests reviewed
	for _, e := range effects {
		if !strings.HasPrefix(e.Effect, service.ReviewEffectReview+":") {
			continue
		}
		var payload struct {
			PR       int              `json:"pr"`
			Findings []map[string]any `json:"findings"`
		}
		if err := json.Unmarshal([]byte(e.Payload), &payload); err != nil {
			t.Fatal(err)
		}
		reviews[e.Path] = append(reviews[e.Path], payload.PR)
		if e.Path == "review/0/pass" && payload.PR == 7 && (len(payload.Findings) != 1 || !strings.HasPrefix(payload.Findings[0]["title"].(string), "A bug")) {
			t.Fatalf("pass 1's review of #7 captured %s", e.Payload)
		}
	}
	if len(reviews) != 2 || len(reviews["review/0/pass"]) != 2 || len(reviews["review/1/pass"]) != 2 {
		t.Fatalf("captured reviews by step: %v (effects %+v)", reviews, effects)
	}
	if n := r.worker.ReviewGitHub.SeamCalls() - calls; n != 0 {
		t.Fatalf("the trial called GitHub %d times", n)
	}
	if posted := r.worker.ReviewGitHub.Posted(); len(posted) != 0 {
		t.Fatalf("posted %+v", posted)
	}
}

// A scripted push is made whether or not the pass before it approved: a
// case whose pass 1 is clean still has its push reviewed by pass 2, as a
// steward would review a push after an approval.
func TestAPureTrialsPushAfterACleanPassIsReviewedByTheNextPass(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	r.worker.Checkout.File("a.go", 11)
	r.worker.Checkout.File("b.go", 11)
	world := pureWorld(t)
	view, _ := startPureReview(t, r, world)
	runID, host := view.Run.ID, view.Run.TaskID
	r.tick()
	r.tick()
	r.submit(t, host, service.ReviewSubmission{Summary: "Looks right."})
	for range 4 {
		r.tick()
	}
	if got := r.show(t, runID); got.Run.Status != "running" {
		t.Fatalf("after a clean pass 1 the run is %s (%s): the push after it was never reviewed", got.Run.Status, got.Run.OutputsJSON)
	}
	r.submit(t, host, service.ReviewSubmission{Summary: "The fix is fine too."})
	for range 4 {
		r.tick()
	}
	got := r.show(t, runID)
	var out struct {
		Outcome string `json:"outcome"`
		Passes  int    `json:"passes"`
	}
	if err := json.Unmarshal([]byte(got.Run.OutputsJSON), &out); got.Run.Status != "succeeded" || err != nil || out.Outcome != service.ReviewOutcomeApproved || out.Passes != 2 {
		t.Fatalf("run %s, outputs %s (%v); want approved after 2 passes", got.Run.Status, got.Run.OutputsJSON, err)
	}
	pins, err := r.worker.Store.ListHandoffReviewPRs(context.Background(), host, 2)
	if err != nil {
		t.Fatal(err)
	}
	out7, err := exec.Command("git", "-C", world, "rev-parse", "pr-7-fix").Output()
	if err != nil {
		t.Fatal(err)
	}
	fix := strings.TrimSpace(string(out7))
	for _, pin := range pins {
		if pin.Number == 7 && pin.HeadSHA != fix {
			t.Fatalf("pass 2 reviewed #7 at %s, want the pushed head %s", pin.HeadSHA, fix)
		}
	}
}

func TestOnlyATrialsOwnRunOpensALoopOnItsTrialRepository(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	r.worker.Checkout.File("a.go", 11)
	r.worker.Checkout.File("b.go", 11)
	calls := r.worker.ReviewGitHub.SeamCalls()
	trial, _ := startPureReview(t, r, pureWorld(t))
	trialRepo := service.TrialReviewRepo(trial.Run.ID, "acme/widget")

	// A run that is no trial names the trial's repository, or another name
	// under the trial's run: refused, and it reads nothing of the trial's.
	// #9 is no pull the trial's own loop holds.
	for _, repo := range []string{trialRepo, "eval." + trial.Run.ID + "/other"} {
		intruder := r.startLoop(t, map[string]string{"repo": repo, "pr_number": "9"})
		r.tick()
		got := r.show(t, intruder.Run.ID)
		if open := stepOf(t, got, "open"); open.ErrorCode != service.ReviewRefusalTrialRepo {
			t.Fatalf("%s: run %q, open %q (%s): %s", repo, got.Run.Status, open.Status, open.ErrorCode, open.Error)
		}
		if rec, err := r.worker.Store.CurrentReviewLoop(context.Background(), intruder.Run.TaskID); err != nil || rec != nil {
			t.Fatalf("%s: the intruder opened %+v (%v)", repo, rec, err)
		}
	}

	// The trial's own run opens its loop on it.
	r.tick()
	rec, err := r.worker.Store.CurrentReviewLoop(context.Background(), trial.Run.TaskID)
	if err != nil || rec == nil || rec.Repo != trialRepo {
		t.Fatalf("the trial's loop %+v (%v); run %+v", rec, err, r.show(t, trial.Run.ID).Run)
	}
	if n := r.worker.ReviewGitHub.SeamCalls() - calls; n != 0 {
		t.Fatalf("GitHub called %d times", n)
	}
}
