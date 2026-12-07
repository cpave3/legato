package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Shadow start (LEG-919, spec LEG-905 § Shadow): a primary run of a
// workflow a loaded shadow eval covers gets one shadow trial, which starts
// a shadow run of the same definition, inputs and schedule time off the
// schedule tick. Tests drive it with fake triggers and executors; live
// triggers reach it while ShadowStartEnabled is on.

const shadowedWorkflow = `schema_version: 2
name: morning
title: Morning
inputs:
  at: {type: string, required: true}
on:
  schedule:
    every: weekdays
    at: "09:00"
    inputs:
      at: ${{ schedule.time }}
steps:
  - id: post
    type: chat.message.send
    with: {bot: slack, channel: C1, text: "Report for ${{ workflow.inputs.at }}"}
`

const shadowEval = `name: morning
kind: live
subject: { workflow: morning, step: post }
mode: shadow
variants: [{ name: baseline }, { name: fallback, profile: Fallback }, { name: thrifty, profile: Thrifty }]
scorers:
  - { name: posted, kind: check, at: run, type: pass, check: { field: "steps.post.effects[0].payload.text", empty: false } }
`

type shadowStartFixture struct {
	db          *store.Store
	workflows   *WorkflowService
	coordinator *WorkflowTriggerCoordinator
	shadows     *EvalShadows
	chat        *byStepExecutor
	definition  *workflowengine.Definition
	evals       string
	sandboxOn   bool
	max         int
}

func newShadowStartFixture(t *testing.T, enabled bool, extra ...WorkflowExecutor) *shadowStartFixture {
	t.Helper()
	return newShadowStartFixtureWith(t, enabled, nil, extra...)
}

// newShadowStartFixtureWith is newShadowStartFixture with pre-start checks
// made from the fixture (budgets, LEG-920).
func newShadowStartFixtureWith(t *testing.T, enabled bool, preStart func(*shadowStartFixture) []EvalTrialCheck, extra ...WorkflowExecutor) *shadowStartFixture {
	t.Helper()
	var configure func(*shadowStartFixture, *EvalShadowOptions)
	if preStart != nil {
		configure = func(f *shadowStartFixture, opts *EvalShadowOptions) { opts.PreStart = preStart(f) }
	}
	return newShadowStartFixtureOpts(t, enabled, configure, extra...)
}

// newShadowStartFixtureOpts is newShadowStartFixture with the shadow
// options set from the fixture by configure.
func newShadowStartFixtureOpts(t *testing.T, enabled bool, configure func(*shadowStartFixture, *EvalShadowOptions), extra ...WorkflowExecutor) *shadowStartFixture {
	t.Helper()
	chat := &byStepExecutor{typeName: ChatSendStepType, failures: map[string][]error{}, outputs: map[string]map[string]any{"post": {"message_id": "m1"}}}
	workflows, db := controlService(t, append([]WorkflowExecutor{chat}, extra...)...)
	f := &shadowStartFixture{db: db, workflows: workflows, chat: chat, evals: t.TempDir(), sandboxOn: true, max: 2}
	f.definition = parseControlWorkflow(t, shadowedWorkflow)
	f.writeEval(t, shadowEval)
	f.coordinator = NewWorkflowTriggerCoordinator(db, workflows, func() workflowengine.DiscoveryResult {
		return workflowengine.DiscoveryResult{Definitions: []*workflowengine.Definition{f.definition}}
	})
	f.coordinator.SetHostZone(time.UTC)
	opts := EvalShadowOptions{
		Evals: func(context.Context) []workflowengine.LoadedEval {
			return workflowengine.LoadEvals(workflowengine.EvalLoad{
				Folders:   []workflowengine.Folder{{ID: workflowengine.XDGEvalFolder, Path: f.evals}},
				Workflows: []*workflowengine.Definition{f.definition},
			})
		},
		SandboxOn:     func(context.Context) bool { return f.sandboxOn },
		MaxConcurrent: func(context.Context) int { return f.max },
	}
	if enabled {
		opts.Enabled = func() bool { return true }
	}
	if configure != nil {
		configure(f, &opts)
	}
	f.shadows = NewEvalShadows(db, workflows, opts)
	workflows.OnRunCreated(f.shadows)
	workflows.OnRunEnded(f.shadows)
	return f
}

