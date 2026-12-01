package handofftest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

func TestAStuckReviewAsksAndAnotherPassRunsIt(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	attention := attentionOf(t, r.main)
	r.main.StartConnections()
	ctx := context.Background()
	r.finish(t)
	r.worker.Clock.Advance(46 * time.Minute)
	r.tick()

	// A worker that sends no state of its own: the main says where it asks,
	// and its row on the board, which that opens, why.
	item := attention.eventuallyItem(t, service.AttentionSignalWorkAway)
	if item.TaskID != r.taskID || opens(t, item) != "/board?highlight_task="+r.taskID {
		t.Fatalf("item %+v", item)
	}
	if review := r.away(t).Review; !strings.Contains(review.Reason, "ran past") {
		t.Fatalf("review %+v", review)
	}

	// Message the author needs its text, and Recall brings it home: below and
	// in review_ways_out_test.go, as Return as is.
	if err := r.main.Handoffs.MessageAuthor(ctx, r.taskID, " "); err == nil {
		t.Fatal("Message the author takes no text")
	}
	if err := r.main.Handoffs.MessageAuthor(ctx, r.taskID, "Look at the second finding"); err != nil {
		t.Fatal(err)
	}
	if typed := r.worker.typedTo("legato-" + r.card); !strings.Contains(typed, "Look at the second finding") {
		t.Fatalf("typed to the author: %q", typed)
	}

	if err := r.main.Handoffs.AnotherPass(ctx, r.taskID); err != nil {
		t.Fatal(err)
	}
	r.tick()
	if loop := r.loop(t); loop.Phase != service.ReviewPhaseReviewing || loop.Pass != 2 {
		t.Fatalf("after Run another pass: %+v", loop)
	}
	if _, err := r.submit(t, service.ReviewSubmission{Summary: "Good."}); err != nil {
		t.Fatal(err)
	}
	if r.handoffState(t) != "done" {
		t.Fatalf("handoff %s", r.handoffState(t))
	}
	eventually(t, "the item goes", func() bool {
		for _, i := range attention.handoffItems(t) {
			if i.SignalKind == service.AttentionSignalWorkAway {
				return false
			}
		}
		return true
	})
}

func TestTheMainCanMessageTheAuthor(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	r.main.StartConnections()
	r.finish(t)
	eventually(t, "in review", func() bool { return r.away(t).Review != nil })

	if err := r.main.Handoffs.MessageAuthor(context.Background(), r.taskID, "/clear the cache, then rebase on main"); err != nil {
		t.Fatal(err)
	}
	if typed := r.worker.typedTo("legato-" + r.card); !strings.Contains(typed, "[legato main] /clear the cache, then rebase on main") {
		t.Fatalf("typed to the author: %q", typed)
	}
}

