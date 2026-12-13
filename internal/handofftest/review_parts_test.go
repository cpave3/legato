package handofftest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// groupPerPR is a Partition that gives each pull request a review part of
// its own.
type groupPerPR struct{}

func (groupPerPR) Partition(_ context.Context, in service.ReviewPartitionInput) (service.ReviewPartition, error) {
	var groups []service.ReviewGroup
	for _, pr := range in.Layers {
		groups = append(groups, service.ReviewGroup{Name: fmt.Sprintf("#%d", pr.Number), PRs: []int{pr.Number}})
	}
	return service.ReviewPartition{Groups: groups}, nil
}

// newPartsRun is a worker whose acme/widget has a stack of two pull
// requests, #21 on main and #22 on #21, reviewed one part per pull
// request; its loop has started pass 1.
func newPartsRun(t *testing.T) (reviewRun, string) {
	t.Helper()
	r := newReviewRun(t, ReviewPassOptions{Runtime: withPartition(groupPerPR{})})
	r.worker.ReviewGitHub.OpenStackedPR(21, "stack/one", "main", "sha21")
	r.worker.ReviewGitHub.OpenStackedPR(22, "stack/two", "stack/one", "sha22")
	view := r.startLoop(t, map[string]string{"repo": "acme/widget", "pr_number": "22"})
	r.tick()
	return r, view.Run.TaskID
}

// partReviewer is the agent reviewing a part.
func (r reviewRun) partReviewer(t *testing.T, task, slot string) *store.AgentSession {
	t.Helper()
	session, err := r.worker.Store.GetAgentSessionInSlot(context.Background(), r.cardOf(t, task), slot)
	if err != nil || session == nil {
		t.Fatalf("no reviewer in %s: %v", slot, err)
	}
	return session
}

func (r reviewRun) submitPart(t *testing.T, task, slot string, sub service.ReviewSubmission) service.ReviewSubmitResult {
	t.Helper()
	result, err := r.worker.Reviews.Submit(context.Background(), r.cardOf(t, task), r.partReviewer(t, task, slot).ExecutionID, sub)
	if err != nil {
		t.Fatalf("submit %s: %v", slot, err)
	}
	r.worker.Settle()
	return result
}

var nit21 = service.SubmittedFinding{PR: 21, Severity: "nit", Title: "Name the constant", Body: "A bare 3 reads as magic."}

var blocking22 = service.SubmittedFinding{PR: 22, Severity: "blocking", Title: "Drops the error", Body: "The write's error is ignored.",
	FailureScenario: "A full disk loses the file silently."}

