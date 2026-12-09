package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// startWorkflowAgent is a run whose agent.run step works on LEG-7 with an
// agent the workflow owns, which has reported its conversation.
func (f restartFixture) startWorkflowAgent(t *testing.T) (*WorkflowService, store.WorkflowStepAttempt) {
	t.Helper()
	sf := newSuspendFixtureOn(t, f, false, true)
	return sf.workflows, sf.show(t).Attempts[0]
}

// LEG-689: a workflow's agent can be reloaded on purpose (after a change to
// its configuration, say): the same attempt goes on, waiting on the new
// agent, which resumes its conversation and is told the step is still open.
func TestReloadingAWorkflowAgentKeepsItsStepAttempt(t *testing.T) {
	f := newRestartFixture(t)
	ctx := context.Background()
	workflows, attempt := f.startWorkflowAgent(t)
	before, err := f.store.GetAgentSessionByID(ctx, *attempt.AgentSessionID)
	if err != nil {
		t.Fatal(err)
	}

	if err := f.svc.(AgentRestarter).RestartAgent(ctx, before.TaskID, nil); err != nil {
		t.Fatalf("RestartAgent of a workflow agent: %v", err)
	}

	view, err := workflows.Show(ctx, attempt.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Attempts) != 1 {
		t.Fatalf("attempts = %+v; want the one attempt kept", view.Attempts)
	}
	got := view.Attempts[0]
	after, err := f.store.GetAgentSessionByTaskID(ctx, before.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != attempt.ID || got.Status != "waiting_agent" || got.AgentSessionID == nil || *got.AgentSessionID != after.ID || after.ID == before.ID {
		t.Fatalf("attempt after reload = %+v (new session %d, old %d); want the same attempt waiting on the new agent", got, after.ID, before.ID)
	}
	if view.Run.Status != "running" {
		t.Fatalf("run = %+v; want it running", view.Run)
	}
	if after.WorkflowRunID != attempt.RunID || after.ExecutionKind != store.ExecutionWorkflowAgent {
		t.Fatalf("reloaded session = %+v; want it the workflow's still", after)
	}
	env := f.tmux.envVarsFor(after.TmuxSession)
	if env["LEGATO_WORKFLOW_ATTEMPT_ID"] != attempt.ID || env["LEGATO_WORKFLOW_RUN_ID"] != attempt.RunID {
		t.Fatalf("env = %v; want the open attempt's completion variables", env)
	}
	sentLineEventually(t, f.tmux, before.TaskID, "env -u CLAUDE_CONFIG_DIR claude --resume conversation-1")
	sentLineEventually(t, f.tmux, before.TaskID, "[legato reloaded] ")
	for _, line := range f.tmux.sentLinesFor(after.TmuxSession) {
		if strings.HasPrefix(line, "[legato reloaded] ") && !strings.Contains(line, "implement") {
			t.Fatalf("reload note %q does not name the open step", line)
		}
	}
}

// A reload whose new agent cannot start keeps the agent interrupted, its
// step suspended saying why, so Resume starts it on the same step
// (LEG-1035), rather than leaving the step on an agent that is gone.
func TestAReloadThatCannotStartKeepsTheWorkflowAgentInterrupted(t *testing.T) {
	f := newRestartFixture(t)
	ctx := context.Background()
	workflows, attempt := f.startWorkflowAgent(t)
	before, err := f.store.GetAgentSessionByID(ctx, *attempt.AgentSessionID)
	if err != nil {
		t.Fatal(err)
	}
	f.tmux.mu.Lock()
	f.tmux.runInPaneErr = errors.New("tmux respawn-pane: lost server")
	f.tmux.mu.Unlock()

	err = f.svc.(AgentRestarter).RestartAgent(ctx, before.TaskID, nil)
	if err == nil || !strings.Contains(err.Error(), "lost server") || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("err = %v; want why, and that the agent is kept interrupted", err)
	}

	view, err := workflows.Show(ctx, attempt.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got := view.Attempts[0]; got.Status != store.WorkflowSuspended || !strings.Contains(got.Error, "reload") || !strings.Contains(got.Error, "lost server") {
		t.Fatalf("attempt = %+v; want it suspended, saying the reload could not start its agent", got)
	}
	interrupted := f.onlyInterrupted(t, before.TaskID)
	if !interrupted.Resumable || interrupted.Workflow == nil || interrupted.Workflow.RunID != attempt.RunID {
		t.Fatalf("interrupted = %+v; want it resumable on its step", interrupted)
	}
	if end := f.conversationRunEnd(t, before.TaskID); end != store.RunInterrupted {
		t.Fatalf("run ended %q; want interrupted", end)
	}

	// Resume is one click: the same attempt waits on the new agent.
	f.tmux.mu.Lock()
	f.tmux.runInPaneErr = nil
	f.tmux.mu.Unlock()
	if err := f.svc.(InterruptedAgents).ResumeInterruptedAgent(ctx, before.TaskID, false); err != nil {
		t.Fatal(err)
	}
	view, err = workflows.Show(ctx, attempt.RunID)
	if err != nil {
		t.Fatal(err)
	}
	after, err := f.store.GetAgentSessionByTaskID(ctx, before.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if got := view.Attempts[0]; len(view.Attempts) != 1 || got.Status != "waiting_agent" || *got.AgentSessionID != after.ID {
		t.Fatalf("after resume: attempts %+v; want the one attempt waiting on session %d", view.Attempts, after.ID)
	}
}

// LEG-1035: host network is refused for a workflow's agents, so a reload
// that asks for it is refused before anything stops, and the agent and
// its step go on as they were.
func TestReloadWithHostNetworkIsRefusedForAWorkflowAgentBeforeItStops(t *testing.T) {
	f, _ := hostNetworkFixture(t)
	ctx := context.Background()
	workflows, attempt := f.startWorkflowAgent(t)
	before, err := f.store.GetAgentSessionByID(ctx, *attempt.AgentSessionID)
	if err != nil {
		t.Fatal(err)
	}

	err = f.svc.(DockerHostNetworkSwitcher).RestartAgentSettingDockerHostNetwork(ctx, before.TaskID, nil, true)
	if !errors.Is(err, ErrDockerHostNetwork) || !strings.Contains(err.Error(), "workflow") {
		t.Fatalf("err = %v; want the host network refused for a workflow's agent", err)
	}
	now, err := f.store.GetAgentSessionByTaskID(ctx, before.TaskID)
	if err != nil || now.ID != before.ID || !f.tmux.sessionAlive(before.TmuxSession) {
		t.Fatalf("running session = %+v, %v; want %d still running", now, err, before.ID)
	}
	view, err := workflows.Show(ctx, attempt.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got := view.Attempts[0]; got.Status != "waiting_agent" || view.Run.Status != "running" {
		t.Fatalf("attempt %+v, run %s; want both going on", got, view.Run.Status)
	}
}

// A reload goes on to the end once it has started to stop the agent, even
// when whoever asked goes away (LEG-1035: a cancelled request left a step
// suspended on an agent that was gone).
func TestAReloadFinishesWhenItsCallerGoesAway(t *testing.T) {
	f := newRestartFixture(t)
	workflows, attempt := f.startWorkflowAgent(t)
	before, err := f.store.GetAgentSessionByID(context.Background(), *attempt.AgentSessionID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.tmux.mu.Lock()
	f.tmux.onKill = func(string) { cancel() }
	f.tmux.mu.Unlock()

	if err := f.svc.(AgentRestarter).RestartAgent(ctx, before.TaskID, nil); err != nil {
		t.Fatalf("RestartAgent: %v", err)
	}
	view, err := workflows.Show(context.Background(), attempt.RunID)
	if err != nil {
		t.Fatal(err)
	}
	after, err := f.store.GetAgentSessionByTaskID(context.Background(), before.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if got := view.Attempts[0]; got.Status != "waiting_agent" || *got.AgentSessionID != after.ID || after.ID == before.ID {
		t.Fatalf("attempt %+v; want it waiting on the new agent %d", got, after.ID)
	}
}

// An agent.run step's agent on a task (on: <task>) is a plain task agent,
// but its step waits on it all the same: a reload keeps that step too, even
// when the workflow host checks its wait between the stop and the start.
func TestReloadingAnOnTaskStepsAgentKeepsItsStep(t *testing.T) {
	f := newRestartFixture(t)
	ctx := context.Background()
	createTask(t, f.store, "LEG-7")
	runner := NewWorkflowAgentRunner(f.svc, f.store)
	workflows := NewWorkflowService(f.store, []WorkflowExecutor{NewAgentRunExecutor(runner)})
	def, err := workflowengine.Parse("ship.yaml", []byte(implementWith("")))
	if err != nil {
		t.Fatal(err)
	}
	view, err := workflows.Start(ctx, def, map[string]string{"task": "LEG-7"})
	if err != nil {
		t.Fatal(err)
	}
	attempt := view.Attempts[0]
	if attempt.Status != "waiting_agent" {
		t.Fatalf("attempt = %+v", attempt)
	}
	session, err := f.store.GetAgentSessionByTaskID(ctx, "LEG-7")
	if err != nil {
		t.Fatal(err)
	}
	execution, err := f.store.GetExecution(ctx, session.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	f.reportConversation(t, "LEG-7", execution.WorkingDir)
	f.tmux.onSpawn = func(string) {
		if err := workflows.CheckAgentWaits(ctx); err != nil {
			t.Errorf("CheckAgentWaits: %v", err)
		}
	}

	if err := f.svc.(AgentRestarter).RestartAgent(ctx, "LEG-7", nil); err != nil {
		t.Fatal(err)
	}
	f.tmux.onSpawn = nil

	after, err := f.store.GetAgentSessionByTaskID(ctx, "LEG-7")
	if err != nil {
		t.Fatal(err)
	}
	if after.ExecutionKind == store.ExecutionWorkflowAgent || after.WorkflowRunID != "" {
		t.Fatalf("reloaded session = %+v; want it a plain task agent still", after)
	}
	view, err = workflows.Show(ctx, attempt.RunID)
	if err != nil {
		t.Fatal(err)
	}
	got := view.Attempts[0]
	if len(view.Attempts) != 1 || got.Status != "waiting_agent" || got.AgentSessionID == nil || *got.AgentSessionID != after.ID {
		t.Fatalf("attempt after reload = %+v; want it waiting on the new agent %d", got, after.ID)
	}
}

// onlyInterrupted is the one interrupted agent listed, which is taskID's.
func (f restartFixture) onlyInterrupted(t *testing.T, taskID string) InterruptedAgent {
	t.Helper()
	list, err := f.interrupted().ListInterruptedAgents(context.Background())
	if err != nil || len(list) != 1 || list[0].TaskID != taskID {
		t.Fatalf("interrupted agents = %+v, %v; want %s's alone", list, err, taskID)
	}
	return list[0]
}
