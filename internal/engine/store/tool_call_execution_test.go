package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestGetToolCallExecution(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "task-1")

	sessionID, err := s.InsertAgentSessionReturningID(ctx, AgentSession{
		TaskID: "task-1", Slot: "main", TmuxSession: "legato-task-1", Command: "shell", Status: "running", Sandboxed: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateExecution(ctx, Execution{
		ID: "ex-1", Kind: ExecutionWorkflowAgent, Status: ExecutionRunning,
		TaskID: "task-1", TaskTitle: "Task", AgentSessionID: &sessionID, StartedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertToolCalls(ctx, []AgentToolCall{{ExecutionID: "ex-1", CallID: "c-1", Name: "read", Path: strPtr("/tmp/shot.png")}}); err != nil {
		t.Fatal(err)
	}

	executionID, sandboxed, found, err := s.GetToolCallExecution(ctx, "task-1", "main", "c-1")
	if err != nil || !found || executionID != "ex-1" || !sandboxed {
		t.Fatalf("got %q, %v, %v, %v; want ex-1, true, true, nil", executionID, sandboxed, found, err)
	}
	if _, _, found, err := s.GetToolCallExecution(ctx, "task-1", "reviewer", "c-1"); err != nil || found {
		t.Fatalf("other slot: found=%v err=%v, want not found", found, err)
	}
	if _, _, found, err := s.GetToolCallExecution(ctx, "task-1", "main", "missing"); err != nil || found {
		t.Fatalf("missing call: found=%v err=%v, want not found", found, err)
	}
}

func strPtr(s string) *string { return &s }

// The same call ID recorded for two executions of a task names neither:
// the caller must not pick one.
func TestGetToolCallExecutionAmbiguous(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "task-1")
	for _, id := range []string{"ex-1", "ex-2"} {
		sessionID, err := s.InsertAgentSessionReturningID(ctx, AgentSession{
			TaskID: "task-1", Slot: "main", TmuxSession: "legato-" + id, Command: "shell", Status: "running",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.CreateExecution(ctx, Execution{
			ID: id, Kind: ExecutionWorkflowAgent, Status: ExecutionRunning,
			TaskID: "task-1", TaskTitle: "Task", AgentSessionID: &sessionID, StartedAt: time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.UpsertToolCalls(ctx, []AgentToolCall{{ExecutionID: id, CallID: "c-reused", Name: "read"}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, found, err := s.GetToolCallExecution(ctx, "task-1", "main", "c-reused"); !errors.Is(err, ErrAmbiguousToolCall) || found {
		t.Fatalf("found=%v err=%v, want ErrAmbiguousToolCall", found, err)
	}
}