func TestTheHandOffOverrideTurnsReviewsOffOrIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{Name: "vm-1", GitHubRepositories: []string{"acme/*"}, ReviewPasses: &ReviewPassOptions{}})
	main := NewMain(t, MainOptions{Name: "workstation", Clock: worker.Clock})
	paired := Pair(t, main, worker)

	advert, err := main.Handoffs.WorkerReviewPasses(ctx, paired.InstanceID)
	if err != nil || advert == nil || advert.Defaults.Agent != "codex" || advert.Skills[0] != "3-tier-review" {
		t.Fatalf("advert %+v, %v", advert, err)
	}

	// A skill the worker does not have is refused before anything is made.
	taskID, _ := localTask(t, main, "Refused", "", "")
	_, err = main.Handoffs.HandOff(ctx, service.TaskHandoffRequest{TaskID: taskID, Worker: paired.InstanceID, Purpose: service.HandoffMakeChange,
		Repo: "acme/widget", AgentKind: "claude-code", Review: &service.ReviewPassOverride{Skill: "nitpick"}})
	if !errors.Is(err, service.ErrWorkerRefused) || !strings.Contains(err.Error(), `no skill "nitpick"`) {
		t.Fatalf("missing skill: %v", err)
	}

	// Off for this handoff: Done is done, with no pass.
	off := false
	taskID, _ = localTask(t, main, "No review", "", "")
	away, err := main.Handoffs.HandOff(ctx, service.TaskHandoffRequest{TaskID: taskID, Worker: paired.InstanceID, Purpose: service.HandoffMakeChange,
		Repo: "acme/widget", AgentKind: "claude-code", Review: &service.ReviewPassOverride{Enabled: &off}})
	if err != nil {
		t.Fatal(err)
	}
	worker.Settle()
	worker.Checkout.Set(worker.Tmux.Spawned()[0].WorkDir, "legato/"+strings.ToLower(taskID), "aaa111")
	worker.ReviewGitHub.OpenPR(7, "legato/"+strings.ToLower(taskID), "aaa111")
	if err := worker.Board.MoveCard(ctx, away.WorkerTaskID, "Done"); err != nil {
		t.Fatal(err)
	}
	worker.Reviews.Tick(ctx)
	worker.Settle()
	if err := worker.Handoffs.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	h, _ := worker.Store.OpenHandoffForTask(ctx, away.WorkerTaskID)
	if h.State != "done" || len(worker.ReviewGitHub.Posted()) != 0 {
		t.Fatalf("handoff %s, posted %d", h.State, len(worker.ReviewGitHub.Posted()))
	}
	if _, err := worker.Store.GetAgentSessionInSlot(ctx, away.WorkerTaskID, "reviewer"); err == nil {
		t.Fatal("a reviewer ran with review passes off")
	}
}

// A handoff with its reviews off can still run a review-loop of its own,
// with the card's agent as its author: the loop that remembers "off" does
// not hold the agent, and the agent's review-pass commands find the run's
// loop. The card's Done is done without it.
func TestAHandoffWithReviewsOffCanRunItsOwnReviewLoop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{Name: "vm-1", GitHubRepositories: []string{"acme/*"}, ReviewPasses: &ReviewPassOptions{}})
	main := NewMain(t, MainOptions{Name: "workstation", Clock: worker.Clock})
	paired := Pair(t, main, worker)
	off := false
	taskID, _ := localTask(t, main, "Reviews itself", "", "")
	away, err := main.Handoffs.HandOff(ctx, service.TaskHandoffRequest{TaskID: taskID, Worker: paired.InstanceID, Purpose: service.HandoffMakeChange,
		Repo: "acme/widget", AgentKind: "claude-code", Review: &service.ReviewPassOverride{Enabled: &off}})
	if err != nil {
		t.Fatal(err)
	}
	worker.Settle()
	card, branch := away.WorkerTaskID, "legato/"+strings.ToLower(taskID)
	dir := worker.Tmux.Spawned()[0].WorkDir
	worker.Checkout.Set(dir, branch, "bbb222")
	worker.Checkout.File("greet.go", 30)
	worker.ReviewGitHub.OpenPR(12, branch, "bbb222")
	if err := worker.Store.SetCodeContext(ctx, card, &store.CodeContext{Repo: "acme/widget", Branch: branch, WorkingDir: dir, RepoSource: "manual", BranchSource: "manual"}); err != nil {
		t.Fatal(err)
	}

	r := reviewRun{worker: worker, runs: StartReviewRuns(t, worker)}
	view := r.startLoop(t, agentAuthored)
	if view.Run.Status != "running" {
		t.Fatalf("run %q: %s; want its loop open beside the handoff's", view.Run.Status, view.Run.Error)
	}
	if loop, err := worker.Store.CurrentReviewLoop(ctx, card); err != nil || loop == nil || !loop.PassesOff || loop.State != store.ReviewLoopOpenState {
		t.Fatalf("the handoff's loop = %+v, %v; want it open, passes off", loop, err)
	}
	if loop, err := worker.Store.ActiveReviewLoop(ctx, "acme/widget", 12); err != nil || loop == nil || loop.OwnerKind != store.ReviewLoopOwnerRun || loop.AuthorTask != card || !loop.AgentAuthor {
		t.Fatalf("the run's loop = %+v, %v; want it authored by %s", loop, err, card)
	}

	r.tick()
	finding := r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "One problem.", Findings: []service.SubmittedFinding{blockingFinding}}).Findings[0]
	r.tick()
	if typed := worker.typedTo("legato-" + card); !strings.Contains(typed, "[legato review pass] Pass 1 has 1 blocking finding.") {
		t.Fatalf("typed to the author: %q", typed)
	}
	feedback, err := service.ReviewFeedback(ctx, worker.Store, card)
	if err != nil || feedback.TaskID != view.Run.TaskID || len(feedback.Items) != 1 || feedback.Items[0].ID != finding {
		t.Fatalf("feedback = %+v, %v", feedback, err)
	}
	author := session(t, worker, card, store.SlotMain)
	if own, err := service.OwnReviewFeedback(ctx, worker.Store, author); err != nil || len(own.Items) != 1 || own.Items[0].ID != finding {
		t.Fatalf("own feedback = %+v, %v", own, err)
	}
	if loopTask, err := service.AnswerOwnReviewItem(ctx, worker.Store, author, finding, service.AnswerFixed, "Guarded.", worker.Clock.Now()); err != nil || loopTask != view.Run.TaskID {
		t.Fatalf("answer = %q, %v", loopTask, err)
	}

	// The handoff ends as one with reviews off does.
	if err := worker.Board.MoveCard(ctx, card, "Done"); err != nil {
		t.Fatal(err)
	}
	worker.Settle()
	if err := worker.Handoffs.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if h, err := worker.Store.OpenHandoffForTask(ctx, card); err != nil || h.State != "done" {
		t.Fatalf("handoff %+v, %v", h, err)
	}
}

