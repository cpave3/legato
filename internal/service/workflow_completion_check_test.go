package service

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// checkingExecutor is an agent step whose completions it checks: it refuses
// the first back to the agent, and adds an output of its own to the next.
type checkingExecutor struct {
	fakeWorkflowExecutor
	checked []map[string]any
}

func (e *checkingExecutor) CheckCompletion(_ context.Context, attempt store.WorkflowStepAttempt, outputs map[string]any) (map[string]any, error) {
	e.checked = append(e.checked, outputs)
	if len(e.checked) == 1 {
		return nil, &WorkflowCompletionRefused{Reason: "finding f1 has no resolution"}
	}
	outputs["state"] = "clean"
	return outputs, nil
}

// LEG-762: an executor may check an agent's completion before it is
// recorded. A refusal reaches the agent as the command's error, and the
// attempt still waits for it; an accepted one carries the checker's outputs.
func TestACheckedCompletionIsRefusedBackToTheAgentUntilItHolds(t *testing.T) {
	t.Parallel()
	db, _ := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	defer db.Close()
	definition, err := workflowengine.Parse("test.yaml", []byte(`
schema_version: 1
name: checked
title: Checked
steps:
  - id: answer
    title: Answer
    type: agent.run
    with: {prompt: answer}
    outputs:
      note: {type: string}
  - id: next
    title: Next
    type: agent.run
    with:
      prompt: "It is ${{ steps.answer.outputs.note }}"
`))
	if err != nil {
		t.Fatal(err)
	}
	executor := &checkingExecutor{fakeWorkflowExecutor: fakeWorkflowExecutor{typeName: "agent.run", result: WorkflowExecutionResult{Status: "waiting_agent"}}}
	svc := NewWorkflowServiceWithOutputs(db, []WorkflowExecutor{executor}, t.TempDir())
	ctx := context.Background()
	view, err := svc.Start(ctx, definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	attempt := view.Attempts[0]
	_, err = svc.Complete(ctx, view.Run.ID, "answer", attempt.ID, map[string]string{"note": "done"}, nil)
	var refused *WorkflowCompletionRefused
	if !errors.As(err, &refused) || refused.Reason != "finding f1 has no resolution" {
		t.Fatalf("first completion: %v, want it refused", err)
	}
	view, err = svc.Show(ctx, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Attempts[0].Status != "waiting_agent" || view.Run.CurrentStepID != "answer" {
		t.Fatalf("after a refusal: attempt %q, run at %q", view.Attempts[0].Status, view.Run.CurrentStepID)
	}
	view, err = svc.Complete(ctx, view.Run.ID, "answer", attempt.ID, map[string]string{"note": "done"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if executor.checked[1]["note"] != "done" {
		t.Fatalf("the checker was given %v", executor.checked[1])
	}
	if len(executor.starts) != 2 || executor.starts[1].With["prompt"] != "It is done" {
		t.Fatalf("the next step was started with %+v", executor.starts)
	}
	for _, step := range view.Steps {
		if step.Path == "answer" && !strings.Contains(step.OutputsJSON, `"state":"clean"`) {
			t.Fatalf("recorded outputs = %s, want the checker's too", step.OutputsJSON)
		}
	}
}
