package store

import (
	"context"
	"reflect"
	"testing"
)

// The runs list says where each run is without a second request: its steps
// in order with their state, and the title of the task it is for.
func TestListWorkflowRunsSummarisesStepsAndTheRelatedTask(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	if err := s.CreateTask(ctx, Task{ID: "gpri1ycr", Title: "Board search ignores workspace filter", Status: "Backlog"}); err != nil {
		t.Fatal(err)
	}
	steps := []WorkflowStep{
		{RunID: "triage", StepID: "context", StepOrder: 0, Title: "Read the task", ExecutorType: "task.context", DefinitionJSON: `{"trigger":"automatic"}`, Status: "succeeded"},
		{RunID: "triage", StepID: "approve", StepOrder: 1, Title: "Move to Ready", ExecutorType: "task.move", DefinitionJSON: `{"trigger":"manual"}`, Status: "waiting_manual"},
	}
	if err := s.CreateWorkflowRun(ctx, WorkflowRun{ID: "triage", WorkflowName: "triage-task", WorkflowTitle: "Triage gpri1ycr", DefinitionSource: "test", DefinitionDigest: "1", DefinitionJSON: `{}`, InputsJSON: `{}`, Status: "waiting", CurrentStepID: "approve", RelatedTaskID: "gpri1ycr"}, steps); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateWorkflowRun(ctx, WorkflowRun{ID: "job", WorkflowName: "legato-job", WorkflowTitle: "Agent job", DefinitionSource: "test", DefinitionDigest: "2", DefinitionJSON: `{}`, InputsJSON: `{}`, Status: "running", CurrentStepID: "agent"}, nil); err != nil {
		t.Fatal(err)
	}

	runs, err := s.ListWorkflowRuns(ctx, WorkflowRunFilter{WithSteps: true})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]WorkflowRun{}
	for _, run := range runs {
		byID[run.ID] = run
	}

	triage := byID["triage"]
	if triage.RelatedTaskTitle != "Board search ignores workspace filter" {
		t.Errorf("RelatedTaskTitle = %q", triage.RelatedTaskTitle)
	}
	want := []WorkflowStepSummary{
		{StepID: "context", Title: "Read the task", Status: "succeeded", Trigger: "automatic"},
		{StepID: "approve", Title: "Move to Ready", Status: "waiting_manual", Trigger: "manual"},
	}
	if !reflect.DeepEqual(triage.Steps, want) {
		t.Errorf("Steps = %#v, want %#v", triage.Steps, want)
	}

	job := byID["job"]
	if job.RelatedTaskTitle != "" || len(job.Steps) != 0 {
		t.Errorf("a run with no task and no steps: title %q, steps %#v", job.RelatedTaskTitle, job.Steps)
	}
}

// Callers that only count runs, such as the navigation badge, ask for every
// run and do not get the step summaries.
func TestListWorkflowRunsLeavesOutStepsUnlessAsked(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	steps := []WorkflowStep{{RunID: "r", StepID: "a", Title: "A", ExecutorType: "task.note", DefinitionJSON: `{}`, Status: "pending"}}
	if err := s.CreateWorkflowRun(ctx, WorkflowRun{ID: "r", WorkflowName: "w", WorkflowTitle: "W", DefinitionSource: "test", DefinitionDigest: "1", DefinitionJSON: `{}`, InputsJSON: `{}`, Status: "running", CurrentStepID: "a"}, steps); err != nil {
		t.Fatal(err)
	}
	runs, err := s.ListWorkflowRuns(ctx, WorkflowRunFilter{})
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%#v err=%v", runs, err)
	}
	if runs[0].Steps != nil {
		t.Errorf("Steps = %#v, want none", runs[0].Steps)
	}
}

// A run's page names its task too.
func TestGetWorkflowRunNamesTheRelatedTask(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	if err := s.CreateTask(ctx, Task{ID: "xk2pb7do", Title: "Add keyboard help to the plans page", Status: "Backlog"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateWorkflowRun(ctx, WorkflowRun{ID: "plan", WorkflowName: "plan-task", WorkflowTitle: "Plan xk2pb7do", DefinitionSource: "test", DefinitionDigest: "1", DefinitionJSON: `{}`, InputsJSON: `{}`, Status: "running", CurrentStepID: "plan", RelatedTaskID: "xk2pb7do"}, nil); err != nil {
		t.Fatal(err)
	}
	view, err := s.GetWorkflowRun(ctx, "plan")
	if err != nil {
		t.Fatal(err)
	}
	if view.Run.RelatedTaskTitle != "Add keyboard help to the plans page" {
		t.Errorf("RelatedTaskTitle = %q", view.Run.RelatedTaskTitle)
	}
}

// A run says at what it waits for someone to act, from the step it is at,
// which can be a loop's pass's: a run tied to no card says so of itself.
func TestAWorkflowRunSaysAtWhatItWaits(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	for id, c := range map[string]struct {
		step WorkflowStep
		want string
	}{
		"gate":        {WorkflowStep{Path: "ask", ExecutorType: "gate", DefinitionJSON: `{}`, Status: "waiting"}, WorkflowWaitsAtGate},
		"a pass's":    {WorkflowStep{Path: "loop/1/ask", ParentPath: "loop/1", ExecutorType: "gate", DefinitionJSON: `{}`, Status: "waiting"}, WorkflowWaitsAtGate},
		"manual":      {WorkflowStep{Path: "go", ExecutorType: "task.move", DefinitionJSON: `{"start":"manual"}`, Status: "waiting_manual"}, WorkflowWaitsAtManualStep},
		"no document": {WorkflowStep{Path: "go", ExecutorType: "task.move", DefinitionJSON: ``, Status: "waiting_manual"}, WorkflowWaitsAtManualStep},
		"its agent":   {WorkflowStep{Path: "go", ExecutorType: "task.move", DefinitionJSON: `{"trigger":"agent_ended"}`, Status: "waiting_manual"}, ""},
		"paused":      {WorkflowStep{Path: "go", ExecutorType: "task.move", DefinitionJSON: `{}`, Status: WorkflowStepPaused}, WorkflowWaitsPaused},
		"a service":   {WorkflowStep{Path: "pr", ExecutorType: "github.pr.wait", DefinitionJSON: `{}`, Status: "waiting"}, ""},
	} {
		c.step.RunID, c.step.StepID, c.step.Title = id, c.step.Path, id
		if err := s.CreateWorkflowRun(t.Context(), WorkflowRun{ID: id, WorkflowName: "w", WorkflowTitle: "W", DefinitionJSON: `{}`, InputsJSON: `{}`, Status: "waiting", CurrentStepID: c.step.Path}, []WorkflowStep{c.step}); err != nil {
			t.Fatal(err)
		}
		view, err := s.GetWorkflowRun(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if view.Run.WaitingAt != c.want {
			t.Errorf("%s: waits at %q, want %q", id, view.Run.WaitingAt, c.want)
		}
	}
}
