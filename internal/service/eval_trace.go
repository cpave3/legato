package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/leaf/evalsession"
)

// The trace of a run (LEG-909, spec LEG-905): what each step attempt did and
// cost, read when asked from the tables that own each fact. No copy of it is
// kept. Each signal says how much of it is known (its coverage), so a gap is
// never read as zero: a signal with no source has no value.
//
// The trace never names an agent tool: whether an execution's tool calls are
// known comes from its capture record, which its adapter's capability wrote.

// ErrTraceRunNotFound is a run the store does not have.
var ErrTraceRunNotFound = errors.New("workflow run not found")

// The coverage of a signal.
const (
	// CoverageCaptured: the signal's source covered the whole attempt.
	CoverageCaptured = "captured"
	// CoveragePartial: known in part, for the reason given (rollup,
	// card_level, unpriced, ring_overflow, some_attempts...). Its value is
	// what is known.
	CoveragePartial = "partial"
	// CoverageNotCaptured: no source recorded it. No value.
	CoverageNotCaptured = "not_captured"
	// CoveragePruned: it was recorded, and has gone with its retention. No
	// value.
	CoveragePruned = "pruned"
	// CoverageNotApplicable: the attempt has nothing it could be of (a step
	// with no agent, an agent given no managed hooks). No value.
	CoverageNotApplicable = "not_applicable"
)

// Coverage is how much of a signal is known, and why not all of it.
type Coverage struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// Signal is one fact of a trace and its coverage. Value is nil unless the
// coverage is captured or partial.
type Signal[T any] struct {
	Value    *T       `json:"value"`
	Coverage Coverage `json:"coverage"`
}

func captured[T any](v T) Signal[T] {
	return Signal[T]{Value: &v, Coverage: Coverage{State: CoverageCaptured}}
}

func partial[T any](v T, reason string) Signal[T] {
	return Signal[T]{Value: &v, Coverage: Coverage{State: CoveragePartial, Reason: reason}}
}

func unknown[T any](state, reason string) Signal[T] {
	return Signal[T]{Coverage: Coverage{State: state, Reason: reason}}
}

// Known says the signal has a value.
func (s Signal[T]) Known() bool { return s.Value != nil }

// TraceTokens is the model usage of an attempt (or a step's attempts).
type TraceTokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	// Total is the four added.
	Total    int64             `json:"total"`
	Requests int64             `json:"requests"`
	Models   []TraceModelUsage `json:"models"`
}

// TraceModelUsage is one model's part of TraceTokens. CostUSD is nil when
// some of its requests have no price.
type TraceModelUsage struct {
	Model      string   `json:"model"`
	Input      int64    `json:"input"`
	Output     int64    `json:"output"`
	CacheRead  int64    `json:"cache_read"`
	CacheWrite int64    `json:"cache_write"`
	Total      int64    `json:"total"`
	Requests   int64    `json:"requests"`
	CostUSD    *float64 `json:"cost_usd"`
}

// TraceToolCalls counts an attempt's tool calls: in all, those that ended in
// an error, and by normalized name (NormalizeToolName: legato/report_stage).
type TraceToolCalls struct {
	Total  int64            `json:"total"`
	Errors int64            `json:"errors"`
	ByName map[string]int64 `json:"by_name"`
}

// TraceSums are the signals that add up: an attempt's, or a step's sum of
// its attempts'. Times are in milliseconds.
type TraceSums struct {
	WallMS    Signal[int64]          `json:"wall_ms"`
	WorkingMS Signal[int64]          `json:"working_ms"`
	WaitingMS Signal[int64]          `json:"waiting_ms"`
	ErrorMS   Signal[int64]          `json:"error_ms"`
	Tokens    Signal[TraceTokens]    `json:"tokens"`
	CostUSD   Signal[float64]        `json:"cost_usd"`
	ToolCalls Signal[TraceToolCalls] `json:"tool_calls"`
	// Heals are Legato's tries to heal a stall, Nudges the nudges, and
	// Stalls the times the work item went stalled: all of the card, in the
	// attempt's time (partial, card_level).
	Heals  Signal[int64] `json:"heals"`
	Nudges Signal[int64] `json:"nudges"`
	Stalls Signal[int64] `json:"stalls"`
	// HookBlocks are the managed hook runs that blocked the agent's stop;
	// PermissionPrompts the agent's permission requests; BrokerRefusals the
	// credential broker's refusals; Plans the plan revisions it submitted.
	HookBlocks        Signal[int64] `json:"hook_blocks"`
	PermissionPrompts Signal[int64] `json:"permission_prompts"`
	BrokerRefusals    Signal[int64] `json:"broker_refusals"`
	Plans             Signal[int64] `json:"plans"`
}

