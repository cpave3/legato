package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/leaf/evalsession"
	"github.com/cpave3/legato/internal/storetest"
)

// The trace of a run (LEG-909, spec LEG-905): each step attempt's signals
// read from the tables that own them, each with its coverage.

type traceFixture struct {
	db        *store.Store
	workflows *WorkflowService
	traces    *TraceReader
	run       *store.WorkflowRunView
}

// newTraceFixture starts a run of one step whose executor leaves its
// attempt in status (an agent step waits on its agent; a service step on
// its service).
func newTraceFixture(t *testing.T, status string) traceFixture {
	t.Helper()
	db := storetest.New(t)
	definition, err := workflowengine.Parse("trace.yaml", []byte(`
schema_version: 1
name: trace
title: Trace
steps:
  - id: work
    title: Work
    type: agent.run
    with: {prompt: work}
`))
	if err != nil {
		t.Fatal(err)
	}
	executor := &fakeWorkflowExecutor{typeName: "agent.run", result: WorkflowExecutionResult{Status: status}}
	workflows := NewWorkflowServiceWithOutputs(db, []WorkflowExecutor{executor}, t.TempDir())
	run, err := workflows.Start(context.Background(), definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	return traceFixture{db: db, workflows: workflows, traces: NewTraceReader(db), run: run}
}

func (f traceFixture) attempt(i int) store.WorkflowStepAttempt { return f.run.Attempts[i] }

// execution makes the execution of an agent: started at start, of a tool
// whose version and launch tier are as given (nil: not recorded).
func (f traceFixture) execution(t *testing.T, e store.Execution, start time.Time, tier, version *string) string {
	t.Helper()
	e.Kind, e.Status, e.StartedAt, e.AgentKind = store.ExecutionWorkflowAgent, store.ExecutionRunning, start, "fake"
	e.LaunchTier, e.ToolVersion = tier, version
	if e.TaskID == "" {
		e.TaskID = f.run.Run.TaskID
	}
	if err := f.db.CreateExecution(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	return e.ID
}

func (f *traceFixture) complete(t *testing.T, i int) {
	t.Helper()
	complete := func() (*store.WorkflowRunView, error) {
		return f.workflows.Complete(context.Background(), f.run.Run.ID, "work", f.attempt(i).ID, nil, nil)
	}
	if f.attempt(i).Status == "waiting" {
		complete = func() (*store.WorkflowRunView, error) {
			return f.workflows.CompleteWaiting(context.Background(), f.run.Run.ID, "work", f.attempt(i).ID, nil)
		}
	}
	view, err := complete()
	if err != nil {
		t.Fatal(err)
	}
	f.run = view
}

func (f traceFixture) trace(t *testing.T) *RunTrace {
	t.Helper()
	trace, err := f.traces.Trace(context.Background(), f.run.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(trace.Steps) != 1 {
		t.Fatalf("steps = %+v", trace.Steps)
	}
	return trace
}

func traceUsage(exec, id, model string, at time.Time, input, output int64, cost *int64) store.UsageEvent {
	return store.UsageEvent{ExecutionID: exec, At: at, Tool: "fake", Model: model, RequestID: id, InputTokens: input, OutputTokens: output, CostMicroUSD: cost}
}

func wantCoverage[T any](t *testing.T, name string, s Signal[T], state, reason string) {
	t.Helper()
	if s.Coverage.State != state || s.Coverage.Reason != reason {
		t.Fatalf("%s coverage = %+v; want %s (%s)", name, s.Coverage, state, reason)
	}
	if (state == CoverageNotCaptured || state == CoveragePruned || state == CoverageNotApplicable) && s.Value != nil {
		t.Fatalf("%s = %v with coverage %s; want no value", name, *s.Value, state)
	}
}

func wantCount(t *testing.T, name string, s Signal[int64], want int64, state, reason string) {
	t.Helper()
	wantCoverage(t, name, s, state, reason)
	if s.Value == nil || *s.Value != want {
		t.Fatalf("%s = %v; want %d", name, valueOf(s.Value), want)
	}
}

func TestATraceGivesEachAttemptsSignalsFromTheirOwnersWithCoverage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newTraceFixture(t, "waiting_agent")
	now := time.Now()
	attempt := f.attempt(0)
	exec := f.execution(t, store.Execution{ID: "ex-work", WorkflowRunID: f.run.Run.ID, WorkflowAttemptID: attempt.ID}, now, ptr("fast"), ptr("2.1.0"))
	card := f.run.Run.TaskID

	// Activity: 200 ms working, then waiting until the step ends.
	if err := f.db.RecordExecutionActivityAt(ctx, exec, "working", "", now); err != nil {
		t.Fatal(err)
	}
	if err := f.db.RecordExecutionActivityAt(ctx, exec, "waiting", "", now.Add(200*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	// Usage of two models, one with no price.
	if err := f.db.RecordUsageEvents(ctx, []store.UsageEvent{
		traceUsage(exec, "r1", "model-a", now, 100, 10, ptr(int64(5_000_000))),
		traceUsage(exec, "r2", "model-a", now, 50, 5, ptr(int64(1_000_000))),
		traceUsage(exec, "r3", "model-b", now, 7, 3, nil),
	}); err != nil {
		t.Fatal(err)
	}
	// Tool calls, read from the stream since its first event. report_stage
	// is one of Legato's own tools: it is read from the calls.
	if err := f.db.RecordToolCapture(ctx, exec, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.BeginToolCapture(ctx, exec, store.ToolCallSourceNative, now); err != nil {
		t.Fatal(err)
	}
	ms := now.UnixMilli()
	if err := f.db.UpsertToolCalls(ctx, []store.AgentToolCall{
		{ExecutionID: exec, CallID: "c1", RawName: "Read", Name: "read", StartedMs: &ms, EndedMs: &ms, Outcome: store.ToolCallOK},
		{ExecutionID: exec, CallID: "c2", RawName: "mcp__legato__report_stage", Name: "legato/report_stage", MCPServer: "legato", StartedMs: &ms, EndedMs: &ms, Outcome: store.ToolCallOK},
		{ExecutionID: exec, CallID: "c3", RawName: "Bash", Name: "bash", StartedMs: &ms, EndedMs: &ms, Outcome: store.ToolCallError},
	}); err != nil {
		t.Fatal(err)
	}
	// A permission prompt and a question (not a permission prompt).
	for _, a := range []store.Approval{
		{ID: "ap1", Source: ApprovalSourceAgentPermission, SourceKey: "k1", ExecutionID: exec, Title: "Run bash?"},
		{ID: "ap2", Source: ApprovalSourceAgentQuestion, SourceKey: "k2", ExecutionID: exec, Title: "Which?"},
	} {
		if _, _, err := f.db.InsertApproval(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	// A broker refusal and a use (no refusal).
	for _, event := range []string{"refuse", "use"} {
		if _, err := f.db.AppendCredentialAudit(ctx, store.CredentialAuditEntry{Event: event, ExecutionID: exec, Credential: "github"}); err != nil {
			t.Fatal(err)
		}
	}
	// A managed hook that blocked once and passed once.
	if err := f.db.RecordExecutionManagedHooks(ctx, store.ManagedHooksOwner{ExecutionID: exec, TaskID: card}, []store.ExecutionManagedHook{{Name: "gate", Events: []string{"stop"}}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.db.RecordManagedHookRuns(ctx, []store.ManagedHookRun{
		{ExecutionID: exec, TaskID: card, Event: "session_start", Outcome: "canary"},
		{ExecutionID: exec, TaskID: card, Hook: "gate", Event: "stop", Outcome: "block"},
		{ExecutionID: exec, TaskID: card, Hook: "gate", Event: "stop", Outcome: "pass"},
	}); err != nil {
		t.Fatal(err)
	}
	// A plan its agent proposed.
	if err := f.db.InsertPlanRevision(ctx, store.Plan{ID: "plan-1", TaskID: card, Name: "p", Title: "P", Status: "proposed", LatestRevision: 1, ExecutionID: &exec},
		store.PlanRevision{ID: "rev-1", PlanID: "plan-1", Revision: 1, Markdown: "# P", ManifestJSON: "{}", ExecutionID: &exec}, nil); err != nil {
		t.Fatal(err)
	}
	// The card stalled, Legato tried to heal it, and the operator nudged it.
	at := now.UTC().Format(time.RFC3339Nano)
	if _, err := f.db.ApplyWorkItems(ctx, store.WorkItemsWrite{
		Changed: []store.WorkItemRow{{TaskID: card, State: WorkStalledNudge, Lane: WorkLaneStalled, ResultJSON: "{}", AsOf: at}},
		Log:     []store.WorkStateChange{{TaskID: card, FromState: WorkBuilding, ToState: WorkStalledNudge, At: at}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{store.WorkStallTry, store.WorkStallNudge} {
		if _, err := f.db.AddWorkStallAct(ctx, store.WorkStallAct{TaskID: card, StallKey: "s", Kind: kind, Act: kind, At: at}, now.Add(-time.Hour),
			store.WorkStateChange{TaskID: card, FromState: WorkStalledNudge, ToState: WorkStalledNudge, Cause: kind, At: at}); err != nil {
			t.Fatal(err)
		}
	}
	// The step ends after its agent's last span began.
	time.Sleep(time.Until(now.Add(300 * time.Millisecond)))
	f.complete(t, 0)

	trace := f.trace(t)
	step := trace.Steps[0]
	if len(step.Attempts) != 1 {
		t.Fatalf("attempts = %+v", step.Attempts)
	}
	got := step.Attempts[0]
	if got.ExecutionID != exec {
		t.Fatalf("execution = %q", got.ExecutionID)
	}
	wantCoverage(t, "wall", got.WallMS, CoverageCaptured, "")
	wantCount(t, "working", got.WorkingMS, 200, CoverageCaptured, "")
	wantCoverage(t, "waiting", got.WaitingMS, CoverageCaptured, "")
	if *got.WaitingMS.Value <= 0 {
		t.Fatalf("waiting = %d", *got.WaitingMS.Value)
	}
	wantCount(t, "error", got.ErrorMS, 0, CoverageCaptured, "")

	wantCoverage(t, "tokens", got.Tokens, CoverageCaptured, "")
	tokens := got.Tokens.Value
	if tokens.Total != 175 || tokens.Requests != 3 || len(tokens.Models) != 2 {
		t.Fatalf("tokens = %+v", tokens)
	}
	if a := tokens.Models[0]; a.Model != "model-a" || a.Input != 150 || a.Output != 15 || a.CostUSD == nil || *a.CostUSD != 6 {
		t.Fatalf("model-a = %+v", a)
	}
	if b := tokens.Models[1]; b.Model != "model-b" || b.CostUSD != nil {
		t.Fatalf("model-b = %+v; want no cost (unpriced)", b)
	}
	wantCoverage(t, "cost", got.CostUSD, CoveragePartial, "unpriced")
	if *got.CostUSD.Value != 6 {
		t.Fatalf("cost = %v", *got.CostUSD.Value)
	}

	wantCoverage(t, "tool calls", got.ToolCalls, CoverageCaptured, "")
	calls := got.ToolCalls.Value
	if calls.Total != 3 || calls.Errors != 1 || calls.ByName["legato/report_stage"] != 1 || calls.ByName["read"] != 1 {
		t.Fatalf("tool calls = %+v", calls)
	}
	wantCount(t, "permission prompts", got.PermissionPrompts, 1, CoverageCaptured, "")
	wantCount(t, "broker refusals", got.BrokerRefusals, 1, CoverageCaptured, "")
	wantCount(t, "hook blocks", got.HookBlocks, 1, CoverageCaptured, "")
	wantCount(t, "plans", got.Plans, 1, CoverageCaptured, "")
	wantCount(t, "stalls", got.Stalls, 1, CoveragePartial, "card_level")
	wantCount(t, "heals", got.Heals, 1, CoveragePartial, "card_level")
	wantCount(t, "nudges", got.Nudges, 1, CoveragePartial, "card_level")

	for name, s := range map[string]Signal[string]{"agent tool": got.AgentTool, "tool version": got.ToolVersion, "tier": got.Tier} {
		wantCoverage(t, name, s, CoverageCaptured, "")
	}
	if *got.AgentTool.Value != "fake" || *got.ToolVersion.Value != "2.1.0" || *got.Tier.Value != "fast" {
		t.Fatalf("tool %q version %q tier %q", *got.AgentTool.Value, *got.ToolVersion.Value, *got.Tier.Value)
	}
	wantCoverage(t, "models", got.Models, CoverageCaptured, "")
	if models := *got.Models.Value; len(models) != 2 || models[0] != "model-a" {
		t.Fatalf("models = %v", models)
	}
	wantCount(t, "retries", step.Retries, 0, CoverageCaptured, "")
}

func TestASignalWithNoSourceIsNotCapturedNeverZero(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newTraceFixture(t, "waiting_agent")
	attempt := f.attempt(0)
	exec := f.execution(t, store.Execution{ID: "ex-bare", WorkflowRunID: f.run.Run.ID, WorkflowAttemptID: attempt.ID}, time.Now(), nil, nil)
	// Its adapter reports no tool calls on any stream.
	if err := f.db.RecordToolCapture(ctx, exec, false); err != nil {
		t.Fatal(err)
	}
	f.complete(t, 0)

	got := f.trace(t).Steps[0].Attempts[0]
	wantCoverage(t, "tool calls", got.ToolCalls, CoverageNotCaptured, store.ToolCaptureNoCapability)
	wantCoverage(t, "tokens", got.Tokens, CoverageNotCaptured, "no_usage_source")
	wantCoverage(t, "cost", got.CostUSD, CoverageNotCaptured, "no_usage_source")
	wantCoverage(t, "models", got.Models, CoverageNotCaptured, "no_usage_source")
	wantCoverage(t, "working", got.WorkingMS, CoverageNotCaptured, "no_activity")
	wantCoverage(t, "waiting", got.WaitingMS, CoverageNotCaptured, "no_activity")
	wantCoverage(t, "error", got.ErrorMS, CoverageNotCaptured, "no_activity")
	wantCoverage(t, "permission prompts", got.PermissionPrompts, CoverageNotCaptured, "stream_not_followed")
	wantCoverage(t, "hook blocks", got.HookBlocks, CoverageNotApplicable, "no_managed_hooks")
	wantCoverage(t, "plans", got.Plans, CoverageNotCaptured, "not_recorded")
	wantCoverage(t, "stalls", got.Stalls, CoverageNotCaptured, "no_work_item")
	wantCoverage(t, "heals", got.Heals, CoverageNotCaptured, "no_work_item")
	wantCoverage(t, "nudges", got.Nudges, CoverageNotCaptured, "no_work_item")
	wantCoverage(t, "tool version", got.ToolVersion, CoverageNotCaptured, "not_recorded")
	wantCoverage(t, "tier", got.Tier, CoverageNotCaptured, "not_recorded")
	wantCoverage(t, "wall", got.WallMS, CoverageCaptured, "")
}

func TestAnExecutionWithNoCaptureRecordHasNoToolCalls(t *testing.T) {
	t.Parallel()
	f := newTraceFixture(t, "waiting_agent")
	f.execution(t, store.Execution{ID: "ex-old", WorkflowRunID: f.run.Run.ID, WorkflowAttemptID: f.attempt(0).ID}, time.Now(), nil, nil)
	f.complete(t, 0)
	got := f.trace(t).Steps[0].Attempts[0]
	wantCoverage(t, "tool calls", got.ToolCalls, CoverageNotCaptured, "no_capture_record")
}

func TestAStepWithNoAgentHasOnlyItsWallTime(t *testing.T) {
	t.Parallel()
	f := newTraceFixture(t, "waiting")
	f.complete(t, 0)
	got := f.trace(t).Steps[0].Attempts[0]
	if got.ExecutionID != "" {
		t.Fatalf("execution = %q", got.ExecutionID)
	}
	wantCoverage(t, "wall", got.WallMS, CoverageCaptured, "")
	wantCoverage(t, "tokens", got.Tokens, CoverageNotApplicable, "no_agent")
	wantCoverage(t, "tool calls", got.ToolCalls, CoverageNotApplicable, "no_agent")
	wantCoverage(t, "agent tool", got.AgentTool, CoverageNotApplicable, "no_agent")
	wantCoverage(t, "stalls", got.Stalls, CoverageNotApplicable, "no_agent")
}

func TestAReusedAgentIsFoundThroughItsSessionAndCountedOnlyInTheAttemptsWindow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newTraceFixture(t, "waiting")
	now := time.Now()
	earlier := now.Add(-30 * time.Minute)
	sessionID, err := f.db.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: "kept-agent", TmuxSession: "legato-kept-agent", AgentKind: "fake", Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	exec := f.execution(t, store.Execution{ID: "ex-kept", AgentSessionID: &sessionID}, now.Add(-time.Hour), ptr("deep"), ptr("1.0"))
	if err := f.db.LinkExecutionAgentSession(ctx, exec, sessionID); err != nil {
		t.Fatal(err)
	}
	session, err := f.db.GetAgentSessionByID(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.RecordWorkflowAttemptAgent(ctx, f.attempt(0).ID, *session); err != nil {
		t.Fatal(err)
	}
	// What the kept agent did before this step is not the step's.
	if err := f.db.RecordUsageEvents(ctx, []store.UsageEvent{
		traceUsage(exec, "before", "model-a", earlier, 1000, 1000, ptr(int64(1))),
		traceUsage(exec, "during", "model-a", now, 10, 2, ptr(int64(1))),
	}); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{earlier, now} {
		if _, err := f.db.AppendCredentialAudit(ctx, store.CredentialAuditEntry{Event: "refuse", ExecutionID: exec, At: at.UTC().Format("2006-01-02T15:04:05.000Z")}); err != nil {
			t.Fatal(err)
		}
	}
	view, err := f.workflows.CompleteWaiting(ctx, f.run.Run.ID, "work", f.attempt(0).ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.run = view

	got := f.trace(t).Steps[0].Attempts[0]
	if got.ExecutionID != exec {
		t.Fatalf("execution = %q; want the kept agent's", got.ExecutionID)
	}
	if got.Tokens.Value == nil || got.Tokens.Value.Total != 12 {
		t.Fatalf("tokens = %+v; want only the request in the window", got.Tokens)
	}
	wantCount(t, "broker refusals", got.BrokerRefusals, 1, CoverageCaptured, "")
	if got.Tier.Value == nil || *got.Tier.Value != "deep" {
		t.Fatalf("tier = %+v; want the execution's launch tier", got.Tier)
	}
}

func TestAStepSumsItsAttemptsAndCountsItsRetries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newTraceFixture(t, "waiting_agent")
	first := f.execution(t, store.Execution{ID: "ex-1", WorkflowRunID: f.run.Run.ID, WorkflowAttemptID: f.attempt(0).ID}, time.Now(), ptr(""), nil)
	if err := f.db.RecordUsageEvents(ctx, []store.UsageEvent{traceUsage(first, "a1", "model-a", time.Now(), 10, 0, ptr(int64(1)))}); err != nil {
		t.Fatal(err)
	}
	view, err := f.workflows.Fail(ctx, f.run.Run.ID, "work", f.attempt(0).ID, "broke")
	if err != nil {
		t.Fatal(err)
	}
	if f.run, err = f.workflows.Retry(ctx, view.Run.ID, "work", false); err != nil {
		t.Fatal(err)
	}
	second := f.execution(t, store.Execution{ID: "ex-2", WorkflowRunID: f.run.Run.ID, WorkflowAttemptID: f.attempt(1).ID}, time.Now(), ptr(""), nil)
	if err := f.db.RecordUsageEvents(ctx, []store.UsageEvent{traceUsage(second, "a2", "model-a", time.Now(), 5, 0, ptr(int64(1)))}); err != nil {
		t.Fatal(err)
	}
	f.complete(t, 1)

	step := f.trace(t).Steps[0]
	if len(step.Attempts) != 2 {
		t.Fatalf("attempts = %d", len(step.Attempts))
	}
	wantCount(t, "retries", step.Retries, 1, CoverageCaptured, "")
	if step.Total.Tokens.Value == nil || step.Total.Tokens.Value.Total != 15 {
		t.Fatalf("step tokens = %+v; want both attempts'", step.Total.Tokens)
	}
	// Neither attempt's tool calls are known: the sum is not either.
	wantCoverage(t, "step tool calls", step.Total.ToolCalls, CoverageNotCaptured, "no_capture_record")
}

func TestAgedOutUsageReadsFromRollupsAndToolCallsArePruned(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newTraceFixture(t, "waiting_agent")
	now := time.Now()
	exec := f.execution(t, store.Execution{ID: "ex-aged", WorkflowRunID: f.run.Run.ID, WorkflowAttemptID: f.attempt(0).ID}, now, ptr(""), nil)
	if err := f.db.RecordUsageEvents(ctx, []store.UsageEvent{traceUsage(exec, "r1", "model-a", now, 40, 2, ptr(int64(3_000_000)))}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.RecordToolCapture(ctx, exec, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.BeginToolCapture(ctx, exec, store.ToolCallSourceNative, now); err != nil {
		t.Fatal(err)
	}
	ms := now.UnixMilli()
	if err := f.db.UpsertToolCalls(ctx, []store.AgentToolCall{{ExecutionID: exec, CallID: "c1", Name: "read", StartedMs: &ms, Outcome: store.ToolCallOK}}); err != nil {
		t.Fatal(err)
	}
	f.complete(t, 0)
	// The event retention passes: events become daily rollups, calls go.
	if err := f.db.PruneUsage(ctx, now.Add(48*time.Hour), now.AddDate(-1, 0, 0)); err != nil {
		t.Fatal(err)
	}

	got := f.trace(t).Steps[0].Attempts[0]
	wantCoverage(t, "tokens", got.Tokens, CoveragePartial, "rollup")
	if got.Tokens.Value.Total != 42 || got.Tokens.Value.Models[0].Model != "model-a" {
		t.Fatalf("tokens = %+v", got.Tokens.Value)
	}
	wantCoverage(t, "tool calls", got.ToolCalls, CoveragePruned, "")
}

func TestTheTraceOfARunNoStoreHasIsNotFound(t *testing.T) {
	t.Parallel()
	_, err := NewTraceReader(storetest.New(t)).Trace(context.Background(), "no-such-run")
	if !errors.Is(err, ErrTraceRunNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func valueOf(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func TestSessionTraceIsScoredOnlyWithAnObservation(t *testing.T) {
	f := newTraceFixture(t, "waiting_agent")
	a := f.attempt(0)
	id := f.execution(t, store.Execution{ID: "observed", WorkflowAttemptID: a.ID}, time.Now(), nil, nil)
	facts := scoreFacts{trace: f.trace(t)}
	target := scoreTarget{path: a.Path, attempt: &a}
	_, missing, _ := facts.traceRoot(target)
	if missing["trace.compactions"] == "" {
		t.Fatal("unobserved must be unknown")
	}
	n := 131072
	if err := f.db.BeginEvalSession(t.Context(), id, evalsession.Plan{ContextWindow: &n}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.workflows.Complete(t.Context(), f.run.Run.ID, a.Path, a.ID, nil, nil); err == nil {
		t.Fatal("premature completion")
	}
	elapsed := int64(1500)
	if err := f.db.RecordVerifiedEdit(t.Context(), id, elapsed); err != nil {
		t.Fatal(err)
	}
	r := evalsession.Report{Requested: &n, Capacity: 524288, Observed: n, Reserve: 8192, Turns: 1, Compactions: []evalsession.Compaction{{DurationMS: 24, Before: &evalsession.Size{Tokens: 13000, Source: "estimate"}}}, FirstVerifiedMS: &elapsed}
	if err := f.db.EndEvalSession(t.Context(), id, r); err != nil {
		t.Fatal(err)
	}
	facts.trace = f.trace(t)
	root, missing, _ := facts.traceRoot(target)
	if root["first_verified_s"] != 1.5 || root["compaction_s"] != 0.024 || missing["trace.context_after"] == "" || root["context_before"] == nil {
		t.Fatalf("trace: %v unknown: %v", root, missing)
	}
}