func (f *shadowStartFixture) writeEval(t *testing.T, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.evals, "morning.eval.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// due fires the schedule's due time as the tick would, and returns the
// primary run it started.
func (f *shadowStartFixture) due(t *testing.T, at time.Time) *store.WorkflowRunView {
	t.Helper()
	ctx := context.Background()
	request, err := f.coordinator.Fire(ctx, TriggerEvent{Definition: f.definition, Kind: workflowengine.TriggerSchedule,
		Key: at.UTC().Format(time.RFC3339), Item: at.UTC().Format(time.RFC3339),
		Context: map[string]any{"schedule": map[string]any{"time": at.UTC().Format(time.RFC3339)}}, At: at})
	if err != nil {
		t.Fatal(err)
	}
	if request == nil || request.RunID == "" {
		t.Fatalf("the due time started no run: %+v", request)
	}
	view, err := f.db.GetWorkflowRun(ctx, request.RunID)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func (f *shadowStartFixture) trials(t *testing.T) []store.EvalTrial {
	t.Helper()
	trials, err := f.shadows.Trials(context.Background(), "morning", 0)
	if err != nil {
		t.Fatal(err)
	}
	return trials
}

func (f *shadowStartFixture) only(t *testing.T) store.EvalTrial {
	t.Helper()
	trials := f.trials(t)
	if len(trials) != 1 {
		t.Fatalf("trials = %+v, want one", trials)
	}
	return trials[0]
}

func (f *shadowStartFixture) runOf(t *testing.T, trial store.EvalTrial) *store.WorkflowRunView {
	t.Helper()
	if trial.RunID == nil {
		t.Fatalf("trial %s has no run (%s %s)", trial.ID, trial.Status, trial.Reason)
	}
	view, err := f.db.GetWorkflowRun(context.Background(), *trial.RunID)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

// AC 19: the shadow starts after the primary on the same definition,
// inputs and schedule time, runs the first non-baseline variant, is marked
// as a shadow, and the fake Slack receives only the primary's post.
func TestAShadowStartsAfterItsPrimaryOnTheSameWork(t *testing.T) {
	t.Parallel()
	f := newShadowStartFixture(t, true)
	ctx := context.Background()
	at := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	primary := f.due(t, at)

	trial := f.only(t)
	if trial.Status != store.EvalTrialPending || trial.RunID != nil || trial.PrimaryRunID != primary.Run.ID || trial.Mode != store.TrialShadow {
		t.Fatalf("before the start, trial = %+v", trial)
	}
	if trial.DueAt != at.Format(time.RFC3339) {
		t.Fatalf("trial due at %q, want the primary's schedule time", trial.DueAt)
	}
	f.shadows.StartPending(ctx)

	trial = f.only(t)
	if trial.Status != store.EvalTrialApplied || trial.VariantName != "fallback" {
		t.Fatalf("after the start, trial = %+v", trial)
	}
	shadow := f.runOf(t, trial)
	if shadow.Run.TrialMode != store.TrialShadow || shadow.Run.DefinitionDigest != primary.Run.DefinitionDigest || shadow.Run.InputsJSON != primary.Run.InputsJSON {
		t.Fatalf("shadow %+v\nprimary %+v", shadow.Run, primary.Run)
	}
	bound, err := RunVariantOf(ctx, f.db, shadow.Run.ID)
	if err != nil || bound == nil || bound.Eval != "morning" || bound.Variant.Name != "fallback" {
		t.Fatalf("shadow's variant = %+v, %v", bound, err)
	}
	task, err := f.db.GetTask(ctx, shadow.Run.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	metadata, _ := store.ParseTaskMetadata(task.Metadata)
	legato, _ := metadata["legato"].(map[string]any)
	mark, _ := legato[EvalShadowMarkKey].(map[string]any)
	if mark["eval"] != "morning" || mark["trial"] != trial.ID {
		t.Fatalf("shadow task metadata = %+v", metadata)
	}
	if n := len(f.chat.starts); n != 1 || f.chat.starts[0].RunID != primary.Run.ID {
		t.Fatalf("Slack was asked to post %d times (%+v), want once for the primary", n, f.chat.starts)
	}
	effects, err := f.db.ListCapturedWorkflowStepEffects(ctx, shadow.Run.ID)
	if err != nil || len(effects) != 1 || !strings.Contains(effects[0].Payload, at.Format(time.RFC3339)) {
		t.Fatalf("shadow's captured effects = %+v, %v", effects, err)
	}

	// The next primary takes the variant with fewest completed shadows.
	f.due(t, at.Add(24*time.Hour))
	f.shadows.StartPending(ctx)
	if latest := f.trials(t)[0]; latest.VariantName != "thrifty" || latest.Status != store.EvalTrialApplied {
		t.Fatalf("second trial = %+v, want thrifty", latest)
	}
}

// AC 23: a shadow is skipped, its reason recorded, with the sandbox off or
// at evals.max_concurrent.
func TestAShadowIsSkippedWithItsReason(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	at := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)

	off := newShadowStartFixture(t, true)
	off.sandboxOn = false
	off.due(t, at)
	off.shadows.StartPending(ctx)
	if trial := off.only(t); trial.Status != store.EvalTrialSkipped || trial.Reason != EvalSkipSandboxOff || trial.RunID != nil {
		t.Fatalf("sandbox off: trial = %+v", trial)
	}

	full := newShadowStartFixture(t, true)
	full.max = 1
	full.due(t, at)                // its trial holds the one place while pending
	full.due(t, at.Add(time.Hour)) // another primary while it does
	trials := full.trials(t)
	if len(trials) != 2 || trials[0].Status != store.EvalTrialSkipped || trials[0].Reason != EvalSkipMaxConcurrent || trials[1].Status != store.EvalTrialPending {
		t.Fatalf("at max_concurrent: trials = %+v", trials)
	}
}

// A restart and its reconcile never start a second shadow for one primary:
// the trial is made once, and started once.
func TestOnePrimaryGetsOneShadowWhateverReconciles(t *testing.T) {
	t.Parallel()
	f := newShadowStartFixture(t, true)
	ctx := context.Background()
	primary := f.due(t, time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC))
	// A second process (or a replay) is told of the same primary.
	f.shadows.RunCreated(ctx, WorkflowRunCreated{Run: primary.Run, RawInputs: map[string]string{"at": "x"}})
	f.shadows.StartPending(ctx)
	f.shadows.StartPending(ctx)
	trial := f.only(t)
	runs, err := f.db.ListWorkflowRuns(ctx, store.WorkflowRunFilter{})
	if err != nil {
		t.Fatal(err)
	}
	shadows := 0
	for _, run := range runs {
		if run.TrialMode == store.TrialShadow {
			shadows++
		}
	}
	if shadows != 1 || trial.RunID == nil {
		t.Fatalf("%d shadow runs, trial %+v", shadows, trial)
	}

	// A run made for a trial whose row never heard of it (the process
	// stopped between the two) is adopted, never doubled.
	g := newShadowStartFixture(t, true)
	g.due(t, time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC))
	pending := g.only(t)
	orphan, err := g.workflows.StartEvalRun(WithEvalRun(ctx, EvalShadowMarkKey, EvalMark{Eval: "morning", Trial: pending.ID}),
		g.definition, map[string]string{"at": "x"}, EvalRunOptions{TrialMode: store.TrialShadow})
	if err != nil {
		t.Fatal(err)
	}
	g.shadows.StartPending(ctx)
	if trial := g.only(t); trial.RunID == nil || *trial.RunID != orphan.Run.ID || trial.Status != store.EvalTrialApplied {
		t.Fatalf("trial = %+v, want the orphan run %s adopted", trial, orphan.Run.ID)
	}
}

// Story 8: editing the eval after a trial is made does not change it: the
// trial starts from its own snapshot.
func TestEditingTheEvalAfterATrialStartsChangesNotThatTrial(t *testing.T) {
	t.Parallel()
	f := newShadowStartFixture(t, true)
	ctx := context.Background()
	f.due(t, time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC))
	before := f.only(t)
	f.writeEval(t, strings.Replace(shadowEval, "profile: Fallback", "profile: Other", 1))
	f.shadows.StartPending(ctx)
	trial := f.only(t)
	if trial.EvalDigest != before.EvalDigest {
		t.Fatalf("the trial's digest changed: %s → %s", before.EvalDigest, trial.EvalDigest)
	}
	bound, err := RunVariantOf(ctx, f.db, f.runOf(t, trial).Run.ID)
	if err != nil || bound.Variant.Profile != "Fallback" {
		t.Fatalf("the shadow ran %+v (%v), want the snapshot's Fallback", bound, err)
	}
	var snapshot workflowengine.Eval
	if err := json.Unmarshal([]byte(trial.EvalJSON), &snapshot); err != nil || snapshot.Variants[1].Profile != "Fallback" {
		t.Fatalf("snapshot = %+v, %v", snapshot.Variants, err)
	}
}

