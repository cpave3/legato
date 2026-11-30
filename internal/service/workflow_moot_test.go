package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// Today's stale workflow items (LEG-733): a step that stopped on a pull
// request that no longer needs it.

type mootFixture struct {
	t         *testing.T
	db        *store.Store
	attention *AttentionService
}

func newMootFixture(t *testing.T) *mootFixture {
	t.Helper()
	db := newServiceTestStore(t)
	f := &mootFixture{t: t, db: db, attention: NewAttentionService(db, nil)}
	if err := f.attention.RegisterProducer(NewWorkflowAttentionAdapter(NewWorkflowService(db, nil))); err != nil {
		t.Fatal(err)
	}
	return f
}

// run is a review-loop run on a pull request, stopped at a step.
func (f *mootFixture) run(id string, pr int, status, step, executor, stepStatus string) {
	f.t.Helper()
	run := store.WorkflowRun{ID: id, WorkflowName: "review-loop", WorkflowTitle: "Review loop", DefinitionSource: "test", DefinitionDigest: "sha", DefinitionJSON: `{}`,
		InputsJSON: fmt.Sprintf(`{"repo":"cpave3/legato","pr_number":%d}`, pr), Status: status, CurrentStepID: step}
	steps := []store.WorkflowStep{{RunID: id, StepID: step, Title: step, ExecutorType: executor, DefinitionJSON: `{}`, Status: stepStatus}}
	if err := f.db.CreateWorkflowRun(context.Background(), run, steps); err != nil {
		f.t.Fatal(err)
	}
}

