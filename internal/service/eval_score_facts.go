package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// What a scorer reads of a run (LEG-912): its inputs and outputs, each
// step's outputs and effects, and its trace as the trace fields name it
// (workflowengine.TraceFields), each signal that is not known kept apart
// with its coverage so it scores unknown, never zero.

// scoreFacts are a run's facts, read once for all its scorers' targets.
type scoreFacts struct {
	run            store.WorkflowRun
	view           *store.WorkflowRunView
	trace          *RunTrace
	effects        []store.WorkflowStepEffect
	calls          map[string][]store.AgentToolCall
	observed       string
	tokensCaptured bool
	// review is the run's review loop (LEG-1089); nil when it opened none.
	review *evalReview
	// trialCase is the case of the pure trial the run is, "" for any
	// other run (LEG-1095).
	trialCase string
}

func (s *EvalScoring) runFacts(ctx context.Context, view *store.WorkflowRunView) (*scoreFacts, error) {
	facts := &scoreFacts{run: view.Run, view: view, calls: map[string][]store.AgentToolCall{}}
	var err error
	if facts.trace, err = s.traces.Trace(ctx, view.Run.ID); err != nil {
		return nil, err
	}
	if facts.effects, err = s.db.ListWorkflowStepEffects(ctx, view.Run.ID); err != nil {
		return nil, err
	}
	for _, step := range facts.trace.Steps {
		for _, attempt := range step.Attempts {
			if attempt.ExecutionID == "" || facts.calls[attempt.ExecutionID] != nil {
				continue
			}
			calls, err := s.db.ListToolCalls(ctx, attempt.ExecutionID)
			if err != nil {
				return nil, err
			}
			facts.calls[attempt.ExecutionID] = append([]store.AgentToolCall{}, calls...)
		}
	}
	if facts.review, err = readEvalReview(ctx, s.db, view.Run.ID); err != nil {
		return nil, err
	}
	if facts.trialCase, err = trialCaseOf(ctx, s.db, view.Run.ID); err != nil {
		return nil, err
	}
	observed, err := ObserveRunVariant(ctx, s.db, view.Run.ID)
	if err != nil {
		return nil, err
	}
	facts.observed = mustJSON(observed)
	passed, ok, err := s.db.TokenUsagePassBegan(ctx)
	if err != nil {
		return nil, err
	}
	if ended, parsed := runEnded(view); ok && parsed {
		facts.tokensCaptured = passed > ended.UnixMilli()
	}
	return facts, nil
}

// trialCaseOf is the case of the pure trial whose run this is, "" for a
// run of no trial or of a trial of another mode.
func trialCaseOf(ctx context.Context, db *store.Store, runID string) (string, error) {
	trial, err := db.EvalTrialOfRun(ctx, runID)
	if errors.Is(err, store.ErrNotFound) || err == nil && trial.Mode != store.TrialPure {
		return "", nil
	}
	return trial.CaseName, err
}

