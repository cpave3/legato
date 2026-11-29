package service

import (
	"context"
	"path/filepath"
	"testing"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

func TestWorkflowBackingTaskUsesWorkflowWorkspaceAndMovesToDone(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	definition, err := workflowengine.Parse("test.yaml", []byte(`
schema_version: 1
name: inspect
title: Inspect task
steps:
  - id: inspect
    title: Inspect
    type: agent.run
    with: {prompt: inspect}
`))
	if err != nil {
		t.Fatal(err)
	}
	executor := &fakeWorkflowExecutor{typeName: "agent.run", result: WorkflowExecutionResult{Status: "succeeded", Outputs: map[string]any{}}}
	view, err := NewWorkflowService(db, []WorkflowExecutor{executor}).Start(context.Background(), definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	task, err := db.GetTask(context.Background(), view.Run.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != "Done" {
		t.Fatalf("status = %q", task.Status)
	}
	if task.ArchivedAt == nil {
		t.Fatal("completed workflow task was not self-archived")
	}
	if task.WorkspaceID == nil {
		t.Fatal("workflow task has no workspace")
	}
	workspace, err := db.GetWorkspace(context.Background(), *task.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	if workspace.Name != "Workflows" {
		t.Fatalf("workspace = %q", workspace.Name)
	}
}

func TestRunningWorkflowBackingTaskUsesWorkflowWorkspace(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	definition, err := workflowengine.Parse("test.yaml", []byte(`
schema_version: 1
name: inspect
title: Inspect task
steps:
  - id: inspect
    title: Inspect
    type: agent.run
    with: {prompt: inspect}
`))
	if err != nil {
		t.Fatal(err)
	}
	executor := &fakeWorkflowExecutor{typeName: "agent.run", result: WorkflowExecutionResult{Status: "waiting_agent"}}
	view, err := NewWorkflowService(db, []WorkflowExecutor{executor}).Start(context.Background(), definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	task, err := db.GetTask(context.Background(), view.Run.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if task.WorkspaceID == nil {
		t.Fatal("workflow task has no workspace")
	}
	workspace, err := db.GetWorkspace(context.Background(), *task.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	if workspace.Name != "Workflows" {
		t.Fatalf("workspace = %q, want Workflows", workspace.Name)
	}
	if task.Status != "Backlog" {
		t.Fatalf("status = %q", task.Status)
	}
}