func TestATwoPartPassPostsOneReviewPerPullRequestWithBothPartsFindings(t *testing.T) {
	t.Parallel()
	r, task := newPartsRun(t)
	ctx := context.Background()

	loop := r.loopPhase(t, task)
	if loop.Phase != service.ReviewPhaseReviewing || loop.Pass != 1 {
		t.Fatalf("loop = %s pass %d", loop.Phase, loop.Pass)
	}
	if r.reviewer(t, task) {
		t.Fatal("a pass of two parts started a reviewer in the reviewer slot")
	}
	one, two := r.partReviewer(t, task, "reviewer-1"), r.partReviewer(t, task, "reviewer-2")
	if one.ExecutionID == two.ExecutionID {
		t.Fatal("the parts share an execution")
	}
	if n, err := r.worker.Store.ReviewPassesInFlight(ctx); err != nil || n != 1 {
		t.Fatalf("in flight = %d, %v; a pass of parts counts once", n, err)
	}
	parts, err := r.worker.Store.ReviewPassParts(ctx, task, 1)
	if err != nil || len(parts) != 2 || !strings.Contains(parts[0].Prompt, "#21") || strings.Contains(parts[0].Prompt, "### #22") {
		t.Fatalf("parts = %+v, %v", parts, err)
	}

	result := r.submitPart(t, task, "reviewer-1", service.ReviewSubmission{Summary: "The bottom is fine.", Findings: []service.SubmittedFinding{nit21}})
	if !strings.Contains(result.Message, "once every part has submitted") || len(r.worker.ReviewGitHub.Posted()) != 0 {
		t.Fatalf("after one part: %q, posted %d", result.Message, len(r.worker.ReviewGitHub.Posted()))
	}
	if _, err := r.worker.Reviews.Submit(ctx, r.cardOf(t, task), one.ExecutionID, service.ReviewSubmission{Summary: "again"}); err == nil {
		t.Fatal("a part submitted twice")
	}
	// A part is held to its own pull requests.
	if _, err := r.worker.Reviews.Submit(ctx, r.cardOf(t, task), two.ExecutionID, service.ReviewSubmission{Summary: "x", Findings: []service.SubmittedFinding{nit21}}); err == nil {
		t.Fatal("part 2 filed a finding on part 1's pull request")
	}
	result = r.submitPart(t, task, "reviewer-2", service.ReviewSubmission{Summary: "The top drops an error.", Findings: []service.SubmittedFinding{blocking22}})
	if result.Verdict != service.VerdictChanges {
		t.Fatalf("verdict = %q", result.Verdict)
	}
	r.tick()

	posted := r.worker.ReviewGitHub.Posted()
	if got := fmt.Sprint(postedEvents(posted)); got != "[#21 APPROVE #22 COMMENT]" {
		t.Fatalf("posted %s", got)
	}
	if !postHasFinding(posted[0], nit21.Title) || !postHasFinding(posted[1], blocking22.Title) {
		t.Fatalf("posts %+v", posted)
	}
	pass, err := r.worker.Store.GetHandoffReviewPass(ctx, task, 1)
	if err != nil || pass.Summary != "### #21\n\nThe bottom is fine.\n\n### #22\n\nThe top drops an error." {
		t.Fatalf("pass = %+v, %v", pass, err)
	}
	manifest := manifestOf(t, *pass)
	if len(manifest.Parts) != 2 || manifest.Parts[1].Slot != "reviewer-2" || manifest.Parts[1].Execution != two.ExecutionID ||
		fmt.Sprint(manifest.Parts[0].PRs) != "[21]" || manifest.Parts[0].Prompt.SHA256 == "" {
		t.Fatalf("manifest parts = %+v", manifest.Parts)
	}
}

func TestKillingOnePartsReviewerRetriesOnlyThatPart(t *testing.T) {
	t.Parallel()
	r, task := newPartsRun(t)
	ctx := context.Background()
	one, two := r.partReviewer(t, task, "reviewer-1"), r.partReviewer(t, task, "reviewer-2")
	r.submitPart(t, task, "reviewer-2", service.ReviewSubmission{Summary: "The top is fine."})

	_ = r.worker.Tmux.Kill("legato-" + r.cardOf(t, task) + "_reviewer-1")
	r.tick()

	again := r.partReviewer(t, task, "reviewer-1")
	if again.ExecutionID == one.ExecutionID {
		t.Fatal("part 1 was not run again")
	}
	parts, _ := r.worker.Store.ReviewPassParts(ctx, task, 1)
	if parts[0].Deaths != 1 || parts[0].ExecutionID != again.ExecutionID || parts[1].State != service.ReviewPassSubmitted || parts[1].ExecutionID != two.ExecutionID {
		t.Fatalf("parts = %+v", parts)
	}
	if loop := r.loopPhase(t, task); loop.Phase != service.ReviewPhaseReviewing || loop.Pass != 1 {
		t.Fatalf("loop = %s pass %d", loop.Phase, loop.Pass)
	}
	r.submitPart(t, task, "reviewer-1", service.ReviewSubmission{Summary: "The bottom is fine."})
	r.tick()
	if got := fmt.Sprint(postedEvents(r.worker.ReviewGitHub.Posted())); got != "[#21 APPROVE #22 APPROVE]" {
		t.Fatalf("posted %s", got)
	}
}

func TestAPartsReviewerKilledTwiceMakesThePassUnable(t *testing.T) {
	t.Parallel()
	r, task := newPartsRun(t)
	card := r.cardOf(t, task)
	_ = r.worker.Tmux.Kill("legato-" + card + "_reviewer-1")
	r.tick()
	_ = r.worker.Tmux.Kill("legato-" + card + "_reviewer-1")
	r.tick()
	loop := r.loopPhase(t, task)
	if loop.Phase != service.ReviewPhaseStuck || !strings.Contains(loop.Reason, "part 1 of pass 1 exited twice") {
		t.Fatalf("loop = %s %q", loop.Phase, loop.Reason)
	}
	if _, err := r.worker.Store.GetAgentSessionInSlot(context.Background(), card, "reviewer-2"); err == nil {
		t.Fatal("part 2's reviewer still runs")
	}
}

