package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// Rows from before trials' facts were kept (LEG-908) read as not captured:
// an ended attempt has no outputs of its own, an execution no launch tier
// and no tool version. Not parallel: NewBefore swaps the migrations every
// store opens with.
func TestRowsFromBeforeTrialFactsReadAsNotCaptured(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legato.db")
	old, err := NewBefore(path, "_trial_facts.sql")
	if err != nil {
		t.Fatal(err)
	}
	createTestTask(t, old, "wf-task")
	run := WorkflowRun{ID: "wr-1", WorkflowName: "w", WorkflowTitle: "W", DefinitionSource: "w.yaml", DefinitionDigest: "sha256:w",
		DefinitionJSON: `{}`, InputsJSON: `{}`, Status: "running", CurrentStepID: "run", TaskID: "wf-task"}
	if err := old.CreateWorkflowRun(ctx, run, []WorkflowStep{{RunID: "wr-1", StepID: "run", Title: "Run", ExecutorType: "agent.run", DefinitionJSON: `{}`, Status: "pending"}}); err != nil {
		t.Fatal(err)
	}
	if err := old.StartWorkflowStepAttempt(ctx, WorkflowStepAttempt{ID: "wa-1", RunID: "wr-1", StepID: "run", AttemptNumber: 1, ExecutorType: "agent.run", Status: "running"}, "{}"); err != nil {
		t.Fatal(err)
	}
	if _, err := old.db.ExecContext(ctx, `UPDATE workflow_step_attempts SET status = 'failed', ended_at = datetime('now') WHERE id = 'wa-1'`); err != nil {
		t.Fatal(err)
	}
	if err := old.CreateExecution(ctx, Execution{ID: "ex-old", Kind: ExecutionWorkflowAgent, Status: ExecutionRunning, AgentKind: "fake", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	view, err := s.GetWorkflowRun(ctx, "wr-1")
	if err != nil {
		t.Fatal(err)
	}
	if attempt := view.Attempts[0]; attempt.OutputsJSON != nil || attempt.Tier != "" {
		t.Fatalf("old attempt = %+v; want no outputs of its own and no tier", attempt)
	}
	execution, err := s.GetExecution(ctx, "ex-old")
	if err != nil {
		t.Fatal(err)
	}
	if execution.LaunchTier != nil || execution.ToolVersion != nil {
		t.Fatalf("old execution: launch tier %v, tool version %v; want neither recorded", execution.LaunchTier, execution.ToolVersion)
	}
}
