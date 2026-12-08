package service

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// The facts a trial is scored on (LEG-908, spec LEG-905): each attempt's
// outputs, its tier, its execution's tool version and launch tier, the
// window its tokens are charged in, and a plan's execution.

// trialFactsFixture is a run of agent steps whose agents the real agent service
// starts in a fake tmux, with a tool named fake that launches and reports
// toolVersion.
type trialFactsFixture struct {
	agents    AgentService
	store     *store.Store
	tmux      *mockTmux
	workflows *WorkflowService
}

func newTrialFactsFixture(t *testing.T, toolVersion string) trialFactsFixture {
	t.Helper()
	s := newLaunchTestStore(t)
	mt := newMockTmux()
	agents := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{
		Adapter: &fakeAdapter{name: "fake", launchFn: func(map[string]string, string, string, string) string { return "fake-tool" }},
		ToolVersion: func(_ context.Context, tool string) string {
			if tool != "fake" {
				return ""
			}
			return toolVersion
		},
		DisablePeerAwareness: true,
	})
	runner := NewWorkflowAgentRunner(agents, s)
	run := NewAgentRunExecutor(runner)
	workflows := NewWorkflowServiceWithOutputs(s, []WorkflowExecutor{run, NewAgentMessageExecutor(runner, s)}, t.TempDir())
	return trialFactsFixture{agents: agents, store: s, tmux: mt, workflows: workflows}
}

