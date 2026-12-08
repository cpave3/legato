package service

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// spawnRecorder is a fake agent spawner that keeps every spawn's options
// by the step that asked for it (LEGATO_WORKFLOW_STEP_ID).
type spawnRecorder struct {
	*fakeWorkflowAgentService
	byStep map[string]AgentSpawnOptions
	// refuse, when set, is the error every spawn fails with.
	refuse error
}

func newSpawnRecorder() *spawnRecorder {
	return &spawnRecorder{fakeWorkflowAgentService: &fakeWorkflowAgentService{}, byStep: map[string]AgentSpawnOptions{}}
}

func (f *spawnRecorder) SpawnWorkflowAgent(ctx context.Context, taskID, name string, opts AgentSpawnOptions) (*store.AgentSession, error) {
	if f.refuse != nil {
		return nil, f.refuse
	}
	f.byStep[opts.ExtraEnv["LEGATO_WORKFLOW_STEP_ID"]] = opts
	return f.fakeWorkflowAgentService.SpawnWorkflowAgent(ctx, taskID, name, opts)
}

// variantMacros are macros by name, sent as they are.
type variantMacros map[string]MacroEntry

func (m variantMacros) Get(_ context.Context, name string) (MacroEntry, error) {
	if macro, ok := m[name]; ok {
		return macro, nil
	}
	return MacroEntry{}, store.ErrNotFound
}

func (m variantMacros) Message(_ context.Context, text, _ string, _ *MacroPR) (string, error) {
	return text, nil
}

// variantSubject has a subject step that names its own tool, tier and
// account, and takes a macro that names others, then a step no variant
// lists.
const variantSubject = `schema_version: 2
name: health-check
title: Health check
steps:
  - id: check
    type: agent.run
    with: { macro: pinned, agent: some-tool, tier: fast, account: work }
  - id: post
    type: agent.run
    with: { prompt: Post, agent: some-tool, tier: fast }
`

func variantFixture(t *testing.T) (*WorkflowService, *store.Store, *spawnRecorder, *workflowengine.Definition) {
	t.Helper()
	macros := variantMacros{"pinned": {Macro: config.Macro{Keys: "Check", Agent: "macro-tool", Tier: "macro-tier", Account: "work"}}}
	spawner := newSpawnRecorder()
	executor := NewAgentRunExecutor(spawner)
	executor.SetMacros(macros)
	svc, s := controlService(t, executor)
	return svc, s, spawner, parseControlWorkflow(t, variantSubject)
}

func TestAVariantOverridesTheStepTheMacroAndTheProfileAtSpawnOfTheSubjectStep(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		variant workflowengine.Variant
		want    AgentSpawnOptions
	}{
		{"agent and tier", workflowengine.Variant{Name: "deep", Agent: "other-tool", Tier: "deep"}, AgentSpawnOptions{AgentKind: "other-tool", Tier: "deep"}},
		{"agent, tier and account", workflowengine.Variant{Name: "deep", Agent: "other-tool", Tier: "deep", Account: "personal"}, AgentSpawnOptions{AgentKind: "other-tool", Tier: "deep", Account: "personal"}},
		{"profile", workflowengine.Variant{Name: "fallback", Profile: "Fallback"}, AgentSpawnOptions{UsageProfile: "Fallback"}},
		// LEG-1031: a tool alone is its default model, the step's tier and
		// account cleared; with a model, that model.
		{"agent alone", workflowengine.Variant{Name: "plain", Agent: "other-tool"}, AgentSpawnOptions{AgentKind: "other-tool"}},
		{"agent and model", workflowengine.Variant{Name: "sol", Agent: "chimera", Model: "manticore/sol"}, AgentSpawnOptions{AgentKind: "chimera", Model: "manticore/sol"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			svc, _, spawner, def := variantFixture(t)
			_, err := svc.StartEvalRun(context.Background(), def, nil, EvalRunOptions{Variant: &RunVariant{Eval: "health", Variant: tc.variant, Steps: []string{"check"}}})
			if err != nil {
				t.Fatal(err)
			}
			got := spawner.byStep["check"]
			if got.AgentKind != tc.want.AgentKind || got.Tier != tc.want.Tier || got.Model != tc.want.Model || got.Account != tc.want.Account || got.UsageProfile != tc.want.UsageProfile {
				t.Fatalf("check spawned with agent=%q tier=%q model=%q account=%q profile=%q; want %+v", got.AgentKind, got.Tier, got.Model, got.Account, got.UsageProfile, tc.want)
			}
		})
	}
}

