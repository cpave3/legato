package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

type killingWorkflowExecutor struct {
	fakeWorkflowExecutor
	store                    *store.Store
	cancelled                []store.WorkflowStepAttempt
	finished                 []store.WorkflowStepAttempt
	cancelObservedStepStatus string
	cancelObservedStarts     int
}

func (e *killingWorkflowExecutor) Cancel(_ context.Context, a store.WorkflowStepAttempt) error {
	e.cancelled = append(e.cancelled, a)
	return nil
}
func TestFinishWorkflowAgentTerminalizesExecutionBeforeDeletingSession(t *testing.T) {
	t.Parallel()
	agents, db, tmux := newTestAgentService(t)
	ctx := context.Background()
	createTask(t, db, "workflow-task")
	if err := agents.SpawnAgent(ctx, "workflow-task", 0, 0, AgentSpawnOptions{ExecutionKind: store.ExecutionWorkflowAgent, WorkflowRunID: "run-1", WorkflowAttemptID: "attempt-1"}); err != nil {
		t.Fatal(err)
	}
	session, err := db.GetAgentSessionByTaskID(ctx, "workflow-task")
	if err != nil {
		t.Fatal(err)
	}
	if err := agents.SetAgentActivity(ctx, "workflow-task", store.ActivityWorking, "/repo"); err != nil {
		t.Fatal(err)
	}
	runner := NewWorkflowAgentRunner(agents, db)
	if err := runner.FinishWorkflowAgent(ctx, store.WorkflowStepAttempt{AgentSessionID: &session.ID, TmuxSession: session.TmuxSession}); err != nil {
		t.Fatal(err)
	}
	execution, err := db.GetExecution(ctx, session.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	if execution.Status != store.ExecutionSucceeded || execution.EndedAt == nil {
		t.Fatalf("execution = %#v", execution)
	}
	if _, err := db.GetAgentSessionByID(ctx, session.ID); err != store.ErrNotFound {
		t.Fatalf("session still exists: %v", err)
	}
	if tmux.sessionAlive(session.TmuxSession) {
		t.Fatal("tmux session still alive")
	}
	before, err := db.GetExecutionDurations(ctx, execution.ID)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	after, err := db.GetExecutionDurations(ctx, execution.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after[store.ActivityWorking] != before[store.ActivityWorking] {
		t.Fatalf("completed execution accrued time: before=%v after=%v", before, after)
	}
	if err := db.RecordExecutionActivity(ctx, execution.ID, store.ActivityWaiting, ""); err != store.ErrExecutionTerminal {
		t.Fatalf("late activity error = %v", err)
	}
}

func (e *killingWorkflowExecutor) Finish(ctx context.Context, a store.WorkflowStepAttempt) error {
	e.finished = append(e.finished, a)
	view, _ := e.store.GetWorkflowRun(ctx, a.RunID)
	for _, step := range view.Steps {
		if step.StepID == a.StepID {
			e.cancelObservedStepStatus = step.Status
		}
	}
	e.cancelObservedStarts = len(e.starts)
	return nil
}

func TestWorkflowCompleteStopsAgentBeforeNextSharedTaskStep(t *testing.T) {
	t.Parallel()
	db, _ := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	defer db.Close()
	definition, _ := workflowengine.Parse("test.yaml", []byte("schema_version: 1\nname: chain\ntitle: Chain\nsteps:\n  - id: one\n    title: One\n    type: agent.run\n    with: {prompt: one}\n  - id: two\n    title: Two\n    type: agent.run\n    with: {prompt: two}\n"))
	executor := &killingWorkflowExecutor{store: db, fakeWorkflowExecutor: fakeWorkflowExecutor{typeName: "agent.run", result: WorkflowExecutionResult{Status: "waiting_agent"}}}
	svc := NewWorkflowServiceWithOutputs(db, []WorkflowExecutor{executor}, t.TempDir())
	view, err := svc.Start(context.Background(), definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.Complete(context.Background(), view.Run.ID, "one", view.Attempts[0].ID, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(executor.finished) != 1 || len(executor.starts) != 2 {
		t.Fatalf("finished=%d starts=%d", len(executor.finished), len(executor.starts))
	}
	// The step is recorded before its agent is finished, and the agent is
	// finished before the next step starts (LEG-452).
	if executor.cancelObservedStepStatus != "succeeded" || executor.cancelObservedStarts != 1 {
		t.Fatalf("cancel observed status=%q starts=%d", executor.cancelObservedStepStatus, executor.cancelObservedStarts)
	}
}

// Finishing an agent again, as a recovered advance does, never stops the
// agent that has since started on the same task under the same tmux name.
func TestFinishingAFinishedWorkflowAgentAgainLeavesTheNextOne(t *testing.T) {
	t.Parallel()
	agents, db, tmux := newTestAgentService(t)
	ctx := context.Background()
	createTask(t, db, "workflow-task")
	spawn := func(attempt string) *store.AgentSession {
		t.Helper()
		if err := agents.SpawnAgent(ctx, "workflow-task", 0, 0, AgentSpawnOptions{ExecutionKind: store.ExecutionWorkflowAgent, WorkflowRunID: "run-1", WorkflowAttemptID: attempt}); err != nil {
			t.Fatal(err)
		}
		session, err := db.GetAgentSessionByTaskID(ctx, "workflow-task")
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	runner := NewWorkflowAgentRunner(agents, db)
	first := spawn("attempt-1")
	firstAttempt := store.WorkflowStepAttempt{AgentSessionID: &first.ID, TmuxSession: first.TmuxSession}
	if err := runner.FinishWorkflowAgent(ctx, firstAttempt); err != nil {
		t.Fatal(err)
	}
	second := spawn("attempt-2")
	if second.TmuxSession != first.TmuxSession {
		t.Fatalf("the agents of one task share a tmux name: %q, %q", first.TmuxSession, second.TmuxSession)
	}
	if err := runner.FinishWorkflowAgent(ctx, firstAttempt); err != nil {
		t.Fatalf("finishing the first agent again: %v", err)
	}
	if !tmux.sessionAlive(second.TmuxSession) {
		t.Fatal("finishing the first agent again stopped the second")
	}
	if _, err := db.GetAgentSessionByID(ctx, second.ID); err != nil {
		t.Fatalf("the second agent's session: %v", err)
	}
}