// attempt starts a run's step.
func (f *mootFixture) attempt(runID, step, executor, task string) string {
	f.t.Helper()
	id := "wa-" + runID
	if err := f.db.StartWorkflowStepAttempt(context.Background(), store.WorkflowStepAttempt{ID: id, RunID: runID, StepID: step, Path: step,
		AttemptNumber: 1, ExecutorType: executor, TaskID: task, Status: "running"}, "{}"); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// waiting is a run's step waiting on its service.
func (f *mootFixture) waiting(runID, step, executor string) {
	f.t.Helper()
	if err := f.db.WaitWorkflowStepOnService(context.Background(), runID, step, f.attempt(runID, step, executor, "")); err != nil {
		f.t.Fatal(err)
	}
}

// waitingAgent is a run's agent step, its agent doing activity.
func (f *mootFixture) waitingAgent(runID, task, activity string) {
	f.t.Helper()
	ctx := context.Background()
	if err := f.db.CreateTask(ctx, store.Task{ID: task, Title: task, Status: "Doing"}); err != nil {
		f.t.Fatal(err)
	}
	if err := f.db.InsertAgentSession(ctx, store.AgentSession{TaskID: task, TmuxSession: "legato-" + task, AgentKind: "claude-code", Status: "running"}); err != nil {
		f.t.Fatal(err)
	}
	if err := f.db.UpdateAgentActivity(ctx, task, activity); err != nil {
		f.t.Fatal(err)
	}
	session, err := f.db.GetAgentSessionByTaskID(ctx, task)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.db.MarkWorkflowStepWaiting(ctx, runID, "build", f.attempt(runID, "build", "agent.run", task), session, "", task); err != nil {
		f.t.Fatal(err)
	}
}

func (f *mootFixture) pullRequest(number int, state string) {
	f.t.Helper()
	if _, err := f.db.RecordPRStatus(context.Background(), store.PRStatusRow{Repo: "cpave3/legato", Number: number, State: state, Status: "{}", ReadAt: store.PRStatusTime(time.Now())}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *mootFixture) loop(runID string, prs ...int) *store.ReviewLoop {
	f.t.Helper()
	ctx := context.Background()
	host := "host-" + runID
	if err := f.db.CreateTask(ctx, store.Task{ID: host, Title: host, Status: "Doing"}); err != nil {
		f.t.Fatal(err)
	}
	open := store.ReviewLoopOpen{Loop: store.ReviewLoop{OwnerKind: store.ReviewLoopOwnerRun, RunID: runID, StepPath: "open", AttemptID: "a-" + runID,
		HostTask: host, Repo: "cpave3/legato", Scope: "stack", MaxPasses: 3}}
	for _, n := range prs {
		open.PRs = append(open.PRs, store.ReviewLoopPR{Number: n, Branch: fmt.Sprintf("b%d", n), Base: "main"})
	}
	loop, _, err := f.db.OpenReviewLoop(ctx, open)
	if err != nil {
		f.t.Fatal(err)
	}
	return loop
}

func (f *mootFixture) open() int {
	f.t.Helper()
	if err := f.attention.Reconcile(context.Background(), "workflows"); err != nil {
		f.t.Fatal(err)
	}
	items, err := f.attention.List(context.Background(), AttentionFilter{})
	if err != nil {
		f.t.Fatal(err)
	}
	return len(items)
}

func (f *mootFixture) want(n int, when string) {
	f.t.Helper()
	if got := f.open(); got != n {
		f.t.Fatalf("%s: %d items open, want %d", when, got, n)
	}
}

func TestAPausedReadyStepClearsOnceItsPullRequestMerges(t *testing.T) {
	t.Parallel()
	for _, ended := range []string{"merged", "closed"} {
		f := newMootFixture(t)
		f.run("wr-1", 489, "waiting", "ready", ReviewReadyStepType, WorkflowStepPaused)
		f.pullRequest(489, "open")
		f.want(1, "open")
		f.pullRequest(489, ended)
		f.want(0, ended)
		if count, err := NewWorkflowService(f.db, nil).AttentionCount(context.Background()); err != nil || count != 0 {
			t.Fatalf("the runs list counts %d runs that need the operator, %v", count, err)
		}
	}
}

// A stack needs the step while one of its pull requests is open.
func TestAPausedStepOfAStackWaitsForEveryPullRequest(t *testing.T) {
	t.Parallel()
	f := newMootFixture(t)
	f.run("wr-1", 11, "waiting", "ready", ReviewReadyStepType, WorkflowStepPaused)
	f.loop("wr-1", 10, 11)
	f.pullRequest(11, "merged")
	f.pullRequest(10, "open")
	f.want(1, "#10 open")
	f.pullRequest(10, "merged")
	f.want(0, "both merged")
}

func TestAFailedOpenClearsOnceItsPullRequestMerges(t *testing.T) {
	t.Parallel()
	f := newMootFixture(t)
	f.run("wr-1", 490, "failed", "open", ReviewOpenStepType, "failed")
	f.want(1, "not read")
	f.pullRequest(490, "merged")
	f.want(0, "merged")
}

// PR tracking's word counts for a pull request no status is kept of.
func TestAFailedOpenClearsByTheTrackedBranchsState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newMootFixture(t)
	f.run("wr-1", 490, "failed", "open", ReviewOpenStepType, "failed")
	if err := f.db.CreateTask(ctx, store.Task{ID: "LEG-687", Title: "Card", Status: "Done"}); err != nil {
		t.Fatal(err)
	}
	meta := store.PRMeta{Repo: "cpave3/legato", Branch: "b490", PRNumber: 490, State: "OPEN"}
	if _, err := f.db.TrackTaskBranches(ctx, "LEG-687", []store.BranchRef{{Repo: "cpave3/legato", Branch: "b490"}}, "api"); err != nil {
		t.Fatal(err)
	}
	track := func() {
		t.Helper()
		if err := f.db.SetTaskBranchPR(ctx, "LEG-687", "cpave3/legato", "b490", &meta); err != nil {
			t.Fatal(err)
		}
	}
	track()
	f.want(1, "tracked open")
	meta.State = "MERGED"
	track()
	f.want(0, "tracked merged")
}

// Another loop that reviews the pull request covers the failed open; its
// own loop does not.
func TestAFailedOpenClearsWhileAnotherLoopCoversItsPullRequest(t *testing.T) {
	t.Parallel()
	f := newMootFixture(t)
	f.run("wr-1", 2204, "failed", "open", ReviewOpenStepType, "failed")
	f.pullRequest(2204, "open")
	f.want(1, "no other loop")
	f.loop("wr-other", 2144, 2204)
	f.want(0, "another loop holds it")
}

func TestAStoppedReviewStepClearsOnceItsLoopEnds(t *testing.T) {
	t.Parallel()
	f := newMootFixture(t)
	f.run("wr-1", 12, "waiting", "ready", ReviewReadyStepType, WorkflowStepPaused)
	f.pullRequest(12, "open")
	loop := f.loop("wr-1", 12)
	f.want(1, "its own loop is open")
	if _, _, err := f.db.CloseReviewLoop(context.Background(), loop.ID, "ended", ""); err != nil {
		t.Fatal(err)
	}
	f.want(0, "the loop ended")
}

// A step that is not about the pull request's review still needs the
// operator after the merge: a worktree to remove, a deploy.
func TestAFailedStepThatOutlivesTheMergeStays(t *testing.T) {
	t.Parallel()
	f := newMootFixture(t)
	f.run("wr-1", 12, "failed", "cleanup", "worktree.remove", "failed")
	f.pullRequest(12, "merged")
	f.want(1, "a cleanup after the merge")
}

func TestAPausedStepClearsOnceItsRunEnds(t *testing.T) {
	t.Parallel()
	f := newMootFixture(t)
	f.run("wr-1", 12, "waiting", "ready", ReviewReadyStepType, WorkflowStepPaused)
	f.pullRequest(12, "open")
	f.want(1, "paused")
	if _, err := NewWorkflowService(f.db, nil).Cancel(context.Background(), "wr-1", "no longer needed"); err != nil {
		t.Fatal(err)
	}
	f.want(0, "cancelled")
}

// An agent that asks is the operator's to answer, until it works again; one
// idle before its step is done is FYI.
func TestAWorkflowAgentsAskIsItsOwnKind(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newMootFixture(t)
	f.run("wr-1", 0, "running", "build", "agent.run", "pending")
	f.waitingAgent("wr-1", "task-1", store.ActivityWaiting)
	signal := func() string {
		t.Helper()
		if f.open() == 0 {
			return ""
		}
		items, err := f.attention.List(ctx, AttentionFilter{})
		if err != nil {
			t.Fatal(err)
		}
		primary, _ := PrimaryAction(items[0].Actions)
		return items[0].SignalKind + " " + primary.ID
	}
	for activity, want := range map[string]string{store.ActivityWaiting: "workflow_agent_asks open_agent", "": "workflow_waiting_agent prompt", store.ActivityError: "workflow_waiting_agent prompt", store.ActivityWorking: ""} {
		if err := f.db.UpdateAgentActivity(ctx, "task-1", activity); err != nil {
			t.Fatal(err)
		}
		if got := signal(); got != want {
			t.Errorf("activity %q raises %q, want %q", activity, got, want)
		}
	}
}

// The rail shows an agent's approval or operator item, not its step's ask
// beside it.
func TestTheRailShowsAWorkflowAgentsWaitOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newMootFixture(t)
	f.run("wr-1", 0, "running", "build", "agent.run", "pending")
	f.waitingAgent("wr-1", "task-1", store.ActivityWaiting)
	f.want(1, "asking")
	items, err := f.attention.List(ctx, AttentionFilter{})
	if err != nil {
		t.Fatal(err)
	}
	rail := func() int {
		t.Helper()
		asks, err := f.attention.RailAsks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(RailView(items, config.RailConfig{}, asks))
	}
	if got := rail(); got != 1 {
		t.Fatalf("the rail shows %d, want the ask", got)
	}
	if _, _, err := f.db.InsertApproval(ctx, store.Approval{ID: "ap-1", Source: ApprovalSourceAgentQuestion, SourceKey: "q", ExecutionID: "e-1", TaskID: "task-1", Title: "Which?", Status: store.ApprovalPending}); err != nil {
		t.Fatal(err)
	}
	if got := rail(); got != 0 {
		t.Fatalf("the rail shows %d beside the approval", got)
	}
}