func TestAVariantLeavesStepsItDoesNotListAndTheBaselineChangesNothing(t *testing.T) {
	t.Parallel()
	svc, _, spawner, def := variantFixture(t)
	ctx := context.Background()
	if _, err := svc.StartEvalRun(ctx, def, nil, EvalRunOptions{Variant: &RunVariant{Eval: "health", Variant: workflowengine.Variant{Name: "deep", Agent: "other-tool", Tier: "deep"}, Steps: []string{"check"}}}); err != nil {
		t.Fatal(err)
	}
	// The run waits on check's agent; post has not started. Start a
	// baseline run, and compare check's spawn with a plain run's.
	plainSvc, _, plain, plainDef := variantFixture(t)
	if _, err := plainSvc.Start(ctx, plainDef, nil); err != nil {
		t.Fatal(err)
	}
	baselineSvc, _, baseline, baselineDef := variantFixture(t)
	if _, err := baselineSvc.StartEvalRun(ctx, baselineDef, nil, EvalRunOptions{Variant: &RunVariant{Eval: "health", Variant: workflowengine.Variant{Name: "baseline"}, Steps: []string{"check"}}}); err != nil {
		t.Fatal(err)
	}
	want, got := plain.byStep["check"], baseline.byStep["check"]
	if got.AgentKind != want.AgentKind || got.Tier != want.Tier || got.Account != want.Account || got.UsageProfile != "" {
		t.Fatalf("baseline spawn = %q/%q/%q/%q, plain = %q/%q/%q", got.AgentKind, got.Tier, got.Account, got.UsageProfile, want.AgentKind, want.Tier, want.Account)
	}
	if spawner.byStep["check"].AgentKind != "other-tool" {
		t.Fatalf("variant spawn = %+v", spawner.byStep["check"])
	}
}

func TestAVariantAppliesToAListedStepInALoopsPass(t *testing.T) {
	t.Parallel()
	spawner := newSpawnRecorder()
	svc, _ := controlService(t, NewAgentRunExecutor(spawner))
	def := parseControlWorkflow(t, `schema_version: 2
name: passes
title: Passes
steps:
  - id: each
    loop: { repeat: true, max: 2 }
    steps:
      - id: work
        type: agent.run
        with: { prompt: Work, agent: some-tool, tier: fast }
`)
	if _, err := svc.StartEvalRun(context.Background(), def, nil, EvalRunOptions{Variant: &RunVariant{Eval: "passes", Variant: workflowengine.Variant{Name: "deep", Agent: "other-tool", Tier: "deep"}, Steps: []string{"each/work"}}}); err != nil {
		t.Fatal(err)
	}
	for path, opts := range spawner.byStep {
		if opts.AgentKind != "other-tool" {
			t.Fatalf("%s spawned with %q", path, opts.AgentKind)
		}
	}
	if len(spawner.byStep) == 0 {
		t.Fatal("no spawn")
	}
}

func TestAVariantIsBoundToTheRunAndLeavesTheDefinitionAndItsDigest(t *testing.T) {
	t.Parallel()
	svc, s, _, def := variantFixture(t)
	ctx := context.Background()
	plain, err := svc.Start(ctx, def, nil)
	if err != nil {
		t.Fatal(err)
	}
	bound := RunVariant{Eval: "health", Variant: workflowengine.Variant{Name: "deep", Agent: "other-tool", Tier: "deep"}, Steps: []string{"check"}}
	varied, err := svc.StartEvalRun(ctx, def, nil, EvalRunOptions{Variant: &bound})
	if err != nil {
		t.Fatal(err)
	}
	if varied.Run.DefinitionDigest != plain.Run.DefinitionDigest || varied.Run.DefinitionJSON != plain.Run.DefinitionJSON {
		t.Fatalf("digest %s, want %s", varied.Run.DefinitionDigest, plain.Run.DefinitionDigest)
	}
	got, err := RunVariantOf(ctx, s, varied.Run.ID)
	if err != nil || got == nil || got.Variant != bound.Variant || got.Eval != "health" || len(got.Steps) != 1 {
		t.Fatalf("RunVariantOf = %+v, %v", got, err)
	}
	if none, err := RunVariantOf(ctx, s, plain.Run.ID); err != nil || none != nil {
		t.Fatalf("plain run's variant = %+v, %v", none, err)
	}
}

