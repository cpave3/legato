package service

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// ownAgentStep is a run whose one step starts a workflow's own agent and
// waits for it to complete the step.
const ownAgentStep = `
schema_version: 2
name: work
title: Work
inputs:
  task: {type: task, required: true}
steps:
 - {id: work, title: Work, type: agent.run, with: {prompt: Do it}}
`

// startOwnAgent starts ownAgentStep, as a trial of mode trial when it is
// not "", and returns the run and its agent.
func startOwnAgent(t *testing.T, f placeFixture, trial string) (string, *store.AgentSession) {
	t.Helper()
	ctx := context.Background()
	view := f.start(t, ownAgentStep)
	if trial != "" {
		// A trial's agent is started unattended in the sandbox, which this
		// fixture has none of: mark the run a trial once its agent runs.
		if _, err := f.store.DB().ExecContext(ctx, `UPDATE workflow_runs SET trial_mode = ? WHERE id = ?`, trial, view.Run.ID); err != nil {
			t.Fatal(err)
		}
	}
	if view.Steps[0].Status != "waiting_agent" || view.Attempts[0].AgentSessionID == nil {
		t.Fatalf("work = %+v, attempt = %+v", view.Steps[0], view.Attempts[0])
	}
	session, err := f.store.GetAgentSessionByID(ctx, *view.Attempts[0].AgentSessionID)
	if err != nil {
		t.Fatal(err)
	}
	return view.Run.ID, session
}

// LEG-1031: an unattended trial's agent whose tool reported an error (a
// model it does not take: Claude Code's StopFailure model_not_found) has no
// one to answer it, so its step fails with an infra code and the trial
// ends unscored: infra, not as the subject's fail.
func TestATrialsAgentInErrorFailsItsStepAsInfra(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newPlaceFixture(t)
	runID, session := startOwnAgent(t, f, store.TrialPure)
	if view := f.check(t, f.workflows, runID); view.Run.Status != "running" {
		t.Fatalf("run = %s before the error", view.Run.Status)
	}
	if err := f.store.UpdateAgentActivityForSession(ctx, session.ID, store.ActivityError); err != nil {
		t.Fatal(err)
	}
	view := f.check(t, f.workflows, runID)
	step := stepByPath(view, "work")
	if view.Run.Status != "failed" || step.ErrorCode != WorkflowStepAgentError {
		t.Fatalf("run = %s, step = %+v", view.Run.Status, step)
	}
	if code := infraCode(view); code != WorkflowStepAgentError {
		t.Fatalf("infra code = %q", code)
	}
}

// A trial's agent whose tool exits on its own (agy refusing a model at
// session/new) ends its trial unscored: infra too; one the operator stops
// is not the tool's failure, and keeps the stopped reason.
func TestATrialsOwnAgentWhoseToolExitsFailsItsStepAsInfra(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newPlaceFixture(t)
	runID, session := startOwnAgent(t, f, store.TrialShadow)
	f.tmux.mu.Lock()
	delete(f.tmux.sessions, session.TmuxSession)
	f.tmux.mu.Unlock()
	if err := f.agents.ReconcileSessions(ctx); err != nil {
		t.Fatal(err)
	}
	view := f.check(t, f.workflows, runID)
	if step := stepByPath(view, "work"); view.Run.Status != "failed" || step.ErrorCode != WorkflowStepAgentError {
		t.Fatalf("run = %s, step = %+v", view.Run.Status, step)
	}

	stopped := newPlaceFixture(t)
	runID, session = startOwnAgent(t, stopped, store.TrialShadow)
	if err := stopped.agents.KillAgent(ctx, session.TaskID); err != nil {
		t.Fatal(err)
	}
	view = stopped.check(t, stopped.workflows, runID)
	if step := stepByPath(view, "work"); step.ErrorCode != "" || step.Error != WorkflowAgentStoppedReason {
		t.Fatalf("stopped step = %+v", step)
	}
}

// Outside a trial an agent in error waits for the operator, as before.
func TestARealRunsAgentInErrorKeepsItsStepWaiting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newPlaceFixture(t)
	runID, session := startOwnAgent(t, f, "")
	if err := f.store.UpdateAgentActivityForSession(ctx, session.ID, store.ActivityError); err != nil {
		t.Fatal(err)
	}
	if view := f.check(t, f.workflows, runID); view.Run.Status != "running" || stepByPath(view, "work").Status != "waiting_agent" {
		t.Fatalf("run = %s, step = %+v", view.Run.Status, stepByPath(view, "work"))
	}
}