// runEnded is when a run ended: its completed_at, or for a failed run
// (which keeps none) its last step's.
func runEnded(view *store.WorkflowRunView) (time.Time, bool) {
	if view.Run.CompletedAt != nil {
		return parseStoreTime(*view.Run.CompletedAt)
	}
	ended := ""
	for _, step := range view.Steps {
		ended = max(ended, derefString(step.CompletedAt))
	}
	return parseStoreTime(ended)
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// input is what a target's scorer reads.
func (f *scoreFacts) input(view *store.WorkflowRunView, target scoreTarget) workflowengine.ScoreInput {
	trace, unknown, partial := f.traceRoot(target)
	in := workflowengine.ScoreInput{
		Roots: map[string]any{
			"inputs":  scoreJSONObject(view.Run.InputsJSON),
			"outputs": f.outputsOf(target),
			"steps":   f.stepsRoot(target),
			"trace":   trace,
		},
		Unknown: unknown,
		Partial: partial,
		LineIoU: reviewLineIoU,
		Case:    f.trialCase,
	}
	if _, known := unknown["trace.tool_calls"]; !known {
		in.ToolCalls = f.callNames(target)
	}
	f.reviewInput(&in, target)
	return in
}

// reviewInput gives a target the review root, or says why it is unknown.
func (f *scoreFacts) reviewInput(in *workflowengine.ScoreInput, target scoreTarget) {
	if f.review == nil {
		in.Unknown["review"] = describeCoverage(Coverage{State: CoverageNotCaptured, Reason: EvalNoReviewLoop})
		return
	}
	var step store.WorkflowStep
	for _, s := range f.view.Steps {
		if s.Path == target.path {
			step = s
		}
	}
	root, passUnknown := f.review.at(target, step, f.outputsOf(target))
	in.Roots["review"] = root
	if passUnknown != "" {
		in.Unknown["review."+workflowengine.ReviewPassField] = passUnknown
	}
}

// outputsOf are a run's outputs, or a step attempt's (its step's when the
// attempt kept none).
func (f *scoreFacts) outputsOf(target scoreTarget) any {
	if target.attempt == nil {
		return scoreJSONObject(f.run.OutputsJSON)
	}
	if target.attempt.OutputsJSON != nil {
		return scoreJSONObject(*target.attempt.OutputsJSON)
	}
	for _, step := range f.view.Steps {
		if step.Path == target.path {
			return scoreJSONObject(step.OutputsJSON)
		}
	}
	return map[string]any{}
}

// stepsRoot is each step's outputs and effects, by ID and by loop/id: for a
// step that ran more than once, the instance in the target's loop pass,
// else the last.
func (f *scoreFacts) stepsRoot(target scoreTarget) map[string]any {
	chosen := map[string]store.WorkflowStep{}
	choose := func(key string, step store.WorkflowStep) {
		if current, ok := chosen[key]; ok && inScopeOf(current.Path, target.path) && !inScopeOf(step.Path, target.path) {
			return
		}
		chosen[key] = step
	}
	for _, step := range f.view.Steps {
		if step.LatestAttempt == 0 {
			continue
		}
		choose(step.StepID, step)
		choose(definitionPath(step.Path), step)
	}
	out := map[string]any{}
	for key, step := range chosen {
		out[key] = map[string]any{"outputs": scoreJSONObject(step.OutputsJSON), "effects": f.effectsOf(step)}
	}
	return out
}

// inScopeOf says a step instance is in the scope of target's (the same
// loop pass); a run target has no scope.
func inScopeOf(path, target string) bool {
	if target == "" {
		return false
	}
	parent, _ := workflowengine.SplitStepPath(path)
	targetParent, _ := workflowengine.SplitStepPath(target)
	return parent == targetParent
}

// effectsOf are a step instance's effects: the records of what it made or,
// in a trial, captured, with the payload it was given. A step whose type is
// captured in a trial and that made no record ran for real: its effect is
// what it was given.
func (f *scoreFacts) effectsOf(step store.WorkflowStep) []any {
	with := scoreJSONObject(step.ResolvedInputsJSON)
	out := []any{}
	for _, effect := range f.effects {
		if effect.Path != step.Path {
			continue
		}
		var payload any = with
		if effect.Payload != "" {
			payload = scoreJSONValue(effect.Payload)
		}
		out = append(out, map[string]any{"effect": effect.Effect, "state": effect.State, "provider": effect.Provider,
			"target": effect.Target, "summary": effect.Summary, "key": effect.Key, "remote_id": effect.RemoteID, "url": effect.URL,
			"payload": payload})
	}
	declaration, declared := ShadowDeclarationOf(step.ExecutorType)
	outward := declared && (declaration.Mode == ShadowCapture || declaration.Foreign == ShadowCapture)
	if len(out) == 0 && outward && step.Status == "succeeded" && f.run.TrialMode == "" {
		provider, _ := with["bot"].(string)
		if provider == "" {
			provider, _ = with["provider"].(string)
		}
		out = append(out, map[string]any{"effect": step.ExecutorType, "state": store.WorkflowEffectDone, "provider": provider, "payload": with})
	}
	return out
}

// targetTrace is the trace a target reads: a step attempt's, or nil for the
// run.
func (f *scoreFacts) targetTrace(target scoreTarget) (*AttemptTrace, *StepTrace) {
	if target.attempt == nil {
		return nil, nil
	}
	for i := range f.trace.Steps {
		step := &f.trace.Steps[i]
		if step.Path != target.path {
			continue
		}
		for j := range step.Attempts {
			if step.Attempts[j].ID == target.attempt.ID {
				return &step.Attempts[j], step
			}
		}
	}
	return nil, nil
}

// traceRoot is the trace as a target's scorer reads it, why each signal not
// known is not, and why each known only in part is (its value a lower bound,
// which scores only where that bound settles a check).
//
// A partial(card_level) signal (stalls, heals, nudges: kept per card, not
// per attempt) is read as known: it is the whole of what the card did, and
// the stall scorer reads it as such (spec LEG-905 § Scorers).
func (f *scoreFacts) traceRoot(target scoreTarget) (map[string]any, map[string]string, map[string]string) {
	root, unknown, partial := map[string]any{}, map[string]string{}, map[string]string{}
	coverage := f.traceCoverage(target)
	values := f.traceValues(target)
	for path, cov := range coverage {
		value, ok := values[path]
		if cov.State != CoverageCaptured && cov.State != CoveragePartial || !ok {
			unknown[path] = describeCoverage(cov)
			continue
		}
		if cov.State == CoveragePartial && cov.Reason != "card_level" {
			partial[path] = describeCoverage(cov)
		}
		setPath(root, strings.Split(strings.TrimPrefix(path, "trace."), "."), value)
	}
	// Session counters and window observations belong to a single
	// attempt. A run with multiple agents has no single window or edit clock.
	attempt, _ := f.targetTrace(target)
	if attempt == nil && len(f.trace.Steps) == 1 && len(f.trace.Steps[0].Attempts) == 1 {
		attempt = &f.trace.Steps[0].Attempts[0]
	}
	for _, name := range []string{"compactions", "compaction_s", "reopens", "first_verified_s", "verified", "requested_window", "observed_window", "context_before", "context_after", "next_input"} {
		unknown["trace."+name] = "not_captured (session)"
	}
	if attempt != nil && attempt.Session != nil {
		r := attempt.Session
		put := func(name string, value any) { delete(unknown, "trace."+name); root[name] = value }
		put("compactions", len(r.Compactions))
		put("reopens", r.Reopens)
		put("observed_window", r.Observed)
		if r.Requested != nil {
			put("requested_window", *r.Requested)
		}
		var ms int64
		for _, c := range r.Compactions {
			ms += c.DurationMS
		}
		put("compaction_s", float64(ms)/1000)
		if r.FirstVerifiedMS != nil {
			put("first_verified_s", float64(*r.FirstVerifiedMS)/1000)
		}
		if r.Verified != nil {
			passed := 0
			if *r.Verified {
				passed = 1
			}
			put("verified", passed)
		}
		if n := len(r.Compactions); n > 0 {
			last := r.Compactions[n-1]
			if last.Before != nil {
				put("context_before", last.Before.Tokens)
			}
			if last.After != nil {
				put("context_after", last.After.Tokens)
			}
			if last.NextInput != nil {
				put("next_input", last.NextInput.Tokens)
			}
		}
	}
	return root, unknown, partial
}

func describeCoverage(c Coverage) string {
	if c.Reason == "" {
		return c.State
	}
	return fmt.Sprintf("%s (%s)", c.State, c.Reason)
}

func setPath(root map[string]any, names []string, value any) {
	for _, name := range names[:len(names)-1] {
		next, ok := root[name].(map[string]any)
		if !ok {
			next = map[string]any{}
			root[name] = next
		}
		root = next
	}
	root[names[len(names)-1]] = value
}

// traceSignals are a target's signals by trace field: its attempt's, or for
// the run its steps' added up.
func (f *scoreFacts) traceSignals(target scoreTarget) (TraceSums, Signal[int64], *AttemptTrace) {
	attempt, step := f.targetTrace(target)
	if attempt != nil {
		return attempt.TraceSums, step.Retries, attempt
	}
	totals := make([]AttemptTrace, len(f.trace.Steps))
	retries := make([]Signal[int64], len(f.trace.Steps))
	for i, step := range f.trace.Steps {
		totals[i], retries[i] = AttemptTrace{TraceSums: step.Total}, step.Retries
	}
	return sumAttempts(totals), sumSignals(retries, func(a, b int64) int64 { return a + b }), nil
}

// traceCoverage is each trace field's coverage, by the path of its signal
// (trace.tokens for every trace.tokens.*).
func (f *scoreFacts) traceCoverage(target scoreTarget) map[string]Coverage {
	sums, retries, attempt := f.traceSignals(target)
	out := map[string]Coverage{
		"trace.wall_s": sums.WallMS.Coverage, "trace.working_s": sums.WorkingMS.Coverage, "trace.waiting_s": sums.WaitingMS.Coverage,
		"trace.error_s": sums.ErrorMS.Coverage, "trace.tokens": sums.Tokens.Coverage, "trace.cost_usd": sums.CostUSD.Coverage,
		"trace.tool_calls": sums.ToolCalls.Coverage, "trace.retries": retries.Coverage, "trace.heals": sums.Heals.Coverage,
		"trace.nudges": sums.Nudges.Coverage, "trace.stalls": sums.Stalls.Coverage, "trace.hook_blocks": sums.HookBlocks.Coverage,
		"trace.permission_prompts": sums.PermissionPrompts.Coverage, "trace.broker_refusals": sums.BrokerRefusals.Coverage,
		"trace.plans": sums.Plans.Coverage,
	}
	run := Coverage{State: CoverageNotApplicable, Reason: "run_level"}
	out["trace.agent_tool"], out["trace.tool_version"], out["trace.tier"], out["trace.models"] = run, run, run, f.runModels().Coverage
	if attempt != nil {
		out["trace.agent_tool"], out["trace.tool_version"], out["trace.tier"], out["trace.models"] = attempt.AgentTool.Coverage, attempt.ToolVersion.Coverage, attempt.Tier.Coverage, attempt.Models.Coverage
	}
	return out
}

// traceValues are the known values, by the same paths as traceCoverage.
func (f *scoreFacts) traceValues(target scoreTarget) map[string]any {
	sums, retries, attempt := f.traceSignals(target)
	out := map[string]any{}
	seconds := func(path string, s Signal[int64]) {
		if s.Known() {
			out[path] = float64(*s.Value) / 1000
		}
	}
	count := func(path string, s Signal[int64]) {
		if s.Known() {
			out[path] = *s.Value
		}
	}
	seconds("trace.wall_s", sums.WallMS)
	seconds("trace.working_s", sums.WorkingMS)
	seconds("trace.waiting_s", sums.WaitingMS)
	seconds("trace.error_s", sums.ErrorMS)
	for path, s := range map[string]Signal[int64]{"trace.retries": retries, "trace.heals": sums.Heals, "trace.nudges": sums.Nudges,
		"trace.stalls": sums.Stalls, "trace.hook_blocks": sums.HookBlocks, "trace.permission_prompts": sums.PermissionPrompts,
		"trace.broker_refusals": sums.BrokerRefusals, "trace.plans": sums.Plans} {
		count(path, s)
	}
	if sums.Tokens.Known() {
		t := *sums.Tokens.Value
		out["trace.tokens"] = map[string]any{"total": t.Total, "input": t.Input, "output": t.Output, "cache_read": t.CacheRead, "cache_write": t.CacheWrite, "requests": t.Requests}
	}
	if sums.CostUSD.Known() {
		out["trace.cost_usd"] = *sums.CostUSD.Value
	}
	if sums.ToolCalls.Known() {
		c := *sums.ToolCalls.Value
		byName := map[string]any{}
		for name, n := range c.ByName {
			byName[name] = n
		}
		out["trace.tool_calls"] = map[string]any{"total": c.Total, "errors": c.Errors, "by_name": byName}
	}
	models := f.runModels()
	if attempt != nil {
		models = attempt.Models
		for path, s := range map[string]Signal[string]{"trace.agent_tool": attempt.AgentTool, "trace.tool_version": attempt.ToolVersion, "trace.tier": attempt.Tier} {
			if s.Known() {
				out[path] = *s.Value
			}
		}
	}
	if models.Known() {
		list := make([]any, len(*models.Value))
		for i, m := range *models.Value {
			list[i] = m
		}
		out["trace.models"] = list
	}
	return out
}

// runModels are the models of every attempt of the run.
func (f *scoreFacts) runModels() Signal[[]string] {
	var signals []Signal[[]string]
	for _, step := range f.trace.Steps {
		for _, attempt := range step.Attempts {
			signals = append(signals, attempt.Models)
		}
	}
	sum := sumSignals(signals, func(a, b []string) []string {
		out := slices.Concat(a, b)
		slices.Sort(out)
		return slices.Compact(out)
	})
	return sum
}

// callNames are the normalized names of a target's tool calls in the order
// they started: its attempt's, or every attempt's for the run.
func (f *scoreFacts) callNames(target scoreTarget) []string {
	type timed struct {
		at   int64
		name string
	}
	var calls []timed
	for _, step := range f.trace.Steps {
		for _, attempt := range step.Attempts {
			if attempt.ExecutionID == "" || target.attempt != nil && attempt.ID != target.attempt.ID {
				continue
			}
			from, to := attemptBounds(attempt)
			for _, call := range f.calls[attempt.ExecutionID] {
				at := call.RecordedMs
				if call.StartedMs != nil {
					at = *call.StartedMs
				}
				if at >= from && at < to {
					calls = append(calls, timed{at, call.Name})
				}
			}
		}
	}
	sort.SliceStable(calls, func(i, j int) bool { return calls[i].at < calls[j].at })
	names := make([]string, len(calls))
	for i, call := range calls {
		names[i] = call.name
	}
	return names
}

// attemptBounds is an attempt's window as the trace takes it: from its
// start to a second after its end.
func attemptBounds(attempt AttemptTrace) (int64, int64) {
	start, _ := parseStoreTime(attempt.StartedAt)
	end, ok := parseStoreTime(derefString(attempt.EndedAt))
	if !ok {
		return start.UnixMilli(), 1<<62 - 1
	}
	return start.UnixMilli(), end.UnixMilli() + 1000
}

// coverageOf is the coverage of what a path under trace. read.
func (f *scoreFacts) coverageOf(target scoreTarget, path string) (Coverage, bool) {
	if !strings.HasPrefix(path, "trace.") {
		return Coverage{}, false
	}
	coverage := f.traceCoverage(target)
	for key := path; key != "trace"; {
		if c, ok := coverage[key]; ok {
			return c, true
		}
		i := strings.LastIndex(key, ".")
		if i < 0 {
			break
		}
		key = key[:i]
	}
	return Coverage{}, false
}

// executionOf is the execution of a target's attempt, "" for the run.
func (f *scoreFacts) executionOf(target scoreTarget) string {
	if attempt, _ := f.targetTrace(target); attempt != nil {
		return attempt.ExecutionID
	}
	return ""
}

func scoreJSONObject(text string) map[string]any {
	out, _ := scoreJSONValue(text).(map[string]any)
	if out == nil {
		out = map[string]any{}
	}
	return out
}

func scoreJSONValue(text string) any {
	var value any
	if strings.TrimSpace(text) == "" || json.Unmarshal([]byte(text), &value) != nil {
		return nil
	}
	return value
}
