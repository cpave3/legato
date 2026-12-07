package service

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Variants across reuse steps and mixed trials (LEG-924, spec LEG-905 §
// Variants and rotate): a step that reuses a kept agent inherits the run's
// variant, so its respawn of a dead kept agent spawns with it; a step the
// variant does not list that spawns a fresh agent makes the trial mixed.

// keptAgents is a fake agent spawner whose task agents stay running until
// killed, recording every spawn in order.
type keptAgents struct {
	*fakeWorkflowAgentService
	spawns []keptSpawn
	live   map[string]*store.AgentSession
	next   int
	// dies: an agent it spawns ends at once, so a later step finds its
	// kept agent dead.
	dies bool
}

type keptSpawn struct {
	task string
	opts AgentSpawnOptions
}

func newKeptAgents() *keptAgents {
	return &keptAgents{fakeWorkflowAgentService: &fakeWorkflowAgentService{}, live: map[string]*store.AgentSession{}}
}

func (f *keptAgents) SpawnWorkflowAgent(_ context.Context, taskID, _ string, opts AgentSpawnOptions) (*store.AgentSession, error) {
	f.next++
	f.spawns = append(f.spawns, keptSpawn{task: taskID, opts: opts})
	session := &store.AgentSession{ID: f.next, TaskID: taskID, TmuxSession: "legato-" + taskID, AgentKind: opts.AgentKind, Status: "running"}
	if !f.dies {
		f.live[taskID] = session
	}
	return session, nil
}

func (f *keptAgents) AgentSessionInSlot(_ context.Context, taskID, slot string) (*store.AgentSession, error) {
	if session := f.live[taskID]; session != nil && slot == store.SlotMain {
		return session, nil
	}
	return nil, store.ErrNotFound
}

func (f *keptAgents) PromptAgent(context.Context, string, string) error { return nil }

// reuseSubject keeps the card's agent through implement, reuses it in
// fix, and has post start a workflow agent of its own.
const reuseSubject = `schema_version: 2
name: fixer
title: Fixer
inputs:
  task: {type: task, required: true}
steps:
  - id: implement
    type: agent.run
    with: {on: "${{ workflow.inputs.task }}", prompt: Build it, agent: some-tool}
  - id: fix
    type: agent.run
    with: {on: "${{ workflow.inputs.task }}", prompt: Fix it, agent: some-tool, reuse: true}
  - id: post
    type: agent.run
    with: {prompt: Post, agent: some-tool}
`

type reuseFixture struct {
	svc    *WorkflowService
	db     *store.Store
	agents *keptAgents
	def    *workflowengine.Definition
}

func newReuseFixture(t *testing.T) reuseFixture {
	t.Helper()
	agents := newKeptAgents()
	svc, db := controlService(t, NewAgentRunExecutor(agents))
	createTask(t, db, "LEG-7")
	return reuseFixture{svc: svc, db: db, agents: agents, def: parseControlWorkflow(t, reuseSubject)}
}

// startTrial starts a real run of the subject as a rotate trial of
// variant (a shadow refuses an agent on a card), its trial row recorded
// when the run is, as LEG-919's start records it.
func (f reuseFixture) startTrial(t *testing.T, variant workflowengine.Variant, steps ...string) *store.WorkflowRunView {
	t.Helper()
	ctx := context.Background()
	trialID := "trial-" + variant.Name
	if err := f.db.InsertEvalTrial(ctx, store.EvalTrial{ID: trialID, EvalName: "fixer-eval", Mode: store.EvalTrialRotate, VariantName: variant.Name, Status: store.EvalTrialPending}); err != nil {
		t.Fatal(err)
	}
	view, err := f.svc.StartEvalRun(ctx, f.def, map[string]string{"task": "LEG-7"}, EvalRunOptions{
		Variant: &RunVariant{Eval: "fixer-eval", Variant: variant, Steps: steps},
		Recorded: func(runID string) error {
			_, err := f.db.SetEvalTrialRun(ctx, trialID, runID)
			return err
		}})
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func (f reuseFixture) trial(t *testing.T, variant string) store.EvalTrial {
	t.Helper()
	trial, err := f.db.GetEvalTrial(context.Background(), "trial-"+variant)
	if err != nil {
		t.Fatal(err)
	}
	return trial
}

// The fake's agents on a card report no wait, so each of the subject's
// steps runs on as soon as it starts: implement, fix, then post.

func TestAReuseStepMessagesALiveKeptAgentAndRespawnsADeadOneWithTheRunsVariant(t *testing.T) {
	t.Parallel()
	f := newReuseFixture(t)
	f.startTrial(t, workflowengine.Variant{Name: "deep", Agent: "other-tool", Tier: "deep"}, "implement")
	// implement's kept agent is alive: fix messages it; post spawns.
	if len(f.agents.spawns) != 2 || f.agents.spawns[0].opts.AgentKind != "other-tool" {
		t.Fatalf("spawns = %+v; want implement's and post's", f.agents.spawns)
	}

	dead := newReuseFixture(t)
	dead.agents.dies = true
	dead.startTrial(t, workflowengine.Variant{Name: "deep", Agent: "other-tool", Tier: "deep", Account: "personal"}, "implement")
	if len(dead.agents.spawns) != 3 {
		t.Fatalf("spawns = %+v; want implement's, fix's respawn and post's", dead.agents.spawns)
	}
	respawn := dead.agents.spawns[1]
	if respawn.task != "LEG-7" || respawn.opts.AgentKind != "other-tool" || respawn.opts.Tier != "deep" || respawn.opts.Account != "personal" {
		t.Fatalf("fix's respawn of the dead kept agent = %+v; want the variant's", respawn)
	}
	if trial := dead.trial(t, "deep"); !strings.Contains(trial.Reason, "post") || strings.Contains(trial.Reason, "fix") {
		t.Fatalf("trial = %s (%s); want mixed by post only", trial.Status, trial.Reason)
	}
}

func TestAnUnlistedStepThatSpawnsAFreshAgentMakesTheTrialMixed(t *testing.T) {
	t.Parallel()
	f := newReuseFixture(t)
	f.startTrial(t, workflowengine.Variant{Name: "deep", Agent: "other-tool", Tier: "deep"}, "implement")
	// post starts a workflow agent of its own, which the variant does not
	// govern: its own tool ran part of the trial.
	post := f.agents.spawns[len(f.agents.spawns)-1]
	if post.opts.AgentKind != "some-tool" {
		t.Fatalf("post spawned with %q; want its own some-tool", post.opts.AgentKind)
	}
	trial := f.trial(t, "deep")
	if trial.Status != store.EvalTrialMixed || !strings.Contains(trial.Reason, "post") {
		t.Fatalf("trial = %s (%s); want mixed naming post", trial.Status, trial.Reason)
	}
}

func TestAListedStepsOwnSpawnsLeaveTheTrialApplied(t *testing.T) {
	t.Parallel()
	f := newReuseFixture(t)
	f.agents.dies = true
	f.startTrial(t, workflowengine.Variant{Name: "deep", Agent: "other-tool", Tier: "deep"}, "implement", "fix", "post")
	for _, spawn := range f.agents.spawns {
		if spawn.opts.AgentKind != "other-tool" {
			t.Fatalf("spawn = %+v", spawn)
		}
	}
	if trial := f.trial(t, "deep"); trial.Status != store.EvalTrialApplied {
		t.Fatalf("trial = %s (%s)", trial.Status, trial.Reason)
	}
}

func TestAReuseStepWhoseDeadAgentWasNotTheVariantsSpawnsFreshAndMixes(t *testing.T) {
	t.Parallel()
	f := newReuseFixture(t)
	f.agents.dies = true
	// The variant lists only post: fix finds no agent of the variant's.
	f.startTrial(t, workflowengine.Variant{Name: "deep", Agent: "other-tool", Tier: "deep"}, "post")
	if respawn := f.agents.spawns[1]; respawn.opts.AgentKind != "some-tool" {
		t.Fatalf("fix respawned with %q; want its own some-tool", respawn.opts.AgentKind)
	}
	if trial := f.trial(t, "deep"); trial.Status != store.EvalTrialMixed || !strings.Contains(trial.Reason, "implement") || !strings.Contains(trial.Reason, "fix") {
		t.Fatalf("trial = %s (%s); want mixed by implement and fix", trial.Status, trial.Reason)
	}
}

func TestTheBaselineIsNeverMixed(t *testing.T) {
	t.Parallel()
	f := newReuseFixture(t)
	f.startTrial(t, workflowengine.Variant{Name: "baseline"}, "implement")
	if trial := f.trial(t, "baseline"); trial.Status != store.EvalTrialApplied {
		t.Fatalf("baseline trial = %s (%s)", trial.Status, trial.Reason)
	}
}

func TestAnInheritedRespawnIsObservedAsTheVariantsAndAnOutsideSpawnIsNot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReuseFixture(t)
	f.agents.dies = true
	view := f.startTrial(t, workflowengine.Variant{Name: "deep", Agent: "other-tool", Tier: "deep"}, "implement")
	run, err := f.db.GetWorkflowRun(ctx, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	attempts := map[string]string{}
	for _, attempt := range run.Attempts {
		attempts[attempt.Path] = attempt.ID
	}
	deep := "deep"
	observedAgent(t, f.db, "ex-implement", view.Run.ID, attempts["implement"], "other-tool", &deep, "", "", "model-d")
	// fix's respawn: its step is not listed, but it took the variant.
	observedAgent(t, f.db, "ex-fix", view.Run.ID, attempts["fix"], "other-tool", &deep, "", "", "model-d")
	// post's own agent ran outside the variant.
	base := ""
	observedAgent(t, f.db, "ex-post", view.Run.ID, attempts["post"], "some-tool", &base, "", "", "model-s")

	got, err := ObserveRunVariant(ctx, f.db, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Executions != 2 || len(got.Agents) != 1 || got.Agents[0] != "other-tool" || len(got.Models) != 1 || got.Models[0] != "model-d" {
		t.Fatalf("observed = %+v; want implement's and fix's other-tool only", got)
	}
}
