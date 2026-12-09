package handofftest

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

// handoffTemplate is the bundled handoff template, made the worker's
// default as an operator would: default: true uncommented.
func handoffTemplate(t *testing.T, defaultToo bool) string {
	t.Helper()
	example, ok := workflowengine.ExampleNamed("handoff")
	if !ok {
		t.Fatal("the handoff template is not bundled")
	}
	body := string(example.YAML)
	if defaultToo {
		body = strings.Replace(body, "    # default: true makes this", "    default: true\n    # default: true makes this", 1)
	}
	return body
}

const buildOnly = `schema_version: 2
name: build
title: Build it
description: Builds a handed-off change with this worker's own checks. Use it for changes only.
inputs: {task: {type: task, required: true}}
on:
  handoff:
    purposes: [make-change]
    inputs: {task: "${{ event.task }}"}
steps:
  - {id: agent, title: Agent, type: handoff.agent, with: {task: "${{ workflow.inputs.task }}", prompt: Run task check before you push.}}
`

// handoffRun is the worker's run for a handoff, with its handoff.agent
// step's attempt.
func handoffRun(t *testing.T, worker *Worker, h *store.Handoff) (*store.WorkflowRunView, store.WorkflowStepAttempt) {
	t.Helper()
	if h.WorkflowRunID == "" {
		t.Fatalf("the handoff has no run: %+v", h)
	}
	view, err := worker.Store.GetWorkflowRun(context.Background(), h.WorkflowRunID)
	if err != nil {
		t.Fatal(err)
	}
	for _, attempt := range view.Attempts {
		if attempt.ExecutorType == service.HandoffAgentStepType {
			return view, attempt
		}
	}
	t.Fatalf("the run has no handoff.agent attempt: %+v", view.Attempts)
	return nil, store.WorkflowStepAttempt{}
}

// The bundled handoff template, as a worker's default, does what the
// built-in process does: the sandboxed, briefed agent on the card, then the
// card in Done makes the handoff done, which the main hears.
func TestTheHandoffTemplateAsTheDefaultRunsTheBuiltInProcess(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{Name: "vm-1", GitHubRepositories: []string{"acme/widget"}, HandoffWorkflows: map[string]string{"handoff": handoffTemplate(t, true)}})
	main := NewMain(t, MainOptions{Name: "workstation", Clock: worker.Clock})
	paired := Pair(t, main, worker)
	taskID, _ := localTask(t, main, "Fix the flaky login test", "It fails one run in ten.", "Seen on CI since Tuesday.")

	away, err := handOff(t, main, paired.InstanceID, taskID)
	if err != nil {
		t.Fatal(err)
	}
	worker.Settle()
	h := workerHandoff(t, worker, main, away.HandoffID)
	if h.Workflow != "handoff" || h.State != store.HandoffInProgress {
		t.Fatalf("handoff = %+v", h)
	}
	view, attempt := handoffRun(t, worker, h)
	if view.Run.WorkflowName != "handoff" || view.Run.RelatedTaskID != away.WorkerTaskID {
		t.Fatalf("run = %+v", view.Run)
	}

	// The agent the built-in process starts: sandboxed, prompts off, the
	// brief, and the step's contract, which ends it.
	session := "legato-" + away.WorkerTaskID
	spawned := worker.Tmux.Spawned()
	if len(spawned) != 1 || spawned[0].Name != session {
		t.Fatalf("spawned %+v", spawned)
	}
	if typed := worker.Tmux.Typed(session); len(typed) == 0 || !strings.Contains(typed[0], "SANDBOX") || !strings.Contains(typed[0], "prompts-off") {
		t.Fatalf("launch %q", typed)
	}
	brief := briefOf(t, spawned[0])
	for _, want := range []string{"# Handed-off task", "workstation handed this task to this Legato", "Fix the flaky login test", "Seen on CI since Tuesday.",
		"Complete this workflow step", "## Workflow completion contract", "Step ID: agent", "This agent stays running after the step completes"} {
		if !strings.Contains(brief, want) {
			t.Fatalf("the brief does not say %q:\n%s", want, brief)
		}
	}
	if strings.Contains(brief, "legato task update --status Done") {
		t.Fatalf("in a workflow the agent does not move the card:\n%s", brief)
	}
	// Its pushes are granted, as the built-in process grants them.
	if grants, err := worker.Credentials.Grants(ctx); err != nil || len(grants) != 1 {
		t.Fatalf("grants = %+v, %v", grants, err)
	}

	// The agent completes its step; the workflow moves the card to Done,
	// and the handoff is done. The agent stays.
	if _, err := worker.HandoffRuns.Complete(ctx, view.Run.ID, "agent", attempt.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	token := mainToken(t, main, paired.InstanceID)
	eventually(t, "done", func() bool { _, got := handoffState(t, worker, token, away.HandoffID); return got.State == "done" })
	if _, err := worker.Store.GetAgentSessionByTaskID(ctx, away.WorkerTaskID); err != nil {
		t.Fatalf("the agent did not stay: %v", err)
	}
}

