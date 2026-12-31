package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A workflow step's agent switch (LEG-1134): one row per operator request,
// from the agent that ran out to the tool asked for. The open row is the
// half-done switch an operator or a later process can finish; closed rows
// are the attempt's provenance.

func switchFixture(t *testing.T) (*Store, string) {
	t.Helper()
	s, runID := waitFixture(t)
	return s, runID
}

func attemptIDOf(t *testing.T, s *Store, runID, path string) string {
	t.Helper()
	view, err := s.GetWorkflowRun(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, attempt := range view.Attempts {
		if attempt.Path == path {
			return attempt.ID
		}
	}
	t.Fatalf("no attempt for step %s", path)
	return ""
}

func TestAWorkflowAgentSwitchIsOpenUntilItEnds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, runID := switchFixture(t)
	attempt := attemptIDOf(t, s, runID, "build")

	id, err := s.BeginWorkflowAgentSwitch(ctx, WorkflowAgentSwitch{
		RunID: runID, Path: "build", AttemptID: attempt,
		FromAgent: "antigravity", FromExecution: "ex-1", ToAgent: "chimera",
	})
	if err != nil {
		t.Fatal(err)
	}
	open, err := s.OpenWorkflowAgentSwitch(ctx, attempt)
	if err != nil {
		t.Fatal(err)
	}
	if open.ID != id || open.FromAgent != "antigravity" || open.ToAgent != "chimera" || open.FromExecution != "ex-1" || open.RunID != runID {
		t.Fatalf("open = %+v", open)
	}

	// The switch ends: nothing is open, but the row stays as provenance.
	if err := s.FinishWorkflowAgentSwitch(ctx, id, WorkflowSwitchDone, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenWorkflowAgentSwitch(ctx, attempt); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open after done = %v, want ErrNotFound", err)
	}
	rows, err := s.ListWorkflowAgentSwitches(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != id || rows[0].State != WorkflowSwitchDone {
		t.Fatalf("rows = %+v", rows)
	}

	// A second switch of the same attempt is new history, not a conflict.
	if _, err := s.BeginWorkflowAgentSwitch(ctx, WorkflowAgentSwitch{
		RunID: runID, Path: "build", AttemptID: attempt,
		FromAgent: "chimera", ToAgent: "codex", Model: "manticore/glm-go",
	}); err != nil {
		t.Fatal(err)
	}
	rows, err = s.ListWorkflowAgentSwitches(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID == id && rows[1].ID == id {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[1].Model != "manticore/glm-go" || rows[1].ToAgent != "codex" {
		t.Fatalf("second row = %+v", rows[1])
	}
}

func TestAFailedSwitchRecordsItsErrorAndStaysProvenance(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, runID := switchFixture(t)
	attempt := attemptIDOf(t, s, runID, "build")

	id, err := s.BeginWorkflowAgentSwitch(ctx, WorkflowAgentSwitch{
		RunID: runID, Path: "build", AttemptID: attempt,
		FromAgent: "antigravity", FromExecution: "ex-1", ToAgent: "chimera",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishWorkflowAgentSwitch(ctx, id, WorkflowSwitchFailed, "chimera cannot launch: no binary"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenWorkflowAgentSwitch(ctx, attempt); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open after failure = %v, want ErrNotFound", err)
	}
	rows, err := s.ListWorkflowAgentSwitches(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].State != WorkflowSwitchFailed || rows[0].Error != "chimera cannot launch: no binary" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestOpenWorkflowAgentSwitchOfAnUntouchedAttemptIsNotFound(t *testing.T) {
	t.Parallel()
	s, runID := switchFixture(t)
	attempt := attemptIDOf(t, s, runID, "build")
	if _, err := s.OpenWorkflowAgentSwitch(context.Background(), attempt); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open = %v, want ErrNotFound", err)
	}
}

func TestAStaleSwitchRowIsOlderThanItsAge(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, runID := switchFixture(t)
	attempt := attemptIDOf(t, s, runID, "build")

	id, err := s.BeginWorkflowAgentSwitch(ctx, WorkflowAgentSwitch{
		RunID: runID, Path: "build", AttemptID: attempt,
		FromAgent: "antigravity", ToAgent: "chimera", CreatedAt: "2026-01-01 00:00:00",
	})
	if err != nil {
		t.Fatal(err)
	}
	open, err := s.OpenWorkflowAgentSwitch(ctx, attempt)
	if err != nil {
		t.Fatal(err)
	}
	if !open.Stale(time.Date(2026, 1, 1, 0, 3, 0, 0, time.UTC), 2*time.Minute) {
		t.Fatal("a row three minutes old is not stale at two minutes")
	}
	if open.Stale(time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC), 2*time.Minute) {
		t.Fatal("a row one minute old is stale at two minutes")
	}
	if err := s.FinishWorkflowAgentSwitch(ctx, id, WorkflowSwitchDone, ""); err != nil {
		t.Fatal(err)
	}
}
