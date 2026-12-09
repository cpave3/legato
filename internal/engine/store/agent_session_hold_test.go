package store

import (
	"context"
	"errors"
	"testing"
)

// LEG-1035: a reload stops an agent, then starts it again. When the start
// fails, the stopped session comes back as interrupted, with the same ID,
// so what pointed at it (its execution, a step's attempt) points at it
// again and Resume starts it.
func TestAHeldAgentSessionComesBackInterrupted(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "T-1")
	id, err := s.InsertAgentSessionReturningID(ctx, AgentSession{TaskID: "T-1", TmuxSession: "legato-T-1", Command: "shell", AgentKind: "claude-code", Status: "running", Sandboxed: true, DockerHostNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	held, err := s.HoldAgentSession(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	// The reload stops it: its row is gone, and the slot is free.
	if err := s.UpdateAgentSessionStatusInSlot(ctx, "T-1", SlotMain, "dead"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDeadAgentSessionsInSlot(ctx, "T-1", SlotMain); err != nil {
		t.Fatal(err)
	}

	if err := s.RestoreAgentSessionInterrupted(ctx, held); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetInterruptedAgentSession(ctx, "T-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != id || got.AgentKind != "claude-code" || !got.Sandboxed || !got.DockerHostNetwork || got.EndedAt == nil {
		t.Fatalf("restored = %+v; want session %d back, interrupted, as it was", got, id)
	}
	// It is not running, so nothing takes it for a live agent.
	if _, err := s.GetAgentSessionInSlot(ctx, "T-1", SlotMain); !errors.Is(err, ErrNotFound) {
		t.Fatalf("running session after restore: %v; want none", err)
	}
	// Twice is refused: the row is back already.
	if err := s.RestoreAgentSessionInterrupted(ctx, held); err == nil {
		t.Fatal("a second restore of the same session succeeded")
	}
}

func TestSuspendedStepReasonCanBeRewritten(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	waitingAgentFixture(t, s)
	if err := s.SuspendWorkflowStep(ctx, "wr-1", "review", "wa-2", "the operator is reloading its agent"); err != nil {
		t.Fatal(err)
	}
	const why = "its agent could not be started again after a reload: no"
	if err := s.SetSuspendedWorkflowStepReason(ctx, "wr-1", "review", "wa-2", why); err != nil {
		t.Fatal(err)
	}
	run, step, attempt, view := workflowStatuses(t, s)
	if run != WorkflowSuspended || step != WorkflowSuspended || attempt != WorkflowSuspended {
		t.Fatalf("run %s, step %s, attempt %s; want all still suspended", run, step, attempt)
	}
	if view.Run.Error != why || view.Attempts[1].Error != why || view.Steps[1].Error != why {
		t.Fatalf("run %q, attempt %q, step %q; want the new reason on each", view.Run.Error, view.Attempts[1].Error, view.Steps[1].Error)
	}
	// Only a suspended step is rewritten.
	if err := s.ResumeWorkflowStep(ctx, "wr-1", "review", "wa-2", AgentSession{ID: 8, TmuxSession: "legato-wf-task", AgentKind: "claude-code"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSuspendedWorkflowStepReason(ctx, "wr-1", "review", "wa-2", "late"); !errors.Is(err, ErrWorkflowStateConflict) {
		t.Fatalf("rewriting a step that waits again: %v; want ErrWorkflowStateConflict", err)
	}
}