func TestAnEvalRunRefusesAWrongTrialMode(t *testing.T) {
	t.Parallel()
	svc, _, spawner, def := variantFixture(t)
	if _, err := svc.StartEvalRun(context.Background(), def, nil, EvalRunOptions{TrialMode: "rotate"}); err == nil || len(spawner.byStep) != 0 {
		t.Fatalf("err = %v, spawns = %d", err, len(spawner.byStep))
	}
}

// observedAgent records an agent of a run as the agent service would: its
// execution, its account and profile on its usage span, and the models its
// requests named.
func observedAgent(t *testing.T, s *store.Store, id, runID, attemptID, kind string, tier *string, account, profile string, models ...string) {
	t.Helper()
	ctx := context.Background()
	if err := s.CreateExecution(ctx, store.Execution{ID: id, Kind: store.ExecutionWorkflowAgent, Status: "running", WorkflowRunID: runID, WorkflowAttemptID: attemptID, AgentKind: kind, LaunchTier: tier, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if account != "" {
		if err := s.PutExecutionAccount(ctx, id, store.AgentAccountIdentity{Provider: kind, Account: account}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddUsageSpan(ctx, store.UsageSpan{ExecutionID: id, StartedAt: time.Now(), AttemptID: attemptID, Profile: profile}); err != nil {
		t.Fatal(err)
	}
	var events []store.UsageEvent
	for i, model := range models {
		events = append(events, store.UsageEvent{ExecutionID: id, At: time.Now(), Tool: kind, Model: model, RequestID: id + "-" + model + "-" + string(rune('a'+i)), InputTokens: 1})
	}
	if err := s.RecordUsageEvents(ctx, events); err != nil {
		t.Fatal(err)
	}
}

func TestARunsObservedVariantIsWhatItsVariantStepsAgentsRan(t *testing.T) {
	t.Parallel()
	svc, s, _, def := variantFixture(t)
	ctx := context.Background()
	view, err := svc.StartEvalRun(ctx, def, nil, EvalRunOptions{Variant: &RunVariant{Eval: "health", Variant: workflowengine.Variant{Name: "fallback", Profile: "Fallback"}, Steps: []string{"check"}}})
	if err != nil {
		t.Fatal(err)
	}
	deep := "deep"
	observedAgent(t, s, "ex-check", view.Run.ID, view.Attempts[0].ID, "other-tool", &deep, "work", "Fallback", "model-b", "model-a", "model-b")
	// An agent of the run outside the variant's steps is not the variant's.
	observedAgent(t, s, "ex-other", view.Run.ID, "", "some-tool", &deep, "", "Primary", "model-c")

	got, err := ObserveRunVariant(ctx, s, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := ObservedVariant{Agents: []string{"other-tool"}, Tiers: []string{"deep"}, Models: []string{"model-a", "model-b"}, Accounts: []string{"work"}, Profiles: []string{"Fallback"}, Executions: 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("observed = %+v, want %+v", got, want)
	}
}

func TestARunWithNoVariantIsObservedOverAllItsAgentsAndAnUnrecordedTierIsUnknown(t *testing.T) {
	t.Parallel()
	svc, s, _, def := variantFixture(t)
	ctx := context.Background()
	view, err := svc.Start(ctx, def, nil)
	if err != nil {
		t.Fatal(err)
	}
	base := ""
	observedAgent(t, s, "ex-1", view.Run.ID, view.Attempts[0].ID, "some-tool", nil, "", "")
	observedAgent(t, s, "ex-2", view.Run.ID, "", "some-tool", &base, "", "")
	got, err := ObserveRunVariant(ctx, s, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := ObservedVariant{Agents: []string{"some-tool"}, Tiers: []string{"", UnknownTier}, Executions: 2}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("observed = %+v, want %+v", got, want)
	}
}