// A session in a part's slot that is not the part's reviewer (another
// execution) does not keep the part alive, as it does not in
// partsRunning: the pass stops waiting on it. The slot is taken, so the
// part cannot run again and the pass is unable, naming the part.
func TestAnotherExecutionInAPartsSlotIsNotItsReviewer(t *testing.T) {
	t.Parallel()
	r, task := newPartsRun(t)
	ctx := context.Background()
	parts, err := r.worker.Store.ReviewPassParts(ctx, task, 1)
	if err != nil || len(parts) != 2 {
		t.Fatalf("parts = %+v, %v", parts, err)
	}
	// As a part whose reviewer ended and whose slot another agent took.
	parts[0].ExecutionID = "ex-gone"
	if err := r.worker.Store.UpdateReviewPassPart(ctx, task, 1, parts[0]); err != nil {
		t.Fatal(err)
	}
	r.tick()
	loop := r.loopPhase(t, task)
	if loop.Phase != service.ReviewPhaseStuck || !strings.Contains(loop.Reason, "part 1 could not start again") {
		t.Fatalf("loop = %s %q", loop.Phase, loop.Reason)
	}
}

// failOnce is a Finding post-processor that fails its first run: the
// merge of a pass's parts that cannot be accepted, as a busy database
// would leave it.
type failOnce struct{ ran atomic.Int32 }

func (f *failOnce) Process(_ context.Context, in service.ReviewFindingsInput) (service.ReviewFindingsOutput, error) {
	if f.ran.Add(1) == 1 {
		return service.ReviewFindingsOutput{}, errors.New("the database is busy")
	}
	return service.ReviewFindingsOutput{Findings: in.Findings}, nil
}

