package handofftest

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// LEG-732: what one failed attempt left parked in a review loop, the
// reconciler puts right.

// nativeBridge is an author's native endpoint: what it was told.
type nativeBridge struct {
	mu   sync.Mutex
	told []string
	// down makes it refuse what it is sent.
	down bool
	url  string
}

func newNativeBridge(t *testing.T) *nativeBridge {
	t.Helper()
	b := &nativeBridge{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if req.Method == http.MethodPost {
			body, _ := io.ReadAll(req.Body)
			b.mu.Lock()
			if b.down {
				b.mu.Unlock()
				http.Error(w, "down", http.StatusInternalServerError)
				return
			}
			b.told = append(b.told, string(body))
			b.mu.Unlock()
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte("{}"))
			return
		}
		_, _ = w.Write([]byte(`{"cwd":"/nowhere"}`))
	}))
	t.Cleanup(srv.Close)
	b.url = srv.URL
	return b
}

func (b *nativeBridge) heard(text string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, m := range b.told {
		if strings.Contains(m, text) {
			n++
		}
	}
	return n
}

// bind binds the author's running session to the bridge.
func (r reviewRun) bind(t *testing.T, b *nativeBridge) {
	t.Helper()
	ctx := context.Background()
	session, err := r.worker.Store.GetAgentSessionByTaskID(ctx, "board-1")
	if err != nil {
		t.Fatal(err)
	}
	if bound, err := r.worker.Store.BindNativeEndpointUnlessOff(ctx, session.ID, "author-conversation", b.url); err != nil || !bound {
		t.Fatalf("bind: %v, %v", bound, err)
	}
}

// nativeAuthored is a run loop on #12 whose author agent's native endpoint
// is not bound yet, in pass 1.
func nativeAuthored(t *testing.T) (reviewRun, *store.WorkflowRunView) {
	t.Helper()
	worker := StartWorker(t, WorkerOptions{Name: "erebus", GitHubRepositories: []string{"acme/*"}, ReviewPasses: &ReviewPassOptions{}, NativeAgents: true})
	worker.ReviewGitHub.OpenPR(12, "feature/greeting", "bbb222")
	worker.Checkout.File("greet.go", 30)
	r := reviewRun{worker: worker, runs: StartReviewRuns(t, worker)}
	withBoardAuthor(t, r)
	view := r.startLoop(t, agentAuthored)
	r.tick()
	return r, view
}

// oneFinding posts pass 1 with a blocking finding, and ticks.
func (r reviewRun) oneFinding(t *testing.T, view *store.WorkflowRunView) {
	t.Helper()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "One problem.", Findings: []service.SubmittedFinding{blockingFinding}})
	r.tick()
}

const passOneTold = "Pass 1 has 1 blocking finding"

func TestFeedbackWaitsForAnAuthorThatHasNotBoundYet(t *testing.T) {
	t.Parallel()
	r, view := nativeAuthored(t)
	r.oneFinding(t, view)
	loop := r.loopPhase(t, view.Run.TaskID)
	if loop.Phase != service.ReviewPhaseWaitingForAuthor || loop.AwaySince == "" || !strings.Contains(loop.AwayWhy, "has not bound") {
		t.Fatalf("while unbound: %+v", loop)
	}

	bridge := newNativeBridge(t)
	r.bind(t, bridge)
	r.tick()
	if bridge.heard(passOneTold) != 1 {
		t.Fatalf("told: %v", bridge.told)
	}
	if loop := r.loopPhase(t, view.Run.TaskID); loop.DeliveredPass != 1 || loop.AwaySince != "" || loop.Phase != service.ReviewPhaseWaitingForAuthor {
		t.Fatalf("after it bound: %+v", loop)
	}
	r.worker.Clock.Advance(time.Minute)
	r.tick()
	if bridge.heard(passOneTold) != 1 {
		t.Fatal("told twice")
	}
}

