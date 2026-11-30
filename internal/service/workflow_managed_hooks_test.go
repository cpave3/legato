package service

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Managed hooks of workflow agents (LEG-727): an agent.run agent gets what
// it would get if started by hand, less what its step and its workflow
// turn off, and keeps that through a restart or a resume.

const hookedWorkflow = `
schema_version: 2
name: hooked
title: Hooked
managed_hooks: {off: [flowed]}
inputs:
  task: {type: task, required: true}
  off: {type: json, default: [picked]}
steps:
 - id: implement
   title: Implement
   type: agent.run
   with: {task: "${{ workflow.inputs.task }}", prompt: Build it, agent: claude-code, hooks_off: "${{ workflow.inputs.off }}"}
   outputs:
     pr_number: {type: integer}
 - id: next
   title: Next
   type: agent.run
   with: {prompt: Go on, agent: claude-code}
`

// hookedRun is a run of hookedWorkflow on LEG-7, at work on its implement
// step, over managed hooks gate, picked and flowed.
func hookedRun(t *testing.T) (hookPolicyFixture, restartFixture, *WorkflowService, *store.WorkflowRunView) {
	t.Helper()
	f, r := newRelaunchFixture(t)
	f.hook(t, "flowed")
	createTask(t, f.store, "LEG-7")
	workflows := NewWorkflowService(f.store, []WorkflowExecutor{NewAgentRunExecutor(NewWorkflowAgentRunner(f.svc, f.store, "/opt/legato"), "/opt/legato")})
	workflows.SetInterruptedAgents(r.interrupted())
	definition, err := workflowengine.Parse("hooked.yaml", []byte(hookedWorkflow))
	if err != nil {
		t.Fatal(err)
	}
	view, err := workflows.Start(context.Background(), definition, map[string]string{"task": "LEG-7"})
	if err != nil {
		t.Fatal(err)
	}
	if view.Attempts[0].Status != "waiting_agent" {
		t.Fatalf("attempt = %+v", view.Attempts[0])
	}
	return f, r, workflows, view
}

var hookedOffs = map[string][]string{"gate": nil, "picked": {"off:workflow-step"}, "flowed": {"off:workflow"}}

func TestAWorkflowStepsAgentGetsTheHooksItsFileLeavesOn(t *testing.T) {
	ctx := context.Background()
	f, _, _, _ := hookedRun(t)
	wantOffs(t, "the step's agent", f.offs(t, ctx, "LEG-7"), hookedOffs)
	if got := f.given(t, "legato-LEG-7"); !slices.Equal(got, []string{"gate"}) {
		t.Fatalf("given %v, want only gate", got)
	}
	// The gate's script knows the step it checks.
	env := f.tmux.envVarsFor("legato-LEG-7")
	var bundle ManagedHookContext
	readJSONFile(t, filepath.Join(f.root, env["LEGATO_EXECUTION_ID"], "claude-code", "legato-hooks", "context.json"), &bundle)
	if bundle.Workflow.RunID == "" || bundle.Workflow.StepID != "implement" {
		t.Fatalf("the bundle's context = %+v", bundle.Workflow)
	}
}

func TestAWorkflowStepsAgentKeepsItsOffsThroughARestartAndAResume(t *testing.T) {
	for _, how := range []string{"restart", "resume"} {
		t.Run(how, func(t *testing.T) {
			ctx := context.Background()
			f, r, _, _ := hookedRun(t)
			session, err := f.store.GetAgentSessionByTaskID(ctx, "LEG-7")
			if err != nil {
				t.Fatal(err)
			}
			r.reportConversation(t, "LEG-7", session.WorkingDir)
			before := latestExecution(t, f, "LEG-7")
			if how == "restart" {
				err = f.svc.(AgentRestarter).RestartAgent(ctx, "LEG-7", nil)
			} else {
				r.crash()
				if _, err := r.interrupted().SweepInterruptedAgents(ctx); err != nil {
					t.Fatal(err)
				}
				err = r.interrupted().ResumeInterruptedAgent(ctx, "LEG-7", false)
			}
			if err != nil {
				t.Fatal(err)
			}
			if latestExecution(t, f, "LEG-7") == before {
				t.Fatal("nothing was started again")
			}
			wantOffs(t, how, f.offs(t, ctx, "LEG-7"), hookedOffs)
		})
	}
}

func TestAnAgentOnATaskGetsItsStepsOffs(t *testing.T) {
	t.Parallel()
	runner := &fakeWorkflowAgentService{}
	executor := NewAgentRunExecutor(runner)
	step := ResolvedWorkflowStep{RunID: "run", AttemptID: "attempt", TaskID: "run-task", StepID: "build", Type: "agent.run",
		With: map[string]any{"prompt": "p", "on": "LEG-7", "hooks_off": "all"}, WorkflowHooksOff: []string{"flowed"}, WaitFor: []string{"ended"}}
	if _, err := executor.Start(context.Background(), step); err != nil {
		t.Fatal(err)
	}
	want := []ManagedHookOffChoice{{Source: ChosenOffStep, Names: []string{"all"}}, {Source: ChosenOffWorkflow, Names: []string{"flowed"}}}
	if !reflect.DeepEqual(runner.opts.ChosenHooksOff, want) {
		t.Fatalf("chosen offs = %+v", runner.opts.ChosenHooksOff)
	}

	step.With["hooks_off"] = "not-a-list"
	if _, err := executor.Start(context.Background(), step); err == nil {
		t.Fatal("a hooks_off that resolved to no list started an agent")
	}
}