// A main names a worker's workflow: the worker runs it, with the step's
// prompt after the brief.
func TestAMainNamesTheWorkersHandoffWorkflow(t *testing.T) {
	t.Parallel()
	worker := StartWorker(t, WorkerOptions{HandoffWorkflows: map[string]string{"handoff": handoffTemplate(t, true), "build": buildOnly}})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)
	taskID, _ := localTask(t, main, "Fix the flaky login test", "", "")

	away, err := handOff(t, main, paired.InstanceID, taskID, func(r *service.TaskHandoffRequest) { r.Workflow = "build" })
	if err != nil {
		t.Fatal(err)
	}
	worker.Settle()
	h := workerHandoff(t, worker, main, away.HandoffID)
	if h.Workflow != "build" || h.State != store.HandoffInProgress {
		t.Fatalf("handoff = %+v", h)
	}
	brief := briefOf(t, worker.Tmux.Spawned()[0])
	if !strings.Contains(brief, "Run task check before you push.") || strings.Index(brief, "Run task check") < strings.Index(brief, "# Handed-off task") {
		t.Fatalf("the step's prompt is not after the brief:\n%s", brief)
	}
}

func TestAMainRefusesAWorkflowTheWorkerCannotRun(t *testing.T) {
	t.Parallel()
	worker := StartWorker(t, WorkerOptions{Name: "vm-1", HandoffWorkflows: map[string]string{"build": buildOnly}})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)
	taskID, _ := localTask(t, main, "Why is login flaky?", "", "")

	for name, tc := range map[string]struct {
		edit func(*service.TaskHandoffRequest)
		want string
	}{
		"unknown":          {func(r *service.TaskHandoffRequest) { r.Workflow = "nope" }, `vm-1 has no handoff workflow "nope" (it has build)`},
		"purpose excluded": {func(r *service.TaskHandoffRequest) { r.Workflow, r.Purpose = "build", service.HandoffFindOut }, "vm-1's workflow build takes only make-change handoffs, not find-out"},
	} {
		_, err := handOff(t, main, paired.InstanceID, taskID, tc.edit)
		if !errors.Is(err, service.ErrWorkerRefused) || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: %v", name, err)
		}
		stillHome(t, main, worker, taskID)
	}
}

// An older worker advertises no workflows: a main that names one is told to
// update it, and one that names none hands off as before.
func TestAWorkerWithoutTheWorkflowFeature(t *testing.T) {
	t.Parallel()
	worker := StartWorker(t, WorkerOptions{Name: "vm-1", Handler: withoutFeatures(service.HandoffFeatureWorkflow)})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)
	taskID, _ := localTask(t, main, "Fix it", "", "")

	_, err := handOff(t, main, paired.InstanceID, taskID, func(r *service.TaskHandoffRequest) { r.Workflow = "build" })
	if !errors.Is(err, service.ErrWorkerTooOld) || !strings.Contains(err.Error(), "vm-1 is too old for workflow") {
		t.Fatalf("naming a workflow: %v", err)
	}
	away, err := handOff(t, main, paired.InstanceID, taskID)
	if err != nil {
		t.Fatal(err)
	}
	worker.Settle()
	if h := workerHandoff(t, worker, main, away.HandoffID); h.Workflow != "" || len(worker.Tmux.Spawned()) != 1 {
		t.Fatalf("handoff = %+v", h)
	}
}

// The capabilities route lists the worker's handoff workflows.
func TestTheWorkerAdvertisesItsHandoffWorkflows(t *testing.T) {
	t.Parallel()
	worker := StartWorker(t, WorkerOptions{HandoffWorkflows: map[string]string{"handoff": handoffTemplate(t, true), "build": buildOnly}})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)
	var advert service.HandoffAdvert
	decode(t, worker.Do(http.MethodGet, service.HandoffCapabilitiesPath, mainToken(t, main, paired.InstanceID), ""), http.StatusOK, &advert)
	if len(advert.Workflows) != 2 {
		t.Fatalf("workflows = %+v", advert.Workflows)
	}
	build, handoff := advert.Workflows[0], advert.Workflows[1]
	if build.Name != "build" || build.Default || strings.Join(build.Purposes, ",") != "make-change" || !strings.Contains(build.Description, "Builds a handed-off change") ||
		handoff.Name != "handoff" || !handoff.Default || handoff.Title != "Handed-off task" || strings.Join(handoff.Inputs, ",") != "task" {
		t.Fatalf("workflows = %+v", advert.Workflows)
	}
}

