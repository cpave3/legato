package service

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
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