// AttemptTrace is one step attempt's trace.
type AttemptTrace struct {
	Session   *evalsession.Report `json:"session"`
	ID        string              `json:"id"`
	Number    int                 `json:"number"`
	Status    string              `json:"status"`
	StartedAt string              `json:"started_at"`
	EndedAt   *string             `json:"ended_at,omitempty"`
	// ExecutionID is its agent's execution, "" for a step with no agent.
	ExecutionID string `json:"execution_id,omitempty"`
	// ChildRuns are the runs a workflow.run attempt started; each has a
	// trace of its own.
	ChildRuns []string `json:"child_runs,omitempty"`
	TraceSums
	AgentTool   Signal[string]   `json:"agent_tool"`
	ToolVersion Signal[string]   `json:"tool_version"`
	Tier        Signal[string]   `json:"tier"`
	Models      Signal[[]string] `json:"models"`
}

// StepTrace is a step's attempts, and their sum.
type StepTrace struct {
	Path         string         `json:"path"`
	StepID       string         `json:"step_id"`
	Title        string         `json:"title,omitempty"`
	ExecutorType string         `json:"executor_type"`
	Status       string         `json:"status"`
	Retries      Signal[int64]  `json:"retries"`
	Total        TraceSums      `json:"total"`
	Attempts     []AttemptTrace `json:"attempts"`
}

// RunTrace is the trace of a run.
type RunTrace struct {
	RunID     string `json:"run_id"`
	Workflow  string `json:"workflow"`
	Digest    string `json:"digest"`
	Status    string `json:"status"`
	TrialMode string `json:"trial_mode,omitempty"`
	// CardID is the task the run's work is for, whose work item the card
	// level signals read.
	CardID string      `json:"card_id,omitempty"`
	Steps  []StepTrace `json:"steps"`
}

// TraceReader builds a run's trace from the store when asked. The scorers
// (LEG-912) and the run page (LEG-910) read it.
type TraceReader struct {
	db  *store.Store
	now func() time.Time
}

// NewTraceReader makes a trace reader.
func NewTraceReader(db *store.Store) *TraceReader {
	return &TraceReader{db: db, now: time.Now}
}