// A recall cancels the handoff's run, and its agent stops.
func TestRecallingAHandoffCancelsItsRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{HandoffWorkflows: map[string]string{"handoff": handoffTemplate(t, true)}})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)
	taskID, _ := localTask(t, main, "Fix it", "", "")
	away, err := handOff(t, main, paired.InstanceID, taskID)
	if err != nil {
		t.Fatal(err)
	}
	worker.Settle()
	h := workerHandoff(t, worker, main, away.HandoffID)

	if _, err := main.Handoffs.Recall(ctx, taskID); err != nil {
		t.Fatal(err)
	}
	view, err := worker.Store.GetWorkflowRun(ctx, h.WorkflowRunID)
	if err != nil || view.Run.Status != "cancelled" {
		t.Fatalf("run = %+v, %v", view, err)
	}
	if _, err := worker.Store.GetAgentSessionByTaskID(ctx, away.WorkerTaskID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the agent is still running: %v", err)
	}
}

// A workflow that fails as it starts fails the handoff, with why.
func TestAHandoffWorkflowThatFailsToStartFailsTheHandoff(t *testing.T) {
	t.Parallel()
	// Its agent step names a task that is no handoff's card.
	broken := strings.Replace(buildOnly, `task: "${{ workflow.inputs.task }}", prompt`, `task: not-a-card, prompt`, 1)
	worker := StartWorker(t, WorkerOptions{HandoffWorkflows: map[string]string{"build": broken}})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)
	taskID, _ := localTask(t, main, "Fix it", "", "")
	away, err := handOff(t, main, paired.InstanceID, taskID, func(r *service.TaskHandoffRequest) { r.Workflow = "build" })
	if err != nil {
		t.Fatal(err)
	}
	worker.Settle()
	token := mainToken(t, main, paired.InstanceID)
	_, got := handoffState(t, worker, token, away.HandoffID)
	if got.State != "failed" || !strings.Contains(got.Failure, "the workflow build did not start") || !strings.Contains(got.Failure, "not-a-card") {
		t.Fatalf("state = %+v", got)
	}
}

// templateHandoff hands a task to a worker whose default is the handoff
// template, and records the agent's saved conversation, as its bridge
// would, so it can be resumed.
func templateHandoff(t *testing.T) (*Worker, *Main, service.AwayTask, *store.Handoff) {
	t.Helper()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{Name: "vm-1", GitHubRepositories: []string{"acme/widget"}, HandoffWorkflows: map[string]string{"handoff": handoffTemplate(t, true)}})
	main := NewMain(t, MainOptions{Name: "workstation", Clock: worker.Clock})
	paired := Pair(t, main, worker)
	taskID, _ := localTask(t, main, "Fix it", "", "")
	away, err := handOff(t, main, paired.InstanceID, taskID)
	if err != nil {
		t.Fatal(err)
	}
	worker.Settle()
	first, err := worker.Store.GetAgentSessionByTaskID(ctx, away.WorkerTaskID)
	if err != nil {
		t.Fatal(err)
	}
	clone := worker.Tmux.Spawned()[0].WorkDir
	if _, err := worker.Store.RecordTaskNativeSession(ctx, away.WorkerTaskID, first.ID, first.ExecutionID, "claude-code", "author-conversation", clone, bridgeStorage(t, "claude-code")); err != nil {
		t.Fatal(err)
	}
	return worker, main, away, workerHandoff(t, worker, main, away.HandoffID)
}