func TestAWorkerWithoutReviewPassesTakesNoOverride(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{Name: "vm-1", GitHubRepositories: []string{"acme/*"}})
	main := NewMain(t, MainOptions{Name: "workstation", Clock: worker.Clock})
	paired := Pair(t, main, worker)

	if advert, err := main.Handoffs.WorkerReviewPasses(ctx, paired.InstanceID); err != nil || advert != nil {
		t.Fatalf("advert %+v, %v; want none", advert, err)
	}
	taskID, _ := localTask(t, main, "Fix it", "", "")
	_, err := main.Handoffs.HandOff(ctx, service.TaskHandoffRequest{TaskID: taskID, Worker: paired.InstanceID, Purpose: service.HandoffMakeChange,
		Repo: "acme/widget", AgentKind: "claude-code", Review: &service.ReviewPassOverride{MaxPasses: 2}})
	if !errors.Is(err, service.ErrWorkerRefused) || !strings.Contains(err.Error(), "does not run review passes") {
		t.Fatalf("override to an old worker: %v", err)
	}

	// Turning them off asks for nothing it lacks: the handoff goes, with
	// no override.
	off := false
	if _, err := main.Handoffs.HandOff(ctx, service.TaskHandoffRequest{TaskID: taskID, Worker: paired.InstanceID, Purpose: service.HandoffMakeChange,
		Repo: "acme/widget", AgentKind: "claude-code", Review: &service.ReviewPassOverride{Enabled: &off}}); err != nil {
		t.Fatalf("review passes off to a worker without them: %v", err)
	}
}

func TestAStuckReviewIsRecalled(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	attention := attentionOf(t, r.main)
	r.main.StartConnections()
	ctx := context.Background()
	r.finish(t)
	r.worker.Clock.Advance(46 * time.Minute)
	r.tick()
	attention.eventuallyItem(t, service.AttentionSignalWorkAway)

	back, err := r.main.Handoffs.Recall(ctx, r.taskID)
	if err != nil || !back.Recalled {
		t.Fatalf("recalled %+v, %v", back, err)
	}
	if _, err := r.worker.Store.GetAgentSessionByTaskID(ctx, r.card); err == nil {
		t.Fatal("the author still runs after a recall")
	}
	if items := attention.handoffItems(t); len(items) != 0 {
		t.Fatalf("items once recalled: %+v", items)
	}
}