func (f trialFactsFixture) start(t *testing.T, yaml string, inputs map[string]string) *store.WorkflowRunView {
	t.Helper()
	def, err := workflowengine.Parse("facts.yaml", []byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	view, err := f.workflows.Start(context.Background(), def, inputs)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

// execution is the execution of an attempt's agent session.
func (f trialFactsFixture) execution(t *testing.T, attempt store.WorkflowStepAttempt) *store.Execution {
	t.Helper()
	ctx := context.Background()
	if attempt.AgentSessionID == nil {
		t.Fatalf("attempt %+v has no agent session", attempt)
	}
	session, err := f.store.GetAgentSessionByID(ctx, *attempt.AgentSessionID)
	if err != nil {
		t.Fatal(err)
	}
	execution, err := f.store.GetExecution(ctx, session.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	return execution
}

func attemptOutputs(t *testing.T, attempt store.WorkflowStepAttempt) map[string]any {
	t.Helper()
	if attempt.OutputsJSON == nil {
		t.Fatalf("attempt %d kept no outputs", attempt.AttemptNumber)
	}
	var outputs map[string]any
	if err := json.Unmarshal([]byte(*attempt.OutputsJSON), &outputs); err != nil {
		t.Fatal(err)
	}
	return outputs
}

func TestARetriedStepKeepsEachAttemptsOutputsAndShowsTheLatest(t *testing.T) {
	t.Parallel()
	db, _ := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	defer db.Close()
	ctx := context.Background()
	definition, err := workflowengine.Parse("test.yaml", []byte(`
schema_version: 1
name: retry
title: Retry
steps:
  - id: run
    title: Run
    type: agent.run
    with: {prompt: run}
    outputs:
      summary: {type: string}
`))
	if err != nil {
		t.Fatal(err)
	}
	executor := &fakeWorkflowExecutor{typeName: "agent.run", result: WorkflowExecutionResult{Status: "waiting_agent"}}
	svc := NewWorkflowServiceWithOutputs(db, []WorkflowExecutor{executor}, t.TempDir())
	view, err := svc.Start(ctx, definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Attempts[0].OutputsJSON != nil {
		t.Fatalf("a running attempt has outputs %q", *view.Attempts[0].OutputsJSON)
	}
	if _, err := svc.Fail(ctx, view.Run.ID, "run", view.Attempts[0].ID, "the build broke"); err != nil {
		t.Fatal(err)
	}
	if view, err = svc.Retry(ctx, view.Run.ID, "run", false); err != nil {
		t.Fatal(err)
	}
	if view, err = svc.Complete(ctx, view.Run.ID, "run", view.Attempts[1].ID, map[string]string{"summary": "fixed"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(view.Attempts) != 2 {
		t.Fatalf("attempts = %+v", view.Attempts)
	}
	if first := attemptOutputs(t, view.Attempts[0]); first["error"] != "the build broke" {
		t.Fatalf("first attempt's outputs = %v; want its failure", first)
	}
	if second := attemptOutputs(t, view.Attempts[1]); second["summary"] != "fixed" {
		t.Fatalf("second attempt's outputs = %v", second)
	}
	var shown map[string]any
	if err := json.Unmarshal([]byte(view.Steps[0].OutputsJSON), &shown); err != nil || shown["summary"] != "fixed" {
		t.Fatalf("the step shows %q; want the latest attempt's", view.Steps[0].OutputsJSON)
	}
}

const tierStep = `
schema_version: 1
name: facts
title: Facts
steps:
 - id: run
   title: Run
   type: agent.run
   with: {prompt: Work, agent: fake%s}
`

func TestAnAttemptRecordsItsTierAndItsExecutionTheToolVersionAndLaunchTier(t *testing.T) {
	t.Parallel()
	f := newTrialFactsFixture(t, "2.1.326")
	view := f.start(t, fmt.Sprintf(tierStep, ", tier: fast"), nil)
	attempt := view.Attempts[0]
	if attempt.Status != "waiting_agent" || attempt.Tier != "fast" {
		t.Fatalf("attempt = %+v; want it waiting at tier fast", attempt)
	}
	execution := f.execution(t, attempt)
	if execution.LaunchTier == nil || *execution.LaunchTier != "fast" {
		t.Fatalf("execution launch tier = %v; want fast", execution.LaunchTier)
	}
	if execution.ToolVersion == nil || *execution.ToolVersion != "2.1.326" {
		t.Fatalf("execution tool version = %v; want 2.1.326", execution.ToolVersion)
	}
}

// A launch with no tier is recorded as one (the base launch arguments), not
// as unknown; a tool whose version is not known has none recorded.
func TestALaunchWithNoTierAndAnUnknownVersionRecordsJustThat(t *testing.T) {
	t.Parallel()
	f := newTrialFactsFixture(t, "")
	view := f.start(t, fmt.Sprintf(tierStep, ""), nil)
	execution := f.execution(t, view.Attempts[0])
	if execution.LaunchTier == nil || *execution.LaunchTier != "" {
		t.Fatalf("execution launch tier = %v; want recorded as none", execution.LaunchTier)
	}
	if execution.ToolVersion != nil {
		t.Fatalf("execution tool version = %q; want unknown", *execution.ToolVersion)
	}
}

func TestAReuseAttemptReadsItsTierFromItsExecution(t *testing.T) {
	t.Parallel()
	f := newTrialFactsFixture(t, "1.0.0")
	ctx := context.Background()
	createTask(t, f.store, "LEG-7")
	f.tmux.mu.Lock()
	f.tmux.paneCommands = map[string]string{"legato-LEG-7": "fake"}
	f.tmux.mu.Unlock()
	if err := f.agents.SpawnAgent(ctx, "LEG-7", 0, 0, AgentSpawnOptions{AgentKind: "fake", Tier: "deep"}); err != nil {
		t.Fatal(err)
	}
	view := f.start(t, `
schema_version: 2
name: reuse
title: Reuse
inputs:
  task: {type: task, required: true}
steps:
 - id: implement
   title: Implement
   type: agent.run
   with: {on: "${{ workflow.inputs.task }}", prompt: Build it, reuse: true}
`, map[string]string{"task": "LEG-7"})
	if attempt := view.Attempts[0]; attempt.Status != "waiting_agent" || attempt.Tier != "deep" {
		t.Fatalf("attempt = %+v; want it on the running agent, at its tier deep", attempt)
	}
}

func TestAKeptAgentsRequestsAfterItsStepEndedAreNotChargedToTheStep(t *testing.T) {
	t.Parallel()
	f := newTrialFactsFixture(t, "1.0.0")
	ctx := context.Background()
	view := f.start(t, fmt.Sprintf(tierStep, ", keep: true"), nil)
	attempt := view.Attempts[0]
	execution := f.execution(t, attempt)
	request := 0
	use := func(at time.Time) {
		t.Helper()
		request++
		if err := f.store.RecordUsageEvents(ctx, []store.UsageEvent{{ExecutionID: execution.ID, At: at, Tool: "fake", Model: "m",
			RequestID: fmt.Sprintf("r-%d", request), InputTokens: 100}}); err != nil {
			t.Fatal(err)
		}
	}
	use(time.Now())
	done, err := f.workflows.Complete(ctx, view.Run.ID, "run", attempt.ID, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if done.Run.Status != "succeeded" {
		t.Fatalf("run = %s", done.Run.Status)
	}
	if _, err := f.store.GetAgentSessionByID(ctx, *attempt.AgentSessionID); err != nil {
		t.Fatalf("the kept agent is gone: %v", err)
	}
	use(time.Now().Add(time.Second))
	day := time.Now()
	midnight := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.Local)
	report, err := NewTokenUsageReports(f.store).Report(ctx, UsageQuery{From: midnight, To: midnight.AddDate(0, 0, 1), GroupBy: UsageByStep})
	if err != nil {
		t.Fatal(err)
	}
	steps := map[string]int{}
	for _, row := range report.Rows {
		steps[row.Key] += row.Requests
	}
	if steps["facts/run"] != 1 || report.Totals.Requests != 2 {
		t.Fatalf("requests by step = %v (of %d); want the step charged its one request only", steps, report.Totals.Requests)
	}
}

func TestAPlanAnAgentProposesRecordsItsExecution(t *testing.T) {
	t.Parallel()
	s := newLaunchTestStore(t)
	ctx := context.Background()
	createTask(t, s, "LEG-7")
	if err := s.CreateExecution(ctx, store.Execution{ID: "ex-proposer", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning,
		TaskID: "LEG-7", ExecutionTaskID: "LEG-7", AgentKind: "fake", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	plans := NewPlanService(s, nil, nil)
	submit := func(name, executionID string) *PlanView {
		t.Helper()
		dir := t.TempDir()
		writeFile(t, dir, "plan.md", "# "+name+"\n\nDo it.\n")
		bundle := filepath.Join(dir, "plan.md")
		view, err := plans.SubmitBundle(ctx, "LEG-7", name, bundle, PlanOriginInput{ExecutionID: executionID}, PlanSubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	if got := submit("search", "ex-proposer").Plan.ExecutionID; got == nil || *got != "ex-proposer" {
		t.Fatalf("plan execution = %v; want ex-proposer", got)
	}
	// One submitted from outside an agent, or naming no execution Legato
	// knows, has none.
	if got := submit("by-hand", "").Plan.ExecutionID; got != nil {
		t.Fatalf("plan execution = %q; want none", *got)
	}
	if got := submit("unknown", "ex-nobody").Plan.ExecutionID; got != nil {
		t.Fatalf("plan execution = %q; want none", *got)
	}
}