// stillOnItsStep checks the handoff.agent attempt waits on the card's
// running agent, whose session and launch name the run and the attempt,
// and that completing it finishes the handoff.
func stillOnItsStep(t *testing.T, worker *Worker, away service.AwayTask, h *store.Handoff) {
	t.Helper()
	ctx := context.Background()
	session, err := worker.Store.GetAgentSessionByTaskID(ctx, away.WorkerTaskID)
	if err != nil {
		t.Fatal(err)
	}
	view, attempt := handoffRun(t, worker, h)
	if attempt.Status != "waiting_agent" || attempt.AgentSessionID == nil || *attempt.AgentSessionID != session.ID || session.WorkflowRunID != view.Run.ID {
		t.Fatalf("attempt %+v, session %+v; want the attempt waiting on the new session of run %s", attempt, session, view.Run.ID)
	}
	spawns := worker.Tmux.Spawned()
	if env := strings.Join(spawns[len(spawns)-1].Env, "\n"); !strings.Contains(env, "LEGATO_WORKFLOW_ATTEMPT_ID="+attempt.ID) {
		t.Fatalf("env %s; want the attempt's completion identity", env)
	}
	if _, err := worker.HandoffRuns.Complete(ctx, view.Run.ID, "agent", attempt.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestReloadingAHandoffWorkflowsAgentKeepsItsStep(t *testing.T) {
	t.Parallel()
	worker, _, away, h := templateHandoff(t)
	if err := worker.Agents.(service.AgentRestarter).RestartAgent(context.Background(), away.WorkerTaskID, nil); err != nil {
		t.Fatal(err)
	}
	stillOnItsStep(t, worker, away, h)
	eventually(t, "the card in Done", func() bool {
		task, err := worker.Store.GetTask(context.Background(), away.WorkerTaskID)
		return err == nil && task.Status == "Done"
	})
}

// LEG-1035: a reload that stops the agent and cannot start it again keeps
// it interrupted on its step, which Resume goes on with.
func TestAFailedReloadOfAHandoffWorkflowsAgentKeepsItInterruptedOnItsStep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker, _, away, h := templateHandoff(t)
	worker.Tmux.FailSpawns(errors.New("tmux: lost server"))
	if err := worker.Agents.(service.AgentRestarter).RestartAgent(ctx, away.WorkerTaskID, nil); err == nil || !strings.Contains(err.Error(), "lost server") {
		t.Fatalf("err = %v; want why", err)
	}
	if _, attempt := handoffRun(t, worker, h); attempt.Status != store.WorkflowSuspended || !strings.Contains(attempt.Error, "reload") {
		t.Fatalf("attempt %+v; want it suspended, saying the reload failed", attempt)
	}
	interrupted := worker.Agents.(service.InterruptedAgents)
	list, err := interrupted.ListInterruptedAgents(ctx)
	if err != nil || len(list) != 1 || list[0].TaskID != away.WorkerTaskID {
		t.Fatalf("interrupted = %+v, %v; want the card's agent", list, err)
	}
	worker.Tmux.FailSpawns(nil)
	if err := interrupted.ResumeInterruptedAgent(ctx, away.WorkerTaskID, false); err != nil {
		t.Fatal(err)
	}
	stillOnItsStep(t, worker, away, h)
}

func TestAnInterruptedHandoffWorkflowAgentResumesOnItsStep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker, _, away, h := templateHandoff(t)
	// The machine goes down with the agent; Legato starts again.
	for _, s := range worker.Tmux.Spawned() {
		_ = worker.Tmux.Kill(s.Name)
	}
	interrupted := worker.Agents.(service.InterruptedAgents)
	if _, err := interrupted.SweepInterruptedAgents(ctx); err != nil {
		t.Fatal(err)
	}
	if _, attempt := handoffRun(t, worker, h); attempt.Status != store.WorkflowSuspended {
		t.Fatalf("attempt %+v; want it suspended, not failed", attempt)
	}
	if err := interrupted.ResumeInterruptedAgent(ctx, away.WorkerTaskID, false); err != nil {
		t.Fatal(err)
	}
	stillOnItsStep(t, worker, away, h)
}

// The agent step fills the outputs the catalog offers for it.
func TestTheHandoffAgentStepFillsItsOutputs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker, _, away, h := templateHandoff(t)
	view, attempt := handoffRun(t, worker, h)
	if _, err := worker.HandoffRuns.Complete(ctx, view.Run.ID, "agent", attempt.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	done, err := worker.Store.GetWorkflowRun(ctx, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range done.Steps {
		if step.Path == "agent" && !strings.Contains(step.OutputsJSON, `"task":"`+away.WorkerTaskID+`"`) {
			t.Fatalf("outputs %s; want task %s", step.OutputsJSON, away.WorkerTaskID)
		}
	}
}

// Unpairing a main leaves its tasks' authors at work on their ordinary
// cards, as it does for the built-in process; the run ends.
func TestUnpairingAMainKeepsAHandoffWorkflowsAuthorRunning(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker, _, away, h := templateHandoff(t)
	if _, err := worker.Handoffs.UnpairMain(ctx, h.MainInstanceID); err != nil {
		t.Fatal(err)
	}
	if _, err := worker.Store.GetAgentSessionByTaskID(ctx, away.WorkerTaskID); err != nil {
		t.Fatalf("the author stopped: %v", err)
	}
	if view, err := worker.Store.GetWorkflowRun(ctx, h.WorkflowRunID); err != nil || view.Run.Status != "cancelled" {
		t.Fatalf("run = %+v, %v; want it cancelled", view, err)
	}
}