// heldOnLEG7 is hookedRun with its implement step completed while its stop
// hooks may still block: the canary is in, the agent at work.
func heldOnLEG7(t *testing.T) (hookPolicyFixture, restartFixture, *WorkflowService, *store.WorkflowRunView) {
	t.Helper()
	ctx := context.Background()
	f, r, workflows, view := hookedRun(t)
	session, err := f.store.GetAgentSessionByTaskID(ctx, "LEG-7")
	if err != nil {
		t.Fatal(err)
	}
	r.reportConversation(t, "LEG-7", session.WorkingDir)
	workHooked(t, f)
	if view, err = workflows.Complete(ctx, view.Run.ID, "implement", view.Attempts[0].ID, map[string]string{"pr_number": "41"}, nil); err != nil {
		t.Fatal(err)
	}
	if view.Steps[0].Status != "waiting_agent" || view.Attempts[0].Held == nil {
		t.Fatalf("step = %+v, held %+v; want it held", view.Steps[0], view.Attempts[0].Held)
	}
	return f, r, workflows, view
}

// workHooked has LEG-7's agent at work, its canary reported.
func workHooked(t *testing.T, f hookPolicyFixture) {
	t.Helper()
	ctx := context.Background()
	session, err := f.store.GetAgentSessionByTaskID(ctx, "LEG-7")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.RecordManagedHookRuns(ctx, []store.ManagedHookRun{{ExecutionID: session.ExecutionID, TaskID: "LEG-7", Event: "canary", Outcome: "canary"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetAgentHookState(ctx, session.ID, store.ActivityWorking, nil, store.HookSourcePlugin); err != nil {
		t.Fatal(err)
	}
}

func implementStep(t *testing.T, f hookPolicyFixture, workflows *WorkflowService, runID string) store.WorkflowStep {
	t.Helper()
	ctx := context.Background()
	if err := workflows.CheckAgentWaits(ctx); err != nil {
		t.Fatal(err)
	}
	if err := workflows.ReleaseHeldSteps(ctx); err != nil {
		t.Fatal(err)
	}
	view, err := f.store.GetWorkflowRun(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	return stepByPath(view, "implement")
}

func TestAHeldStepsAgentThatIsResumedIsGatedBeforeTheStepGoesOn(t *testing.T) {
	ctx := context.Background()
	f, r, workflows, view := heldOnLEG7(t)
	r.crash()
	if _, err := r.interrupted().SweepInterruptedAgents(ctx); err != nil {
		t.Fatal(err)
	}
	if step := implementStep(t, f, workflows, view.Run.ID); step.Status != store.WorkflowSuspended {
		t.Fatalf("step = %s, want it suspended with its agent", step.Status)
	}
	if err := r.interrupted().ResumeInterruptedAgent(ctx, "LEG-7", false); err != nil {
		t.Fatal(err)
	}
	// Its canary is not in yet: the hold it had stands.
	if step := implementStep(t, f, workflows, view.Run.ID); step.Status != "waiting_agent" {
		t.Fatalf("step = %s while the resumed agent starts, want it still held", step.Status)
	}
	workHooked(t, f)
	if step := implementStep(t, f, workflows, view.Run.ID); step.Status != "waiting_agent" {
		t.Fatalf("step = %s, want it held again by the resumed agent's turn", step.Status)
	}
	session, err := f.store.GetAgentSessionByTaskID(ctx, "LEG-7")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetAgentHookState(ctx, session.ID, "", nil, store.HookSourcePlugin); err != nil {
		t.Fatal(err)
	}
	step := implementStep(t, f, workflows, view.Run.ID)
	if step.Status != "succeeded" || !strings.Contains(step.OutputsJSON, `"pr_number":41`) {
		t.Fatalf("step = %+v", step)
	}
}

func TestAHeldStepWhoseAgentIsGoneForGoodSucceedsWithItsOutputs(t *testing.T) {
	ctx := context.Background()
	for name, end := range map[string]func(t *testing.T, f hookPolicyFixture, r restartFixture){
		"dismissed after a crash": func(t *testing.T, f hookPolicyFixture, r restartFixture) {
			r.crash()
			if _, err := r.interrupted().SweepInterruptedAgents(ctx); err != nil {
				t.Fatal(err)
			}
			if err := r.interrupted().DismissInterruptedAgent(ctx, "LEG-7"); err != nil {
				t.Fatal(err)
			}
		},
		"exited": func(t *testing.T, f hookPolicyFixture, r restartFixture) {
			r.crash()
			if err := f.svc.ReconcileSessions(ctx); err != nil {
				t.Fatal(err)
			}
		},
		"stopped by the operator": func(t *testing.T, f hookPolicyFixture, r restartFixture) {
			if err := f.svc.KillAgent(ctx, "LEG-7"); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, r, workflows, view := heldOnLEG7(t)
			end(t, f, r)
			if step := implementStep(t, f, workflows, view.Run.ID); step.Status != "succeeded" {
				t.Fatalf("step = %s (%s), want it succeeded with the outputs it gave", step.Status, step.Error)
			}
		})
	}
}