// saveAuthorConversation is what the author's bridge reports, so it can be
// resumed.
func (r reviewRun) saveAuthorConversation(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	session, err := r.worker.Store.GetAgentSessionByTaskID(ctx, "board-1")
	if err != nil {
		t.Fatal(err)
	}
	execution, err := r.worker.Store.GetExecution(ctx, session.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.worker.Store.RecordTaskNativeSession(ctx, "board-1", session.ID, session.ExecutionID, "claude-code", "author-conversation", execution.WorkingDir, bridgeStorage(t, "claude-code")); err != nil {
		t.Fatal(err)
	}
}

// interruptAuthor is a crash that took the author's tmux session.
func (r reviewRun) interruptAuthor(t *testing.T) {
	t.Helper()
	_ = r.worker.Tmux.Kill("legato-board-1")
	n, err := r.worker.Agents.(service.InterruptedAgents).SweepInterruptedAgents(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("interrupted %d, %v", n, err)
	}
}

func (r reviewRun) fixes(t *testing.T, view *store.WorkflowRunView) string {
	t.Helper()
	fixes, err := r.worker.Store.ListReviewLoopFixes(context.Background(), r.record(t, view).ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, f := range fixes {
		texts = append(texts, f.Text)
	}
	return strings.Join(texts, "\n")
}

func TestAnInterruptedAuthorIsResumedThenToldItsFeedback(t *testing.T) {
	t.Parallel()
	r, view := nativeAuthored(t)
	r.saveAuthorConversation(t)
	r.interruptAuthor(t)
	r.oneFinding(t, view)

	spawns := r.worker.Tmux.Spawned()
	if last := spawns[len(spawns)-1]; last.Name != "legato-board-1" || !strings.Contains(strings.Join(last.Env, "\n"), "LEGATO_RESUME_SESSION_ID=author-conversation") {
		t.Fatalf("the author was not resumed: %s", last.Name)
	}
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Phase != service.ReviewPhaseWaitingForAuthor || loop.AwaySince == "" {
		t.Fatalf("while it starts: %+v", loop)
	}
	bridge := newNativeBridge(t)
	r.bind(t, bridge)
	r.tick()
	if bridge.heard(passOneTold) != 1 || r.loopPhase(t, view.Run.TaskID).DeliveredPass != 1 {
		t.Fatalf("told %v", bridge.told)
	}
	if fixes := r.fixes(t, view); !strings.Contains(fixes, "Resumed the author board-1, which had been interrupted") || !strings.Contains(fixes, "Told the author board-1 of its feedback once it came back") {
		t.Fatalf("fixes:\n%s", fixes)
	}
}

func TestAnAuthorInterruptedWhileItFixesIsResumedOnceNotInACircle(t *testing.T) {
	t.Parallel()
	r, view := nativeAuthored(t)
	r.saveAuthorConversation(t)
	r.bind(t, newNativeBridge(t))
	r.oneFinding(t, view)
	if r.loopPhase(t, view.Run.TaskID).DeliveredPass != 1 {
		t.Fatal("not told")
	}
	spawned := len(r.worker.Tmux.Spawned())
	r.interruptAuthor(t)
	r.worker.Clock.Advance(time.Minute)
	r.tick()
	if got := len(r.worker.Tmux.Spawned()); got != spawned+1 {
		t.Fatalf("spawned %d, want one resume", got-spawned)
	}
	r.interruptAuthor(t)
	for range 3 {
		r.worker.Clock.Advance(time.Minute)
		r.tick()
	}
	if got := len(r.worker.Tmux.Spawned()); got != spawned+1 {
		t.Fatalf("resumed %d times within minutes", got-spawned)
	}
}

func TestAnAuthorThatNeverComesBackLeavesTheLoopStuckSayingWhatToDoAndGoesOnOnceItDoes(t *testing.T) {
	t.Parallel()
	r, view := nativeAuthored(t)
	r.oneFinding(t, view)
	r.worker.Clock.Advance(9 * time.Minute)
	r.tick()
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Phase != service.ReviewPhaseWaitingForAuthor {
		t.Fatalf("after 9 minutes: %+v", loop)
	}
	r.worker.Clock.Advance(2 * time.Minute)
	r.tick()
	loop := r.loopPhase(t, view.Run.TaskID)
	if loop.Phase != service.ReviewPhaseStuck || !strings.Contains(loop.Reason, "could not be told of its feedback within 10m") ||
		!strings.Contains(loop.Reason, "has not bound") || !strings.Contains(loop.Reason, "Start or resume board-1's agent") {
		t.Fatalf("after 11 minutes: %+v", loop)
	}
	r.worker.Clock.Advance(time.Minute)
	r.tick()
	if again := r.loopPhase(t, view.Run.TaskID); again.Phase != service.ReviewPhaseStuck || again.Reason != loop.Reason {
		t.Fatalf("still away: %+v", again)
	}

	bridge := newNativeBridge(t)
	r.bind(t, bridge)
	r.worker.Clock.Advance(time.Minute)
	r.tick()
	if bridge.heard(passOneTold) != 1 {
		t.Fatalf("told %v", bridge.told)
	}
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Phase != service.ReviewPhaseWaitingForAuthor || loop.DeliveredPass != 1 || loop.Reason != "" {
		t.Fatalf("after it came back: %+v", loop)
	}
	if fixes := r.fixes(t, view); !strings.Contains(fixes, "no longer stuck") {
		t.Fatalf("fixes:\n%s", fixes)
	}
}

// As code-analyzer#4 was left by a Legato from before the reconciler.
func TestALoopAnOlderLegatoLeftStuckOnDeliveryGoesOn(t *testing.T) {
	t.Parallel()
	r, view := nativeAuthored(t)
	r.oneFinding(t, view)
	loop := r.loopPhase(t, view.Run.TaskID)
	loop.Phase, loop.Reason = service.ReviewPhaseStuck, "the author could not be told of its feedback: Agent board-1 has not bound its native endpoint; message was not typed into the starting terminal"
	loop.AwaySince, loop.AwayWhy = "", ""
	if err := r.worker.Store.SaveHandoffReview(context.Background(), loop); err != nil {
		t.Fatal(err)
	}
	bridge := newNativeBridge(t)
	r.bind(t, bridge)
	r.worker.Clock.Advance(time.Minute)
	r.tick()
	if got := r.loopPhase(t, view.Run.TaskID); bridge.heard(passOneTold) != 1 || got.Phase != service.ReviewPhaseWaitingForAuthor {
		t.Fatalf("told %v, loop %+v", bridge.told, got)
	}
}

func TestALoopStuckOnItsPassLimitStaysStuck(t *testing.T) {
	t.Parallel()
	r, view := nativeAuthored(t)
	r.bind(t, newNativeBridge(t))
	r.oneFinding(t, view)
	loop := r.loopPhase(t, view.Run.TaskID)
	loop.Phase, loop.Reason = service.ReviewPhaseStuck, "not approved after 3 passes"
	if err := r.worker.Store.SaveHandoffReview(context.Background(), loop); err != nil {
		t.Fatal(err)
	}
	r.worker.Clock.Advance(time.Minute)
	r.tick()
	if got := r.loopPhase(t, view.Run.TaskID); got.Phase != service.ReviewPhaseStuck {
		t.Fatalf("loop %+v", got)
	}
}

// Feedback pending when Legato stops is delivered after the author rebinds,
// and the wait starts again: the restart is what took the author away.
func TestFeedbackPendingAcrossARestartIsDeliveredOnceTheAuthorRebinds(t *testing.T) {
	t.Parallel()
	r, view := nativeAuthored(t)
	r.oneFinding(t, view)
	r.worker.Clock.Advance(time.Hour)
	r.worker.Restart()
	r.runs = r.worker.ReviewRuns
	r.tick()
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Phase != service.ReviewPhaseWaitingForAuthor || loop.AwaySince == "" {
		t.Fatalf("after the restart: %+v", loop)
	}
	bridge := newNativeBridge(t)
	r.bind(t, bridge)
	r.tick()
	if got := r.loopPhase(t, view.Run.TaskID); bridge.heard(passOneTold) != 1 || got.DeliveredPass != 1 {
		t.Fatalf("told %v, loop %+v", bridge.told, got)
	}
}

func TestAWaitForTheAuthorIsShownOnTheRunPageAndShippingAndNeedsNoOperator(t *testing.T) {
	t.Parallel()
	r, view := nativeAuthored(t)
	r.oneFinding(t, view)
	r.worker.Clock.Advance(5 * time.Minute)
	r.tick()
	row := oneShippingLoop(t, r.shipping(t))
	if row.Phase != service.ShippingAuthorAway || row.NeedsYou || !strings.HasPrefix(row.Summary, "Waiting for the author to come back") || row.AuthorAway == nil || !strings.Contains(row.AuthorAway.Why, "has not bound") {
		t.Fatalf("shipping: %+v", row)
	}
	block := r.worker.Reviews.ReviewBlock(context.Background(), view.Run.TaskID)
	if block.WaitingOn != service.ReviewWaitingOnAuthorReturn || !strings.HasPrefix(block.Summary(), "Waiting for the author to come back") {
		t.Fatalf("card: %+v: %s", block, block.Summary())
	}
	// Another process on the same database says the same.
	other := oneShippingLoop(t, r.otherShipping(t))
	if other.Phase != service.ShippingAuthorAway {
		t.Fatalf("other process: %q", other.Phase)
	}
	r.bind(t, newNativeBridge(t))
	r.tick()
	row = oneShippingLoop(t, r.shipping(t))
	if row.Phase != service.ShippingChangesRequested || row.AuthorAway != nil || len(row.Fixes) != 1 || !strings.Contains(row.Fixes[0].Text, "once it came back") {
		t.Fatalf("after: %+v", row)
	}
}

func (r reviewRun) otherShipping(t *testing.T) service.ShippingView {
	t.Helper()
	view, err := r.runs.OtherProcess().Caller.Shipping(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return view
}

// oldReviewLoop is the built-in review-loop as a run started before its
// ready step sent a moved head back to review (LEG-729): ready only fails.
func oldReviewLoop(brief string) string {
	return `schema_version: 2
name: old-review-loop
title: Old review loop
steps:
  - id: open
    title: Open
    type: github.pr.review.open
    with: {repo: acme/widget, pr_number: 12, scope: pr, ready: true` + brief + `}
  - id: review
    title: Review
    loop: {repeat: true, max: 20, until: {field: loop.last.state, in: [approved, closed, stuck]}, on_failure: fail}
    outputs:
      state: {type: string, value: "${{ steps.confirm.outputs.state ?? steps.pass.outputs.state }}"}
    steps:
      - {id: pass, title: Pass, type: github.pr.review.pass, with: {loop: "${{ steps.open.outputs.loop_id }}"}}
      - {id: confirm, title: Confirm, if: {field: steps.pass.outputs.verdict, equals: clean}, type: github.pr.review.confirm, with: {loop: "${{ steps.open.outputs.loop_id }}"}}
      - {id: brief, title: Brief, if: {all: [{field: steps.open.outputs.brief, equals: true}, {field: steps.confirm.outputs.state, equals: approved}]}, type: github.pr.review.brief, with: {loop: "${{ steps.open.outputs.loop_id }}"}}
      - {id: gate, title: Gate, if: {all: [{field: steps.open.outputs.human_gate, equals: ready}, {field: steps.brief.outputs.nothing_needed, equals: false}]}, type: github.pr.review.wait, with: {loop: "${{ steps.open.outputs.loop_id }}", mode: brief}}
  - {id: ready, title: Ready, on_failure: pause, type: github.pr.ready, with: {loop: "${{ steps.open.outputs.loop_id }}"}}
  - {id: close, title: Close, type: github.pr.review.close, with: {loop: "${{ steps.open.outputs.loop_id }}"}}
`
}

// pausedAtReady is such a run whose ready step a push after the approval
// paused.
func pausedAtReady(t *testing.T) (reviewRun, *store.WorkflowRunView) {
	t.Helper()
	r := newReviewRun(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.Draft(12, true)
	view, err := r.runs.StartFile(context.Background(), oldReviewLoop(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	r.tick()
	// The push lands after the heads are confirmed and before ready reads
	// them.
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	if rec := r.record(t, view); rec.ConfirmedAt == "" {
		t.Fatalf("not confirmed: %+v", rec)
	}
	r.worker.ReviewGitHub.Push(12, "ccc333")
	for range 4 {
		r.tick()
	}
	view = r.show(t, view.Run.ID)
	if s := stepOf(t, view, "ready"); s.Status != service.WorkflowStepPaused || s.ErrorCode != service.ReviewRefusalNotApprovedAtHeads {
		t.Fatalf("ready %q (%s): %s", s.Status, s.ErrorCode, stepStates(view))
	}
	return r, view
}

func (r reviewRun) reconcileTick() {
	r.worker.Clock.Advance(61 * time.Second)
	r.tick()
}

func TestAnOldRunsReadyPauseOnAMovedHeadGoesBackForAPassAndReadiesOnceApproved(t *testing.T) {
	t.Parallel()
	r, view := pausedAtReady(t)
	r.reconcileTick()
	r.tick()
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Phase != service.ReviewPhaseReviewing || loop.Pass != 2 {
		t.Fatalf("no pass 2 at the new head: %+v", loop)
	}
	if got := len(r.worker.ReviewGitHub.Readied()); got != 0 {
		t.Fatal("marked ready unreviewed")
	}
	if d, ok := r.show(t, view.Run.ID).Details["ready"].(service.ReviewRunDetails); !ok || len(d.Fixes) != 1 || !strings.Contains(d.Fixes[0].Text, "sent back for pass 2") {
		t.Fatalf("the paused step's details: %+v", r.show(t, view.Run.ID).Details["ready"])
	}
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Still right."})
	r.tick()
	r.reconcileTick()
	r.tick()
	view = r.show(t, view.Run.ID)
	if view.Run.Status != "succeeded" || len(r.worker.ReviewGitHub.Readied()) != 1 {
		t.Fatalf("run %q, readied %v: %s", view.Run.Status, r.worker.ReviewGitHub.Readied(), stepStates(view))
	}
	if fixes := r.fixes(t, view); !strings.Contains(fixes, "#12 moved to ccc333 after the approval at bbb222") || !strings.Contains(fixes, "ran the paused ready step again") {
		t.Fatalf("fixes:\n%s", fixes)
	}
}

// A brief the operator worked through is about the earlier head: it is stale
// (a flag would interrupt the new pass), the new head is reviewed, and
// marking it ready stays theirs.
func TestAGatedOldRunIsReviewedAgainItsBriefStaleAndItsReadyTheOperators(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.Draft(12, true)
	view, err := r.runs.StartFile(context.Background(), oldReviewLoop(", brief: true, human_gate: ready"), nil)
	if err != nil {
		t.Fatal(err)
	}
	r.tick()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	for i := 0; i < 4 && r.briefer(t, view.Run.TaskID) == nil; i++ {
		r.tick()
	}
	brief := r.oneItemBrief(t, view)
	r.acknowledge(t, brief, "One")
	r.worker.ReviewGitHub.Push(12, "ccc333")
	for range 4 {
		r.tick()
	}
	if s := stepOf(t, r.show(t, view.Run.ID), "ready"); s.Status != service.WorkflowStepPaused || s.ErrorCode != service.ReviewRefusalNotApprovedAtHeads {
		t.Fatalf("ready %q (%s): %s", s.Status, s.ErrorCode, stepStates(r.show(t, view.Run.ID)))
	}

	r.reconcileTick()
	r.tick()
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Pass != 2 || loop.Phase != service.ReviewPhaseReviewing {
		t.Fatalf("no pass 2: %+v", loop)
	}
	r.refusesStale(t, view, brief)
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Still right."})
	r.tick()
	for range 3 {
		r.reconcileTick()
	}
	if s := stepOf(t, r.show(t, view.Run.ID), "ready"); s.Status != service.WorkflowStepPaused || len(r.worker.ReviewGitHub.Readied()) != 0 {
		t.Fatalf("ready %q, readied %v", s.Status, r.worker.ReviewGitHub.Readied())
	}
	if fixes := r.fixes(t, view); strings.Count(fixes, "stays yours") != 1 {
		t.Fatalf("fixes:\n%s", fixes)
	}
}

// not_approved_at_heads is also a withheld approval's code: no head moved,
// so nothing is sent back and nothing retried.
func TestAReadyPausedOnAWithheldApprovalStaysPaused(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.Draft(12, true)
	r.worker.ReviewGitHub.SetAuthor(12, "stranger", "NONE")
	view, err := r.runs.StartFile(context.Background(), oldReviewLoop(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	r.tick()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	for range 4 {
		r.reconcileTick()
	}
	view = r.show(t, view.Run.ID)
	if s := stepOf(t, view, "ready"); s.Status != service.WorkflowStepPaused || s.LatestAttempt != 1 {
		t.Fatalf("ready %q, attempt %d: %s", s.Status, s.LatestAttempt, stepStates(view))
	}
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Pass != 1 || loop.Phase != service.ReviewPhaseClean || r.fixes(t, view) != "" {
		t.Fatalf("loop %+v, fixes %s", loop, r.fixes(t, view))
	}
}

// A steward's item waits for the author as a finding does; a watch stuck on
// it goes back to watching the same approval.
func TestAStewardsItemWaitsForTheAuthorAndAStuckWatchGoesBackToWatching(t *testing.T) {
	t.Parallel()
	worker := StartWorker(t, WorkerOptions{Name: "erebus", GitHubRepositories: []string{"acme/*"}, ReviewPasses: &ReviewPassOptions{}, NativeAgents: true})
	worker.ReviewGitHub.OpenPR(12, "feature/greeting", "bbb222")
	worker.Checkout.File("greet.go", 30)
	r := reviewRun{worker: worker, runs: StartReviewRuns(t, worker)}
	withBoardAuthor(t, r)
	view := r.stewarded(t, map[string]string{"repo": "acme/widget", "pr_number": "12", "agent_author": "true", "steward": "true"})
	r.worker.ReviewGitHub.SetMergeable(12, "CONFLICTING", "DIRTY")
	r.watchTick()
	r.worker.Clock.Advance(3 * time.Minute) // the quiet time
	r.watchTick()
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Phase != service.ReviewPhaseClean || loop.AwaySince == "" {
		t.Fatalf("while away: %+v", loop)
	}
	for range 10 {
		r.watchTick()
	}
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Phase != service.ReviewPhaseStuck {
		t.Fatalf("after the wait: %+v", loop)
	}
	bridge := newNativeBridge(t)
	r.bind(t, bridge)
	r.watchTick()
	loop := r.loopPhase(t, view.Run.TaskID)
	if bridge.heard("1 mergeability problem") != 1 || loop.Phase != service.ReviewPhaseClean || loop.ConfirmedAt == "" || loop.CleanPass != loop.Pass {
		t.Fatalf("told %v, loop %+v", bridge.told, loop)
	}
	if row := oneShippingLoop(t, r.shipping(t)); row.Phase != service.ShippingWatching {
		t.Fatalf("shipping %q", row.Phase)
	}
}

// What the author was to be told can go away while it is: an item answered,
// a conflict resolved. The loop then waits for nobody.
func TestAWaitForTheAuthorEndsOnceNothingIsLeftToTellIt(t *testing.T) {
	t.Parallel()
	worker := StartWorker(t, WorkerOptions{Name: "erebus", GitHubRepositories: []string{"acme/*"}, ReviewPasses: &ReviewPassOptions{}, NativeAgents: true})
	worker.ReviewGitHub.OpenPR(12, "feature/greeting", "bbb222")
	worker.Checkout.File("greet.go", 30)
	r := reviewRun{worker: worker, runs: StartReviewRuns(t, worker)}
	withBoardAuthor(t, r)
	view := r.stewarded(t, map[string]string{"repo": "acme/widget", "pr_number": "12", "agent_author": "true", "steward": "true"})
	r.worker.ReviewGitHub.SetMergeable(12, "CONFLICTING", "DIRTY")
	r.watchTick()
	r.worker.Clock.Advance(3 * time.Minute)
	r.watchTick()
	if loop := r.loopPhase(t, view.Run.TaskID); loop.AwaySince == "" {
		t.Fatalf("while away: %+v", loop)
	}
	r.worker.ReviewGitHub.SetMergeable(12, "MERGEABLE", "CLEAN")
	r.watchTick()
	r.tick()
	if loop := r.loopPhase(t, view.Run.TaskID); loop.AwaySince != "" || loop.Phase != service.ReviewPhaseClean {
		t.Fatalf("after: %+v", loop)
	}
}

// A handed-off card's author the worker's restart took is resumed as its
// handoff resumes it, to hear its feedback.
func TestAnInterruptedHandedOffAuthorIsResumedThenToldItsFeedback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := newReviewedOn(t, WorkerOptions{ReviewPasses: &ReviewPassOptions{}, NativeAgents: true}, nil)
	first, err := r.worker.Store.GetAgentSessionByTaskID(ctx, r.card)
	if err != nil {
		t.Fatal(err)
	}
	clone := r.worker.Tmux.Spawned()[0].WorkDir
	if _, err := r.worker.Store.RecordTaskNativeSession(ctx, r.card, first.ID, first.ExecutionID, "claude-code", "author-conversation", clone, bridgeStorage(t, "claude-code")); err != nil {
		t.Fatal(err)
	}
	r.finish(t)
	_ = r.worker.Tmux.Kill("legato-" + r.card)
	if n, err := r.worker.Agents.(service.InterruptedAgents).SweepInterruptedAgents(ctx); err != nil || n != 1 {
		t.Fatalf("interrupted %d, %v", n, err)
	}
	finding := blockingFinding
	finding.PR, finding.Place = 7, &service.ReviewPlace{Path: "login.go", Line: 4}
	if _, err := r.submit(t, service.ReviewSubmission{Summary: "One problem.", Findings: []service.SubmittedFinding{finding}}); err != nil {
		t.Fatal(err)
	}
	r.tick()
	session, err := r.worker.Store.GetAgentSessionByTaskID(ctx, r.card)
	if err != nil || session.ExecutionID == first.ExecutionID || !session.Sandboxed {
		t.Fatalf("not resumed: %+v, %v", session, err)
	}
	bridge := newNativeBridge(t)
	if bound, err := r.worker.Store.BindNativeEndpointUnlessOff(ctx, session.ID, "author-conversation", bridge.url); err != nil || !bound {
		t.Fatalf("bind: %v, %v", bound, err)
	}
	r.tick()
	if bridge.heard(passOneTold) != 1 || r.loop(t).DeliveredPass != 1 {
		t.Fatalf("told %v, loop %+v", bridge.told, r.loop(t))
	}
}

// A bound author whose bridge refuses what it is sent leaves a stuck loop
// stuck: it goes on once the author was told, not before.
func TestAStuckLoopWhoseAuthorRefusesTheMessageStaysStuck(t *testing.T) {
	t.Parallel()
	r, view := nativeAuthored(t)
	bridge := newNativeBridge(t)
	bridge.down = true
	r.bind(t, bridge)
	r.oneFinding(t, view)
	r.worker.Clock.Advance(11 * time.Minute)
	r.tick()
	stuck := r.loopPhase(t, view.Run.TaskID)
	if stuck.Phase != service.ReviewPhaseStuck {
		t.Fatalf("after the wait: %+v", stuck)
	}
	r.reconcileTick()
	if got := r.loopPhase(t, view.Run.TaskID); got.Phase != service.ReviewPhaseStuck || got.AwaySince != "" || got.DeliveredPass != 0 {
		t.Fatalf("refused again: %+v", got)
	}
	bridge.mu.Lock()
	bridge.down = false
	bridge.mu.Unlock()
	r.reconcileTick()
	if got := r.loopPhase(t, view.Run.TaskID); got.Phase != service.ReviewPhaseWaitingForAuthor || bridge.heard(passOneTold) != 1 {
		t.Fatalf("told %v, loop %+v", bridge.told, got)
	}
}

// A loop stuck while its author fixes flagged work after an approval goes
// back to its author, never to the approval.
func TestAStuckLoopGoesOnInThePhaseItWasIn(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	view := r.stewarded(t, map[string]string{"repo": "acme/widget", "pr_number": "12", "agent_author": "true", "steward": "true"})
	loop := r.loopPhase(t, view.Run.TaskID)
	loop.Phase, loop.Reason = service.ReviewPhaseStuck, "the author could not be told of its feedback within 10m: it was away"
	loop.StuckFrom = service.ReviewPhaseWaitingForAuthor
	if err := r.worker.Store.SaveHandoffReview(context.Background(), loop); err != nil {
		t.Fatal(err)
	}
	// Its author is at work: it is told once its turn ends, so the loop
	// stays in the phase it goes back to.
	r.authorActivity(t, store.ActivityWorking)
	r.reconcileTick()
	if got := r.loopPhase(t, view.Run.TaskID); got.Phase != service.ReviewPhaseWaitingForAuthor || got.StuckFrom != "" {
		t.Fatalf("loop %+v", got)
	}
}

// The line that tells an author to push before review waits for it too.
func TestThePushReminderWaitsForTheAuthor(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := newReviewedOn(t, WorkerOptions{ReviewPasses: &ReviewPassOptions{}, NativeAgents: true}, nil)
	r.worker.Checkout.Dirty(true)
	r.finish(t)
	if loop := r.loop(t); loop.Phase != service.ReviewPhaseReady || loop.AwaySince == "" || loop.Mismatches != 0 {
		t.Fatalf("while away: %+v", loop)
	}
	if block := r.worker.Reviews.ReviewBlock(ctx, r.card); block.WaitingOn != service.ReviewWaitingOnAuthorReturn {
		t.Fatalf("card: %+v", block)
	}
	session, err := r.worker.Store.GetAgentSessionByTaskID(ctx, r.card)
	if err != nil {
		t.Fatal(err)
	}
	bridge := newNativeBridge(t)
	if bound, err := r.worker.Store.BindNativeEndpointUnlessOff(ctx, session.ID, "author-conversation", bridge.url); err != nil || !bound {
		t.Fatalf("bind: %v, %v", bound, err)
	}
	r.tick()
	if loop := r.loop(t); bridge.heard("Push or discard before review") != 1 || loop.Mismatches != 1 || loop.AwaySince != "" {
		t.Fatalf("told %v, loop %+v", bridge.told, loop)
	}
}

// code-analyzer#4 (rl-fa65fd09514b): stuck at pass 1 by an older Legato, its
// author has since pushed and answered everything, though nobody told it.
func answeredWhileStuck(t *testing.T) (reviewRun, *store.WorkflowRunView) {
	t.Helper()
	ctx := context.Background()
	r, view := nativeAuthored(t)
	r.oneFinding(t, view)
	loop := r.loopPhase(t, view.Run.TaskID)
	loop.Phase, loop.Reason = service.ReviewPhaseStuck, "the author could not be told of its feedback: Agent board-1 has not bound its native endpoint; message was not typed into the starting terminal"
	loop.AwaySince, loop.AwayWhy = "", ""
	if err := r.worker.Store.SaveHandoffReview(ctx, loop); err != nil {
		t.Fatal(err)
	}
	findings, err := r.worker.Store.ListHandoffReviewFindings(ctx, view.Run.TaskID)
	if err != nil || len(findings) != 1 {
		t.Fatalf("findings %+v, %v", findings, err)
	}
	if err := service.AnswerReviewItem(ctx, r.worker.Store, "board-1", findings[0].ID, service.AnswerFixed, "guarded", r.worker.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	r.worker.ReviewGitHub.Push(12, "39bd56f")
	return r, view
}

func TestAStuckLoopWhoseAuthorAnsweredEverythingGoesOnToItsNextPassUntold(t *testing.T) {
	t.Parallel()
	r, view := answeredWhileStuck(t)
	// Its author need not even run: there is nothing left to tell it.
	_ = r.worker.Tmux.Kill("legato-board-1")
	r.reconcileTick()
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Pass != 2 || loop.Phase != service.ReviewPhaseReviewing || loop.Reason != "" {
		t.Fatalf("no pass 2: %+v", loop)
	}
	if fixes := r.fixes(t, view); !strings.Contains(fixes, "answered everything") {
		t.Fatalf("fixes:\n%s", fixes)
	}
}

// POST /api/workflow-runs/{run}/steps/{step}/another-pass, for the step that
// waits and for the loop it is in.
func TestAnotherPassWorksOnAStuckReviewLoopRun(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"review", "review/0/author"} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			r, view := answeredWhileStuck(t)
			if err := r.runs.Caller.AnotherPass(ctx, view.Run.ID, "open"); err == nil {
				t.Fatal("another pass on a step that is over")
			}
			if err := r.runs.Caller.AnotherPass(ctx, view.Run.ID, step); err != nil {
				t.Fatalf("%v: %s", err, stepStates(r.show(t, view.Run.ID)))
			}
			r.tick()
			if loop := r.loopPhase(t, view.Run.TaskID); loop.Pass != 2 || loop.Phase != service.ReviewPhaseReviewing {
				t.Fatalf("no pass 2: %+v", loop)
			}
		})
	}
}

// A resumed author whose process ends before it binds is dead, not
// interrupted (no startup sweep sees it), and is not started again on every
// tick either.
func TestAResumedAuthorThatDiesBeforeItBindsIsNotRestartedInACircle(t *testing.T) {
	t.Parallel()
	for _, gone := range []string{"interrupted", "dead"} {
		t.Run("first "+gone, func(t *testing.T) {
			t.Parallel()
			r, view := nativeAuthored(t)
			r.saveAuthorConversation(t)
			if gone == "interrupted" {
				r.interruptAuthor(t)
			} else {
				_ = r.worker.Tmux.Kill("legato-board-1")
			}
			resumes := func() int {
				n := 0
				for _, s := range r.worker.Tmux.Spawned() {
					if s.Name == "legato-board-1" && strings.Contains(strings.Join(s.Env, "\n"), "LEGATO_RESUME_SESSION_ID=author-conversation") {
						n++
					}
				}
				return n
			}
			r.oneFinding(t, view)
			if got := resumes(); got != 1 {
				t.Fatalf("resumed %d times, want once", got)
			}
			_ = r.worker.Tmux.Kill("legato-board-1")
			for range 5 {
				r.worker.Clock.Advance(15 * time.Second)
				r.tick()
			}
			if got := resumes(); got != 1 {
				t.Fatalf("resumed %d times within two minutes", got)
			}
			if loop := r.loopPhase(t, view.Run.TaskID); loop.Phase != service.ReviewPhaseWaitingForAuthor || !strings.Contains(loop.AwayWhy, "was resumed at") {
				t.Fatalf("loop %+v", loop)
			}
			// Once the cooldown is over it is tried again, before the wait
			// makes the loop stuck.
			r.worker.Clock.Advance(10 * time.Minute)
			r.tick()
			if got := resumes(); got != 2 {
				t.Fatalf("resumed %d times after the cooldown, want twice", got)
			}
		})
	}
}
