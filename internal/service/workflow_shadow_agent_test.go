package service

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// shadowAgentRun is one agent step on the run's own task, and one on the
// card a task input names.
const shadowAgentRun = `schema_version: 2
name: health-check
title: Health check
inputs:
  card: { type: string, required: false }
steps:
  - id: check
    type: agent.run
    with: { prompt: Check }
`

// In a shadow run an agent.run step starts its agent as a shadow's:
// unattended, on a read-only, throwaway checkout, marked shadow. A pure
// trial's agent is marked eval and unattended. A run that is no trial's
// starts its agent as it always has.
func TestAShadowRunsAgentStepStartsAShadowsAgent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		mode string
		want AgentSpawnOptions
	}{
		{store.TrialShadow, AgentSpawnOptions{EvalMark: store.ExecutionEvalShadow, Unattended: true, ReadOnlyCheckout: true, ThrowawayCheckout: true}},
		{store.TrialPure, AgentSpawnOptions{EvalMark: store.ExecutionEvalTrial, Unattended: true}},
		{"", AgentSpawnOptions{}},
	} {
		t.Run("trial "+tc.mode, func(t *testing.T) {
			t.Parallel()
			spawner := newSpawnRecorder()
			svc, db := controlService(t, NewAgentRunExecutor(spawner))
			def := parseControlWorkflow(t, shadowAgentRun)
			var err error
			switch tc.mode {
			case "":
				_, err = svc.Start(context.Background(), def, nil)
			case store.TrialPure:
				// A pure trial's agent works in its trial's world, which
				// its trial row names (LEG-927).
				_, err = startPureTrialRun(t, svc, db, def, t.TempDir())
			default:
				_, err = svc.StartTrial(context.Background(), def, nil, tc.mode)
			}
			if err != nil {
				t.Fatal(err)
			}
			got, ok := spawner.byStep["check"]
			if !ok {
				t.Fatal("the agent step started no agent")
			}
			if got.EvalMark != tc.want.EvalMark || got.Unattended != tc.want.Unattended || got.ReadOnlyCheckout != tc.want.ReadOnlyCheckout || got.ThrowawayCheckout != tc.want.ThrowawayCheckout {
				t.Fatalf("spawned with mark=%q unattended=%v read-only=%v throwaway=%v; want %+v",
					got.EvalMark, got.Unattended, got.ReadOnlyCheckout, got.ThrowawayCheckout, tc.want)
			}
		})
	}
}

// What was refused a trial's agent is said plainly on its step and its
// run, from the audit log the broker wrote: a shadow's run page shows a
// Jira read its rule would have asked for as refused, not as a silent gap.
// A run that is no trial's says nothing of it.
func TestATrialRunSaysWhatItsAgentWasRefused(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{store.TrialShadow, ""} {
		t.Run("trial "+mode, func(t *testing.T) {
			t.Parallel()
			executor := &fakeWorkflowExecutor{typeName: "agent.run", result: WorkflowExecutionResult{Status: "waiting_agent"}}
			svc, s := controlService(t, executor)
			def := parseControlWorkflow(t, shadowAgentRun)
			ctx := context.Background()
			var view *store.WorkflowRunView
			var err error
			if mode == "" {
				view, err = svc.Start(ctx, def, nil)
			} else {
				view, err = svc.StartTrial(ctx, def, nil, mode)
			}
			if err != nil {
				t.Fatal(err)
			}
			attempt := view.Attempts[0]
			if err := s.CreateExecution(ctx, store.Execution{ID: "ex-shadow", Kind: store.ExecutionWorkflowAgent, Status: store.ExecutionRunning,
				TaskID: view.Run.TaskID, WorkflowRunID: view.Run.ID, WorkflowAttemptID: attempt.ID, AgentKind: "fake", StartedAt: time.Now().UTC()}); err != nil {
				t.Fatal(err)
			}
			for _, e := range []store.CredentialAuditEntry{
				{Event: "use", Credential: "jira", Operation: "search"},
				{Event: "refuse", Credential: "jira", Operation: "read", Resource: "issue/OPS-1", Detail: "the rule of jira for read on issue/OPS-1 would ask the operator (approve: request), so it is refused"},
			} {
				e.ExecutionID = "ex-shadow"
				if _, err := s.AppendCredentialAudit(ctx, e); err != nil {
					t.Fatal(err)
				}
			}
			shown, err := svc.Show(ctx, view.Run.ID)
			if err != nil {
				t.Fatal(err)
			}
			step := stepOf(t, shown, "check")
			if mode == "" {
				if len(step.TrialRefusals) != 0 || shown.Run.TrialRefusals != 0 {
					t.Fatalf("a run that is no trial's says %v (%d)", step.TrialRefusals, shown.Run.TrialRefusals)
				}
				return
			}
			want := "jira read on issue/OPS-1 was refused without asking: the rule of jira for read on issue/OPS-1 would ask the operator (approve: request), so it is refused"
			if len(step.TrialRefusals) != 1 || step.TrialRefusals[0] != want {
				t.Fatalf("step refusals = %q; want %q", step.TrialRefusals, want)
			}
			if shown.Run.TrialRefusals != 1 {
				t.Fatalf("run refusals = %d", shown.Run.TrialRefusals)
			}
		})
	}
}

// startPureTrialRun starts a pure trial's run of def whose world is dir, as
// a cell does: a trial row with its world, the run recorded on it.
func startPureTrialRun(t *testing.T, svc *WorkflowService, db *store.Store, def *workflowengine.Definition, dir string) (*store.WorkflowRunView, error) {
	t.Helper()
	ctx := context.Background()
	trial := store.EvalTrial{ID: workflowID("et-"), EvalName: "e", EvalJSON: "{}", Mode: store.TrialPure, Status: store.EvalTrialPending, WorldDir: dir}
	if _, err := db.InsertPureEvalTrials(ctx, []store.EvalTrial{trial}); err != nil {
		t.Fatal(err)
	}
	return svc.StartEvalRun(ctx, def, nil, EvalRunOptions{TrialMode: store.TrialPure, Recorded: func(runID string) error {
		_, err := db.SetEvalTrialRun(ctx, trial.ID, runID)
		return err
	}})
}