// Live shadows are on (LEG-922, once the budget, the read-only agent and
// the engram copy were in place), and the gate still fails closed: with
// shadow start off, a loaded shadow eval makes no trial and starts no
// shadow.
func TestShadowsStartOnlyWhileShadowStartIsOn(t *testing.T) {
	t.Parallel()
	if !ShadowStartEnabled {
		t.Fatal("ShadowStartEnabled is off: live triggers start no shadow")
	}
	if note := EvalShadowStartNote(&workflowengine.Eval{Mode: workflowengine.EvalModeShadow}); note != "" {
		t.Fatalf("a shadow eval still says %q", note)
	}
	f := newShadowStartFixture(t, false)
	f.due(t, time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC))
	f.shadows.StartPending(context.Background())
	if trials := f.trials(t); len(trials) != 0 {
		t.Fatalf("trials = %+v, want none while shadow start is off", trials)
	}
	if n := len(f.chat.starts); n != 1 {
		t.Fatalf("Slack asked %d times, want only the primary's", n)
	}
}

const shadowedAgentWorkflow = `schema_version: 2
name: morning
title: Morning
inputs:
  at: {type: string, required: false}
steps:
  - id: post
    type: agent.run
    with: {prompt: Check}
`

// refusingSpawner refuses every agent with err.
type refusingSpawner struct {
	*fakeWorkflowAgentService
	err error
}