// Trace is the trace of a run; ErrTraceRunNotFound for one the store does
// not have.
func (r *TraceReader) Trace(ctx context.Context, runID string) (*RunTrace, error) {
	view, err := r.db.GetWorkflowRun(ctx, runID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: %s", ErrTraceRunNotFound, runID)
	}
	if err != nil {
		return nil, err
	}
	run := view.Run
	card := run.RelatedTaskID
	if card == "" {
		card = run.TaskID
	}
	out := &RunTrace{RunID: run.ID, Workflow: run.WorkflowName, Digest: run.DefinitionDigest, Status: run.Status, TrialMode: run.TrialMode, CardID: card, Steps: []StepTrace{}}
	children, err := r.db.ListChildWorkflowRuns(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	facts, err := r.runFacts(ctx, card)
	if err != nil {
		return nil, err
	}
	byPath := map[string][]store.WorkflowStepAttempt{}
	for _, attempt := range view.Attempts {
		byPath[attempt.Path] = append(byPath[attempt.Path], attempt)
	}
	for _, step := range view.Steps {
		attempts := byPath[step.Path]
		if len(attempts) == 0 {
			continue
		}
		st := StepTrace{Path: step.Path, StepID: step.StepID, Title: step.Title, ExecutorType: step.ExecutorType, Status: step.Status,
			Retries: captured(int64(len(attempts) - 1)), Attempts: []AttemptTrace{}}
		for _, attempt := range attempts {
			at, err := r.attempt(ctx, attempt, facts)
			if err != nil {
				return nil, err
			}
			for _, child := range children {
				if child.ParentStepPath == attempt.Path && child.ParentAttempt == attempt.AttemptNumber {
					at.ChildRuns = append(at.ChildRuns, child.ID)
				}
			}
			st.Attempts = append(st.Attempts, at)
		}
		st.Total = sumAttempts(st.Attempts)
		out.Steps = append(out.Steps, st)
	}
	return out, nil
}

// runFacts are what every attempt of a run reads alike.
type runFacts struct {
	card         string
	workFollowed bool
	epoch        time.Time
	usageFloorMS int64
}

func (r *TraceReader) runFacts(ctx context.Context, card string) (runFacts, error) {
	facts := runFacts{card: card}
	var err error
	if card != "" {
		if facts.workFollowed, err = r.db.WorkFollowed(ctx, card); err != nil {
			return facts, err
		}
	}
	if facts.epoch, err = r.db.ActivityEpoch(ctx); err != nil {
		return facts, err
	}
	floor, err := r.db.UsagePrunedBefore(ctx)
	if err != nil {
		return facts, err
	}
	if !floor.IsZero() {
		facts.usageFloorMS = floor.UnixMilli()
	}
	return facts, nil
}

// window is an attempt's time, [from, to) in milliseconds. The store keeps
// an attempt's times to the second, so its end is taken a second later: what
// its agent did in the second it ended is the attempt's.
type window struct{ from, to int64 }

func (r *TraceReader) attemptWindow(attempt store.WorkflowStepAttempt) (window, int64) {
	start, _ := parseStoreTime(attempt.StartedAt)
	end := r.now()
	if attempt.EndedAt != nil {
		if ended, ok := parseStoreTime(*attempt.EndedAt); ok {
			end = ended
		}
	}
	wall := max(end.Sub(start).Milliseconds(), 0)
	return window{from: start.UnixMilli(), to: end.Add(time.Second).UnixMilli()}, wall
}

func (r *TraceReader) attempt(ctx context.Context, attempt store.WorkflowStepAttempt, facts runFacts) (AttemptTrace, error) {
	w, wall := r.attemptWindow(attempt)
	out := AttemptTrace{ID: attempt.ID, Number: attempt.AttemptNumber, Status: attempt.Status, StartedAt: attempt.StartedAt, EndedAt: attempt.EndedAt}
	out.WallMS = captured(wall)
	execution, err := r.db.AttemptExecution(ctx, attempt.ID, attempt.AgentSessionID)
	if errors.Is(err, store.ErrNotFound) {
		return r.agentless(ctx, out, attempt, w, facts)
	}
	if err != nil {
		return out, err
	}
	out.ExecutionID = execution.ID
	if out.Session, _, err = r.db.EvalSession(ctx, attempt.ID); err != nil {
		return out, err
	}
	steps := []func(context.Context, *AttemptTrace, *store.Execution, store.WorkflowStepAttempt, window, runFacts) error{
		r.activity, r.usage, r.toolCalls, r.counts, r.card,
	}
	for _, step := range steps {
		if err := step(ctx, &out, execution, attempt, w, facts); err != nil {
			return out, err
		}
	}
	agentFields(&out, execution, attempt)
	return out, nil
}

// agentless is the trace of an attempt that started no agent of its own: a
// review pass's, whose reviewer the review engine started (reviewerAttempt);
// one that names an agent whose execution is not kept (one from before
// executions) is unknown; one that never had an agent has nothing to know.
func (r *TraceReader) agentless(ctx context.Context, out AttemptTrace, attempt store.WorkflowStepAttempt, w window, facts runFacts) (AttemptTrace, error) {
	reviewers, err := r.db.ReviewersOfAttempt(ctx, attempt.RunID, attempt.ID)
	if err != nil {
		return out, err
	}
	if len(reviewers) > 0 {
		return r.reviewerAttempt(ctx, out, attempt, reviewers, w, facts)
	}
	state, reason := CoverageNotApplicable, "no_agent"
	if attempt.AgentSessionID != nil || attempt.AgentKind != "" || attempt.TmuxSession != "" {
		state, reason = CoverageNotCaptured, "no_execution"
	}
	out.setAgentUnknown(state, reason)
	return out, nil
}

// reviewerAttempt counts a pass's reviewers to its step's attempt
// (LEG-1089): its window, and its wall time, begin when the first
// reviewer's span of the attempt began, if that is earlier (a pass after an
// author's round starts its reviewer before its step waits). Each
// reviewer's signals are added up; the card's are read once, and the agent
// is the newest reviewer.
func (r *TraceReader) reviewerAttempt(ctx context.Context, out AttemptTrace, attempt store.WorkflowStepAttempt, reviewers []store.AttemptReviewer,
	w window, facts runFacts) (AttemptTrace, error) {
	w.from = min(w.from, reviewers[0].StartedMS)
	wall := out.WallMS
	if w.to-time.Second.Milliseconds() > w.from {
		wall = captured(w.to - time.Second.Milliseconds() - w.from)
	}
	parts := make([]AttemptTrace, 0, len(reviewers))
	var execution *store.Execution
	for _, reviewer := range reviewers {
		var err error
		if execution, err = r.db.GetExecution(ctx, reviewer.ExecutionID); err != nil {
			return out, err
		}
		part := AttemptTrace{}
		for _, step := range []func(context.Context, *AttemptTrace, *store.Execution, store.WorkflowStepAttempt, window, runFacts) error{
			r.activity, r.usage, r.toolCalls, r.counts,
		} {
			if err := step(ctx, &part, execution, attempt, w, facts); err != nil {
				return out, err
			}
		}
		parts = append(parts, part)
	}
	out.TraceSums = sumAttempts(parts)
	out.WallMS = wall
	out.Models = reviewerModels(out.Tokens)
	out.ExecutionID = execution.ID
	if err := r.card(ctx, &out, execution, attempt, w, facts); err != nil {
		return out, err
	}
	agentFields(&out, execution, attempt)
	return out, nil
}

// reviewerModels are the models of reviewers' added tokens, with their
// coverage.
func reviewerModels(tokens Signal[TraceTokens]) Signal[[]string] {
	if tokens.Value == nil {
		return Signal[[]string]{Coverage: tokens.Coverage}
	}
	models := []string{}
	for _, m := range tokens.Value.Models {
		models = append(models, m.Model)
	}
	return Signal[[]string]{Value: &models, Coverage: tokens.Coverage}
}

// agentFields are an attempt's agent tool, its version and tier, from its
// execution.
func agentFields(out *AttemptTrace, execution *store.Execution, attempt store.WorkflowStepAttempt) {
	out.AgentTool = unknown[string](CoverageNotCaptured, "not_recorded")
	if execution.AgentKind != "" {
		out.AgentTool = captured(execution.AgentKind)
	}
	out.ToolVersion = unknown[string](CoverageNotCaptured, "not_recorded")
	if execution.ToolVersion != nil && *execution.ToolVersion != "" {
		out.ToolVersion = captured(*execution.ToolVersion)
	}
	// An attempt's tier is what it resolved; one that resolved none reads
	// its execution's launch tier ("" for the base launch arguments), which
	// an execution from before tiers were kept does not have.
	switch {
	case attempt.Tier != "":
		out.Tier = captured(attempt.Tier)
	case execution.LaunchTier != nil:
		out.Tier = captured(*execution.LaunchTier)
	default:
		out.Tier = unknown[string](CoverageNotCaptured, "not_recorded")
	}
}

// setAgentUnknown gives every signal of an agent one coverage.
func (a *AttemptTrace) setAgentUnknown(state, reason string) {
	count := unknown[int64](state, reason)
	a.WorkingMS, a.WaitingMS, a.ErrorMS = count, count, count
	a.Tokens, a.CostUSD = unknown[TraceTokens](state, reason), unknown[float64](state, reason)
	a.ToolCalls = unknown[TraceToolCalls](state, reason)
	a.Heals, a.Nudges, a.Stalls = count, count, count
	a.HookBlocks, a.PermissionPrompts, a.BrokerRefusals, a.Plans = count, count, count, count
	a.AgentTool, a.ToolVersion, a.Tier = unknown[string](state, reason), unknown[string](state, reason), unknown[string](state, reason)
	a.Models = unknown[[]string](state, reason)
}

// activity is the time the agent spent working, waiting and in error in the
// attempt. An execution that never reported an activity, or started before
// the activity epoch, has none known.
func (r *TraceReader) activity(ctx context.Context, out *AttemptTrace, execution *store.Execution, _ store.WorkflowStepAttempt, w window, facts runFacts) error {
	ms, reported, err := r.db.ExecutionActivityIn(ctx, execution.ID, w.from, w.to)
	if err != nil {
		return err
	}
	switch {
	case execution.StartedAt.Before(facts.epoch):
		out.WorkingMS, out.WaitingMS, out.ErrorMS = unknown[int64](CoverageNotCaptured, "before_activity_epoch"), unknown[int64](CoverageNotCaptured, "before_activity_epoch"), unknown[int64](CoverageNotCaptured, "before_activity_epoch")
	case !reported:
		out.WorkingMS, out.WaitingMS, out.ErrorMS = unknown[int64](CoverageNotCaptured, "no_activity"), unknown[int64](CoverageNotCaptured, "no_activity"), unknown[int64](CoverageNotCaptured, "no_activity")
	default:
		out.WorkingMS, out.WaitingMS, out.ErrorMS = captured(ms["working"]), captured(ms["waiting"]), captured(ms["error"])
	}
	return nil
}

// usage is the attempt's model usage: its execution's events in its window,
// and past the event retention the daily rollups of its spans.
func (r *TraceReader) usage(ctx context.Context, out *AttemptTrace, execution *store.Execution, attempt store.WorkflowStepAttempt, w window, facts runFacts) error {
	reported, err := r.db.UsageReported(ctx, execution.ID)
	if err != nil {
		return err
	}
	if !reported {
		out.Tokens, out.CostUSD, out.Models = unknown[TraceTokens](CoverageNotCaptured, "no_usage_source"), unknown[float64](CoverageNotCaptured, "no_usage_source"), unknown[[]string](CoverageNotCaptured, "no_usage_source")
		return nil
	}
	rows, err := r.db.UsageOfExecutionIn(ctx, execution.ID, w.from, w.to)
	if err != nil {
		return err
	}
	reason := ""
	if facts.usageFloorMS > 0 && w.from < facts.usageFloorMS {
		rollups, err := r.db.UsageRollupsOfAttempt(ctx, attempt.ID, execution.ID)
		if err != nil {
			return err
		}
		if len(rollups) == 0 && len(rows) == 0 {
			out.Tokens, out.CostUSD, out.Models = unknown[TraceTokens](CoveragePruned, ""), unknown[float64](CoveragePruned, ""), unknown[[]string](CoveragePruned, "")
			return nil
		}
		rows, reason = append(rows, rollups...), "rollup"
	}
	tokens, cost, unpriced := traceTokens(rows)
	models := []string{}
	for _, m := range tokens.Models {
		models = append(models, m.Model)
	}
	if reason != "" {
		out.Tokens, out.Models = partial(tokens, reason), partial(models, reason)
	} else {
		out.Tokens, out.Models = captured(tokens), captured(models)
	}
	switch {
	case reason != "":
		out.CostUSD = partial(cost, reason)
	case unpriced:
		out.CostUSD = partial(cost, "unpriced")
	default:
		out.CostUSD = captured(cost)
	}
	return nil
}

// traceTokens sums usage rows by model; cost is that of the requests with a
// price, unpriced whether any has none.
func traceTokens(rows []store.ModelUsage) (tokens TraceTokens, cost float64, unpriced bool) {
	byModel := map[string]*store.ModelUsage{}
	for _, row := range rows {
		m, ok := byModel[row.Model]
		if !ok {
			m = &store.ModelUsage{Model: row.Model}
			byModel[row.Model] = m
		}
		m.Requests += row.Requests
		m.Unpriced += row.Unpriced
		m.InputTokens += row.InputTokens
		m.OutputTokens += row.OutputTokens
		m.CacheReadTokens += row.CacheReadTokens
		m.CacheWriteTokens += row.CacheWriteTokens
		m.CostMicroUSD += row.CostMicroUSD
	}
	tokens.Models = []TraceModelUsage{}
	for _, m := range byModel {
		model := TraceModelUsage{Model: m.Model, Input: m.InputTokens, Output: m.OutputTokens, CacheRead: m.CacheReadTokens, CacheWrite: m.CacheWriteTokens, Requests: m.Requests}
		model.Total = model.Input + model.Output + model.CacheRead + model.CacheWrite
		usd := float64(m.CostMicroUSD) / 1e6
		cost += usd
		if m.Unpriced == 0 {
			model.CostUSD = &usd
		} else {
			unpriced = true
		}
		tokens.Input += model.Input
		tokens.Output += model.Output
		tokens.CacheRead += model.CacheRead
		tokens.CacheWrite += model.CacheWrite
		tokens.Total += model.Total
		tokens.Requests += model.Requests
		tokens.Models = append(tokens.Models, model)
	}
	sort.Slice(tokens.Models, func(i, j int) bool { return tokens.Models[i].Model < tokens.Models[j].Model })
	return tokens, cost, unpriced
}

// toolCalls counts the calls that started in the attempt's window, as the
// execution's capture record says they are known: never from a date.
func (r *TraceReader) toolCalls(ctx context.Context, out *AttemptTrace, execution *store.Execution, _ store.WorkflowStepAttempt, w window, _ runFacts) error {
	capture, err := r.db.GetToolCapture(ctx, execution.ID)
	if errors.Is(err, store.ErrNotFound) {
		out.ToolCalls = unknown[TraceToolCalls](CoverageNotCaptured, "no_capture_record")
		out.PermissionPrompts = unknown[int64](CoverageNotCaptured, "stream_not_followed")
		return nil
	}
	if err != nil {
		return err
	}
	// Permission prompts come from the stream the capture follows: they are
	// known while a native stream of the execution was followed.
	if capture.Source == store.ToolCallSourceNative && capture.BeganMs != nil {
		n, err := r.db.CountApprovalsIn(ctx, execution.ID, ApprovalSourceAgentPermission, w.from, w.to)
		if err != nil {
			return err
		}
		out.PermissionPrompts = captured(n)
	} else {
		out.PermissionPrompts = unknown[int64](CoverageNotCaptured, "stream_not_followed")
	}
	switch {
	case capture.PrunedMs != nil && w.from < *capture.PrunedMs:
		out.ToolCalls = unknown[TraceToolCalls](CoveragePruned, "")
		return nil
	case capture.State == store.ToolCaptureNotCaptured:
		out.ToolCalls = unknown[TraceToolCalls](CoverageNotCaptured, capture.Reason)
		return nil
	}
	calls, err := r.db.ListToolCalls(ctx, execution.ID)
	if err != nil {
		return err
	}
	counts := TraceToolCalls{ByName: map[string]int64{}}
	for _, call := range calls {
		at := call.RecordedMs
		if call.StartedMs != nil {
			at = *call.StartedMs
		}
		if at < w.from || at >= w.to {
			continue
		}
		counts.Total++
		counts.ByName[CanonicalToolName(call.Name)]++
		if call.Outcome == store.ToolCallError {
			counts.Errors++
		}
	}
	if capture.State == store.ToolCapturePartial {
		out.ToolCalls = partial(counts, capture.Reason)
	} else {
		out.ToolCalls = captured(counts)
	}
	return nil
}

// counts are the execution's own counts in the window: broker refusals,
// managed hook blocks and plans.
func (r *TraceReader) counts(ctx context.Context, out *AttemptTrace, execution *store.Execution, _ store.WorkflowStepAttempt, w window, _ runFacts) error {
	refusals, err := r.db.CountCredentialAuditIn(ctx, execution.ID, "refuse", w.from, w.to)
	if err != nil {
		return err
	}
	out.BrokerRefusals = captured(refusals)

	hooks, _, err := r.db.ExecutionManagedHooks(ctx, execution.ID)
	if err != nil {
		return err
	}
	blocks, reported, err := r.db.ManagedHookRunsIn(ctx, execution.ID, "block", w.from, w.to)
	if err != nil {
		return err
	}
	switch {
	case len(hooks) == 0 && !reported:
		out.HookBlocks = unknown[int64](CoverageNotApplicable, "no_managed_hooks")
	case !reported:
		out.HookBlocks = unknown[int64](CoverageNotCaptured, "no_report")
	default:
		out.HookBlocks = captured(blocks)
	}

	// A plan names its execution only from when executions kept their
	// launch tier (LEG-908); before that its plans are not known.
	if execution.LaunchTier == nil {
		out.Plans = unknown[int64](CoverageNotCaptured, "not_recorded")
		return nil
	}
	plans, err := r.db.CountPlanRevisionsIn(ctx, execution.ID, w.from, w.to)
	if err != nil {
		return err
	}
	out.Plans = captured(plans)
	return nil
}

// stallStates are the work states of a stalled item.
var stallStates = []string{WorkStalledNudge, WorkStalledHealing}

// card is what the state engine kept of the run's card in the attempt's
// time: stalls, heals and nudges. They are of the card, not the attempt
// (partial, card_level).
func (r *TraceReader) card(ctx context.Context, out *AttemptTrace, _ *store.Execution, _ store.WorkflowStepAttempt, w window, facts runFacts) error {
	switch {
	case facts.card == "" || !facts.workFollowed:
		out.Stalls, out.Heals, out.Nudges = unknown[int64](CoverageNotCaptured, "no_work_item"), unknown[int64](CoverageNotCaptured, "no_work_item"), unknown[int64](CoverageNotCaptured, "no_work_item")
		return nil
	case w.from < r.now().Add(-workStateLogKept).UnixMilli():
		out.Stalls, out.Heals, out.Nudges = unknown[int64](CoveragePruned, ""), unknown[int64](CoveragePruned, ""), unknown[int64](CoveragePruned, "")
		return nil
	}
	stalls, err := r.db.CountWorkEntriesIn(ctx, facts.card, stallStates, w.from, w.to)
	if err != nil {
		return err
	}
	heals, err := r.db.CountWorkStallActsIn(ctx, facts.card, store.WorkStallTry, w.from, w.to)
	if err != nil {
		return err
	}
	nudges, err := r.db.CountWorkStallActsIn(ctx, facts.card, store.WorkStallNudge, w.from, w.to)
	if err != nil {
		return err
	}
	out.Stalls, out.Heals, out.Nudges = partial(stalls, "card_level"), partial(heals, "card_level"), partial(nudges, "card_level")
	return nil
}

// sumAttempts is a step's sum of its attempts' signals.
func sumAttempts(attempts []AttemptTrace) TraceSums {
	pick := func(f func(TraceSums) Signal[int64]) Signal[int64] {
		signals := make([]Signal[int64], len(attempts))
		for i, a := range attempts {
			signals[i] = f(a.TraceSums)
		}
		return sumSignals(signals, func(a, b int64) int64 { return a + b })
	}
	var out TraceSums
	out.WallMS = pick(func(s TraceSums) Signal[int64] { return s.WallMS })
	out.WorkingMS = pick(func(s TraceSums) Signal[int64] { return s.WorkingMS })
	out.WaitingMS = pick(func(s TraceSums) Signal[int64] { return s.WaitingMS })
	out.ErrorMS = pick(func(s TraceSums) Signal[int64] { return s.ErrorMS })
	out.Heals = pick(func(s TraceSums) Signal[int64] { return s.Heals })
	out.Nudges = pick(func(s TraceSums) Signal[int64] { return s.Nudges })
	out.Stalls = pick(func(s TraceSums) Signal[int64] { return s.Stalls })
	out.HookBlocks = pick(func(s TraceSums) Signal[int64] { return s.HookBlocks })
	out.PermissionPrompts = pick(func(s TraceSums) Signal[int64] { return s.PermissionPrompts })
	out.BrokerRefusals = pick(func(s TraceSums) Signal[int64] { return s.BrokerRefusals })
	out.Plans = pick(func(s TraceSums) Signal[int64] { return s.Plans })
	costs, tokens, calls := make([]Signal[float64], len(attempts)), make([]Signal[TraceTokens], len(attempts)), make([]Signal[TraceToolCalls], len(attempts))
	for i, a := range attempts {
		costs[i], tokens[i], calls[i] = a.CostUSD, a.Tokens, a.ToolCalls
	}
	out.CostUSD = sumSignals(costs, func(a, b float64) float64 { return a + b })
	out.Tokens = sumSignals(tokens, addTokens)
	out.ToolCalls = sumSignals(calls, addToolCalls)
	return out
}

// sumSignals adds signals. Those not applicable are left out (all of them:
// not applicable). All captured is captured; all unknown alike is that; a
// partial one makes the sum partial for its reason; known and unknown mixed
// is partial (some_attempts), the known ones added.
func sumSignals[T any](signals []Signal[T], add func(T, T) T) Signal[T] {
	var sum *T
	state, reason := "", ""
	known, missing := 0, Coverage{}
	for _, s := range signals {
		if s.Coverage.State == CoverageNotApplicable {
			continue
		}
		if !s.Known() {
			if missing.State == "" {
				missing = s.Coverage
			}
			continue
		}
		known++
		if sum == nil {
			v := *s.Value
			sum = &v
		} else {
			v := add(*sum, *s.Value)
			sum = &v
		}
		if s.Coverage.State == CoveragePartial && reason == "" {
			state, reason = CoveragePartial, s.Coverage.Reason
		}
	}
	switch {
	case known == 0 && missing.State == "":
		if len(signals) > 0 {
			return unknown[T](CoverageNotApplicable, signals[0].Coverage.Reason)
		}
		return unknown[T](CoverageNotApplicable, "")
	case known == 0:
		return Signal[T]{Coverage: missing}
	case missing.State != "":
		return Signal[T]{Value: sum, Coverage: Coverage{State: CoveragePartial, Reason: "some_attempts"}}
	case state == CoveragePartial:
		return Signal[T]{Value: sum, Coverage: Coverage{State: CoveragePartial, Reason: reason}}
	default:
		return Signal[T]{Value: sum, Coverage: Coverage{State: CoverageCaptured}}
	}
}

func addTokens(a, b TraceTokens) TraceTokens {
	rows := []store.ModelUsage{}
	for _, t := range []TraceTokens{a, b} {
		for _, m := range t.Models {
			row := store.ModelUsage{Model: m.Model, Requests: m.Requests, InputTokens: m.Input, OutputTokens: m.Output, CacheReadTokens: m.CacheRead, CacheWriteTokens: m.CacheWrite}
			if m.CostUSD == nil {
				row.Unpriced = 1
			} else {
				row.CostMicroUSD = int64(*m.CostUSD*1e6 + 0.5)
			}
			rows = append(rows, row)
		}
	}
	sum, _, _ := traceTokens(rows)
	return sum
}

func addToolCalls(a, b TraceToolCalls) TraceToolCalls {
	out := TraceToolCalls{Total: a.Total + b.Total, Errors: a.Errors + b.Errors, ByName: map[string]int64{}}
	for _, m := range []map[string]int64{a.ByName, b.ByName} {
		for name, n := range m {
			out.ByName[name] += n
		}
	}
	return out
}