// newFailingMergeRun is newPartsRun whose first merge of the parts fails.
func newFailingMergeRun(t *testing.T) (reviewRun, string) {
	t.Helper()
	modules := service.NewReviewModuleRegistry()
	for _, m := range service.BuiltinReviewModules().Modules() {
		if m.Stage == service.ReviewPartitionStage {
			m.Impl = groupPerPR{}
		}
		if err := modules.Register(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := modules.Register(service.ReviewModule{Stage: service.ReviewFindingPostProcessorsStage, Name: "fail-once", Version: 1, Impl: &failOnce{}}); err != nil {
		t.Fatal(err)
	}
	spec := service.LegatoV1ReviewPreset()
	spec.Name = "fails-once"
	spec.Stages[service.ReviewFindingPostProcessorsStage] = []service.ReviewModuleChoice{{Module: "fail-once"}}
	preset, err := modules.Resolve(spec)
	if err != nil {
		t.Fatal(err)
	}
	r := newReviewRun(t, ReviewPassOptions{
		Runtime: func(o service.ReviewPassOptions) service.ReviewPassOptions {
			o.Config, o.Advert = ReviewPassOptions{}.config, ReviewPassOptions{}.advert
			o.ReviewModules = modules
			return o
		},
		Presets: func(context.Context, string) (service.ResolvedReviewPreset, error) { return preset, nil },
	})
	r.worker.ReviewGitHub.OpenStackedPR(21, "stack/one", "main", "sha21")
	r.worker.ReviewGitHub.OpenStackedPR(22, "stack/two", "stack/one", "sha22")
	view := r.startLoop(t, map[string]string{"repo": "acme/widget", "pr_number": "22"})
	r.tick()
	return r, view.Run.TaskID
}

// A merge of the parts that fails leaves the last part's reviewer able to
// submit again, as one reviewer's failed submission does.
func TestTheLastPartSubmitsAgainWhenTheMergeFails(t *testing.T) {
	t.Parallel()
	r, task := newFailingMergeRun(t)
	ctx := context.Background()
	r.submitPart(t, task, "reviewer-1", service.ReviewSubmission{Summary: "The bottom is fine."})
	two := r.partReviewer(t, task, "reviewer-2")
	if _, err := r.worker.Reviews.Submit(ctx, r.cardOf(t, task), two.ExecutionID, service.ReviewSubmission{Summary: "The top is fine."}); err == nil {
		t.Fatal("the merge did not fail")
	}
	parts, err := r.worker.Store.ReviewPassParts(ctx, task, 1)
	if err != nil || parts[1].State != service.ReviewPassReviewing {
		t.Fatalf("after a failed merge, parts = %+v, %v", parts, err)
	}
	result := r.submitPart(t, task, "reviewer-2", service.ReviewSubmission{Summary: "The top is fine."})
	if result.Verdict != service.VerdictClean {
		t.Fatalf("again: %+v", result)
	}
	r.tick()
	if got := fmt.Sprint(postedEvents(r.worker.ReviewGitHub.Posted())); got != "[#21 APPROVE #22 APPROVE]" {
		t.Fatalf("posted %s", got)
	}
}

// A pass whose parts have all submitted but whose merge was never
// accepted is merged by the next tick, not left reviewing.
func TestAPassWhosePartsAllSubmittedIsMergedByTheNextTick(t *testing.T) {
	t.Parallel()
	r, task := newPartsRun(t)
	ctx := context.Background()
	r.submitPart(t, task, "reviewer-1", service.ReviewSubmission{Summary: "The bottom is fine."})
	parts, err := r.worker.Store.ReviewPassParts(ctx, task, 1)
	if err != nil {
		t.Fatal(err)
	}
	// As a merge that failed after the last part's row was saved left it.
	parts[1].State, parts[1].Submission = service.ReviewPassSubmitted, `{"summary":"The top is fine."}`
	if err := r.worker.Store.UpdateReviewPassPart(ctx, task, 1, parts[1]); err != nil {
		t.Fatal(err)
	}
	r.tick()
	r.tick()
	if got := fmt.Sprint(postedEvents(r.worker.ReviewGitHub.Posted())); got != "[#21 APPROVE #22 APPROVE]" {
		t.Fatalf("posted %s", got)
	}
	pass, err := r.worker.Store.GetHandoffReviewPass(ctx, task, 1)
	if err != nil || pass.State == service.ReviewPassReviewing {
		t.Fatalf("pass = %+v, %v", pass, err)
	}
}

// A loop closed by a process that crashed before stopping its reviewers
// has its parts' reviewers stopped by the next tick's sweep.
func TestTheSweepStopsAClosedLoopsPartReviewers(t *testing.T) {
	t.Parallel()
	r, task := newPartsRun(t)
	ctx := context.Background()
	card := r.cardOf(t, task)
	r.partReviewer(t, task, "reviewer-1")
	r.partReviewer(t, task, "reviewer-2")
	loop, err := r.worker.Store.CurrentReviewLoop(ctx, task)
	if err != nil || loop == nil {
		t.Fatalf("loop %v, %v", loop, err)
	}
	// Close's transaction alone, as a crash before its side effects leaves it.
	if _, _, err := r.worker.Store.CloseReviewLoop(ctx, loop.ID, "cancelled", r.worker.Clock.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	r.tick()
	for _, slot := range []string{"reviewer-1", "reviewer-2"} {
		if session, err := r.worker.Store.GetAgentSessionInSlot(ctx, card, slot); err == nil && session != nil && session.Status == "running" {
			t.Errorf("%s still runs", slot)
		}
	}
}

// Each part's reviewer, started in the tick that ends the author's round
// and so before the run's next pass step, is given that step, as the one
// reviewer is.
func TestAPartsReviewerIsAttributedToThePassStep(t *testing.T) {
	t.Parallel()
	r, task := newPartsRun(t)
	r.submitPart(t, task, "reviewer-1", service.ReviewSubmission{Summary: "The bottom is fine."})
	r.submitPart(t, task, "reviewer-2", service.ReviewSubmission{Summary: "The top drops an error.", Findings: []service.SubmittedFinding{blocking22}})
	r.tick()
	r.tick()
	r.worker.ReviewGitHub.Push(22, "sha22b")
	r.tick()
	r.worker.Clock.Advance(3 * time.Minute)
	r.tick()
	if loop := r.loopPhase(t, task); loop.Pass != 2 {
		t.Fatalf("loop = %s pass %d", loop.Phase, loop.Pass)
	}
	for _, slot := range []string{"reviewer-1", "reviewer-2"} {
		span := r.usageNow(t, r.cardOf(t, task), slot)
		if span.Role != store.UsageRoleReviewer || span.Pass != 2 || span.StepPath != "review/1/pass" {
			t.Errorf("%s: span = %+v", slot, span)
		}
	}
}

func postHasFinding(post service.ReviewPost, title string) bool {
	for _, f := range post.Findings {
		if strings.Contains(f.Title, title) {
			return true
		}
	}
	return false
}