func (r refusingSpawner) SpawnWorkflowAgent(context.Context, string, string, AgentSpawnOptions) (*store.AgentSession, error) {
	return nil, r.err
}

// A trial's agent refused for infrastructure (the sandbox off, no broker,
// any other refused spawn) fails its step with a code, and the trial ends
// unscored: infra.
func TestATrialWhoseAgentIsRefusedEndsUnscoredInfra(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err  error
		code string
	}{
		{ErrTrialNeedsSandbox, "sandbox_off"},
		{ErrSandboxNoBroker, "no_broker"},
		{os.ErrPermission, "spawn_refused"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			t.Parallel()
			f := newShadowStartFixture(t, true, NewAgentRunExecutor(refusingSpawner{&fakeWorkflowAgentService{}, tc.err}))
			f.definition = parseControlWorkflow(t, shadowedAgentWorkflow)
			ctx := context.Background()
			primary, err := f.workflows.Start(ctx, f.definition, map[string]string{"at": "now"})
			if err != nil {
				t.Fatal(err)
			}
			if code := stepOf(t, primary, "post").ErrorCode; code != "" {
				t.Fatalf("a real run's refused agent has code %q: only a trial's is coded", code)
			}
			f.shadows.StartPending(ctx)
			trial := f.only(t)
			if trial.Status != store.EvalTrialUnscored || trial.Reason != "infra: "+tc.code {
				t.Fatalf("trial = %+v", trial)
			}
			if code := stepOf(t, f.runOf(t, trial), "post").ErrorCode; code != tc.code {
				t.Fatalf("shadow step code = %q, want %q", code, tc.code)
			}
		})
	}
}
