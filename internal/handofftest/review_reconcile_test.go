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
