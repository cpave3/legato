package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Scoring live runs (LEG-912, spec LEG-905 § Scoring engine). A live eval
// scores the runs of its subject workflow that end after its scorer, at its
// digest, was first loaded: check and trace scores at once, threshold
// scores after the next token-capture pass. It runs in the process that
// serves the broker: a run-ended listener, and a sweep that catches what
// ended while no process scored and retries a transient error once.

const (
	// EvalScoreSweepEvery is how often the sweep runs.
	EvalScoreSweepEvery = 30 * time.Second
	// EvalScoreTimeout bounds one score.
	EvalScoreTimeout = 30 * time.Second
	// evalScoreBatch is how many runs one sweep scores per scorer at most.
	evalScoreBatch = 50
	// maxScoreReason is a score's reason's size at most.
	maxScoreReason = 4 << 10
)

// The reasons of a score that is not scored.
const (
	// EvalAwaitingTokenCapture: a threshold score waits for the token
	// usage capture's next pass after its run ended.
	EvalAwaitingTokenCapture = "awaiting_token_capture"
	// EvalStepNotRun: the scorer's step has no attempt in the run.
	EvalStepNotRun = "step_not_run"
	// EvalInfra: the run failed for an infrastructure reason, never the
	// agent's.
	EvalInfra = "infra"
)

// EvalInfraCodes are the step error codes that mean infrastructure
// trouble: a failed run with one scores unknown (infra).
var EvalInfraCodes = []string{"clone_failed", "spawn_refused", "no_broker", "interrupted", "sandbox_off", "agent_error"}

// EvalScoreRequest is what a scorer kind scores: one target of one run (the
// run, or a step instance's final attempt).
type EvalScoreRequest struct {
	Eval   workflowengine.LoadedEval
	Scorer workflowengine.Scorer
	Run    store.WorkflowRun
	// StepPath is the step instance's, "" for a run scorer.
	StepPath string
	// Input is what the run gave, as the scorer's paths read it.
	Input workflowengine.ScoreInput
	// TokensCaptured says the token usage capture has passed since the run
	// ended.
	TokensCaptured bool
}

// EvalScorerKind scores one kind of scorer. A kind it has none for scores
// pending: model (LEG-932), human (LEG-915) and skill_check (LEG-929,
// EvalSkillCheck.Score) plug in here with SetKind.
type EvalScorerKind func(ctx context.Context, req EvalScoreRequest) workflowengine.ScoreOutcome

// EvalScoringOptions are what scoring reads.
type EvalScoringOptions struct {
	// Evals are the evals as loaded now (EvalService.List).
	Evals func(context.Context) []workflowengine.LoadedEval
	// Owner says whether this process scores: the one that serves the
	// broker. Nil scores always.
	Owner func() bool
	// References reads the runs' reference snapshots; without it every
	// reference is unknown (no_reference_snapshot).
	References *EvalReferences
	// Budget says whether a score may be made now, and why not: a score it
	// refuses waits pending with that reason. overBudget is a re-score's
	// --over-budget, which may lift only the eval's own token and trial
	// caps, never meter_ceiling or a latched usage rule. Nil allows all;
	// budgets are LEG-920's.
	Budget func(ctx context.Context, req EvalScoreRequest, overBudget bool) (allowed bool, reason string)
	// Location is the operator's time zone, which a re-score's window is
	// read in; time.Local when nil.
	Location *time.Location
	Now      func() time.Time
	// Bus hears EventEvalScoresChanged of each write; nil for none.
	Bus *events.Bus
	// Tell tells the other processes the same (IPC eval_scores_changed);
	// nil for nobody.
	Tell func(events.EvalScoresChangedPayload)
}

// EvalScoring scores live runs.
type EvalScoring struct {
	db     *store.Store
	opts   EvalScoringOptions
	traces *TraceReader
	mu     sync.Mutex
	kinds  map[string]EvalScorerKind
	// scoring serializes scoring, so the listener and the sweep never score
	// one run twice at once.
	scoring sync.Mutex
}

// NewEvalScoring makes the live scorer.
func NewEvalScoring(db *store.Store, opts EvalScoringOptions) *EvalScoring {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &EvalScoring{db: db, opts: opts, traces: NewTraceReader(db), kinds: map[string]EvalScorerKind{}}
	s.kinds[workflowengine.ScorerKindCheck] = scoreFromFacts
	s.kinds[workflowengine.ScorerKindTrace] = scoreFromFacts
	s.kinds[workflowengine.ScorerKindThreshold] = scoreThreshold
	s.kinds[workflowengine.ScorerKindHuman] = s.scoreHuman
	return s
}

// SetKind sets how a kind of scorer scores.
func (s *EvalScoring) SetKind(kind string, score EvalScorerKind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kinds[kind] = score
}

func (s *EvalScoring) kind(kind string) EvalScorerKind {
	s.mu.Lock()
	defer s.mu.Unlock()
	if score, ok := s.kinds[kind]; ok {
		return score
	}
	return awaitingKind
}

func scoreFromFacts(_ context.Context, req EvalScoreRequest) workflowengine.ScoreOutcome {
	return workflowengine.ScoreScorer(req.Scorer, req.Input)
}

// scoreThreshold waits for the token usage capture: a run's tokens are
// read after it ends.
func scoreThreshold(_ context.Context, req EvalScoreRequest) workflowengine.ScoreOutcome {
	if !req.TokensCaptured {
		return workflowengine.ScoreOutcome{Status: workflowengine.ScorePending, Reason: EvalAwaitingTokenCapture}
	}
	return workflowengine.ScoreScorer(req.Scorer, req.Input)
}

// awaitingKind is a kind scored elsewhere, or by a later build: its row
// waits, pending.
func awaitingKind(_ context.Context, req EvalScoreRequest) workflowengine.ScoreOutcome {
	return workflowengine.ScoreOutcome{Status: workflowengine.ScorePending, Reason: "awaiting_" + req.Scorer.Kind}
}

func (s *EvalScoring) owner() bool { return s.opts.Owner == nil || s.opts.Owner() }

// RunEnded scores a run that ended, for every live eval of its workflow
// (WorkflowRunEndedListener). Another process's ends are the sweep's.
func (s *EvalScoring) RunEnded(ctx context.Context, end WorkflowRunEnd) {
	if end.Gone || !s.owner() {
		return
	}
	view, err := s.db.GetWorkflowRun(ctx, end.RunID)
	if err != nil {
		log.Printf("evals: reading run %s to score it: %v", end.RunID, err)
		return
	}
	trialEval := ""
	if view.Run.TrialMode == store.TrialPure {
		if trial, err := s.db.EvalTrialOfRun(ctx, end.RunID); err == nil {
			trialEval = trial.EvalName
		}
	}
	for _, loaded := range s.liveEvals(ctx) {
		if loaded.Eval.Kind == workflowengine.EvalPure && loaded.Name == trialEval ||
			loaded.Eval.Kind == workflowengine.EvalLive && loaded.Eval.Subject.Workflow == view.Run.WorkflowName {
			s.sweepEval(ctx, loaded)
		}
	}
}

// ScoreTrialKind scores a trial's run with its eval's scorers of one kind
// now, in whatever process calls it: the after-trial step that runs the
// skill_check scorers before the trial's world is torn down (LEG-929). A
// score it cannot make yet stays pending for the sweep.
func (s *EvalScoring) ScoreTrialKind(ctx context.Context, trial store.EvalTrial, kind string) {
	if trial.RunID == nil {
		return
	}
	s.scoring.Lock()
	defer s.scoring.Unlock()
	written := &scoresWritten{}
	defer func() { s.Changed(written.payload()) }()
	for _, loaded := range s.liveEvals(ctx) {
		if loaded.Name != trial.EvalName {
			continue
		}
		for _, scorer := range loaded.Eval.Scorers {
			if scorer.Kind != kind {
				continue
			}
			if err := s.scoreRun(ctx, written, loaded, scorer, *trial.RunID); err != nil {
				log.Printf("evals: scoring trial %s with %s/%s: %v", trial.ID, loaded.Name, scorer.Name, err)
			}
		}
	}
}

// RunsHeld holds no run: the sweep finds what the listener missed.
func (s *EvalScoring) RunsHeld(context.Context) ([]string, error) { return nil, nil }

// Sweep records each live eval's scorer loads and scores the runs of its
// subject that ended since, then what waits: threshold scores after a
// token-capture pass, and a transient error once more.
func (s *EvalScoring) Sweep(ctx context.Context) {
	if !s.owner() {
		return
	}
	for _, loaded := range s.liveEvals(ctx) {
		s.sweepEval(ctx, loaded)
	}
}

// liveEvals are the valid evals that score runs: live evals of a subject
// workflow, and pure evals, which score their own trials' runs (LEG-927).
func (s *EvalScoring) liveEvals(ctx context.Context) []workflowengine.LoadedEval {
	if s.opts.Evals == nil {
		return nil
	}
	var out []workflowengine.LoadedEval
	for _, loaded := range s.opts.Evals(ctx) {
		if loaded.Valid && loaded.Eval != nil && (loaded.Eval.Kind == workflowengine.EvalLive && loaded.Eval.Subject.Workflow != "" || loaded.Eval.Kind == workflowengine.EvalPure) {
			out = append(out, loaded)
		}
	}
	return out
}

func (s *EvalScoring) sweepEval(ctx context.Context, loaded workflowengine.LoadedEval) {
	s.scoring.Lock()
	defer s.scoring.Unlock()
	now := s.opts.Now().UnixMilli()
	written := &scoresWritten{}
	defer func() { s.Changed(written.payload()) }()
	for _, scorer := range loaded.Eval.Scorers {
		digest := loaded.ScorerDigests[scorer.Name]
		load, err := s.db.RecordEvalScorerLoad(ctx, store.EvalScorerLoad{EvalName: loaded.Name, ScorerName: scorer.Name,
			ScorerDigest: digest, EvalDigest: loaded.Digest, FirstLoadedMs: now})
		if err != nil {
			log.Printf("evals: recording the load of %s/%s: %v", loaded.Name, scorer.Name, err)
			continue
		}
		var runs []string
		if loaded.Eval.Kind == workflowengine.EvalPure {
			runs, err = s.db.PureTrialRunsToScore(ctx, loaded.Name, scorer.Name, digest, evalScoreBatch)
		} else {
			runs, err = s.db.RunsToScore(ctx, loaded.Eval.Subject.Workflow, loaded.Name, scorer.Name, digest, load.FirstLoadedMs, evalScoreBatch)
		}
		if err != nil {
			log.Printf("evals: the runs %s/%s scores: %v", loaded.Name, scorer.Name, err)
			continue
		}
		for _, runID := range runs {
			if err := s.scoreRun(ctx, written, loaded, scorer, runID); err != nil {
				log.Printf("evals: scoring run %s with %s/%s: %v", runID, loaded.Name, scorer.Name, err)
			}
		}
		s.again(ctx, written, loaded, scorer, digest)
		if scorer.MarksFindings() {
			s.recheckPrecision(ctx, written, loaded, scorer)
		}
	}
}

// again scores what waits of a scorer's current digest: pending scores of a
// kind this process scores, and a timeout, retried once.
func (s *EvalScoring) again(ctx context.Context, written *scoresWritten, loaded workflowengine.LoadedEval, scorer workflowengine.Scorer, digest string) {
	scores, err := s.db.ListEvalScores(ctx, store.EvalScoreFilter{EvalName: loaded.Name, ScorerName: scorer.Name})
	if err != nil {
		log.Printf("evals: the scores of %s/%s: %v", loaded.Name, scorer.Name, err)
		return
	}
	runs := map[string]bool{}
	for _, score := range scores {
		if score.ScorerDigest == digest && s.due(score) {
			runs[score.RunID] = true
		}
	}
	ids := slices.Sorted(maps.Keys(runs))
	for _, runID := range ids {
		if err := s.scoreRun(ctx, written, loaded, scorer, runID); err != nil {
			log.Printf("evals: scoring run %s with %s/%s again: %v", runID, loaded.Name, scorer.Name, err)
		}
	}
}

// due says a score is scored again: pending, or a transient error not yet
// retried.
func (s *EvalScoring) due(score store.EvalScore) bool {
	switch score.Status {
	case workflowengine.ScorePending:
		return true
	case workflowengine.ScoreError:
		return score.ErrorCode == workflowengine.ScoreErrorTimeout && score.Tries < 2
	}
	return false
}

// scoreTarget is what one score is of: the run, or a step instance's final
// attempt.
type scoreTarget struct {
	path    string
	attempt *store.WorkflowStepAttempt
}

// scoreRun scores a run with one scorer: once for the run, or once per
// instance of its step (a step in a loop has one per pass).
func (s *EvalScoring) scoreRun(ctx context.Context, written *scoresWritten, loaded workflowengine.LoadedEval, scorer workflowengine.Scorer, runID string) error {
	return s.scoreRunAs(ctx, loaded, scorer, runID, scorePolicy{by: "auto", due: s.due, written: written})
}

// scorePolicy is how a scoring pass treats a run: who scores (auto or
// rescore), which live rows it writes again, and whether it lifts the
// eval's own caps (--over-budget).
type scorePolicy struct {
	by         string
	due        func(store.EvalScore) bool
	overBudget bool
	// tally, when set, is told each score written.
	tally func(store.EvalScore)
	// written, when set, collects the runs and evals written, to be told
	// of once (Changed).
	written *scoresWritten
}

func (s *EvalScoring) scoreRunAs(ctx context.Context, loaded workflowengine.LoadedEval, scorer workflowengine.Scorer, runID string, policy scorePolicy) error {
	view, err := s.db.GetWorkflowRun(ctx, runID)
	if err != nil {
		return err
	}
	if !WorkflowRunTerminal(view.Run.Status) {
		return nil
	}
	facts, err := s.runFacts(ctx, view)
	if err != nil {
		return err
	}
	refs, err := s.opts.References.read(ctx, loaded, runID)
	if err != nil {
		return err
	}
	digest := loaded.ScorerDigests[scorer.Name]
	base := store.EvalScore{RunID: runID, ScorerName: scorer.Name, ScorerDigest: digest, ScorerKind: scorer.Kind,
		EvalName: loaded.Name, EvalDigest: loaded.Digest, SubjectDigest: view.Run.DefinitionDigest, Type: scorer.Type, Unit: scorer.Unit,
		ObservedVariantJSON: facts.observed, By: policy.by}
	targets := scoreTargets(view, scorer)
	if len(targets) == 0 {
		base.StepPath, base.Status, base.Reason = scorer.At.Step, workflowengine.ScoreSkipped, EvalStepNotRun
		existing, err := s.db.GetEvalScore(ctx, store.EvalScoreKey{RunID: runID, StepPath: base.StepPath, ScorerName: scorer.Name, Digest: digest})
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if existing != nil && !policy.due(*existing) {
			return nil
		}
		return s.putAs(ctx, base, policy)
	}
	for _, target := range targets {
		score := base
		score.StepPath = target.path
		if target.attempt != nil {
			score.Attempt = target.attempt.AttemptNumber
		}
		existing, err := s.db.GetEvalScore(ctx, store.EvalScoreKey{RunID: runID, StepPath: score.StepPath, Attempt: score.Attempt, ScorerName: scorer.Name, Digest: digest})
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if existing != nil && !policy.due(*existing) {
			continue
		}
		outcome := s.outcome(ctx, loaded, scorer, view, facts, refs, target, policy)
		if existing != nil && existing.Status == workflowengine.ScorePending && outcome.Status == workflowengine.ScorePending {
			continue
		}
		fillScore(&score, outcome, facts, refs, target)
		if err := s.putAs(ctx, score, policy); err != nil {
			return err
		}
	}
	return nil
}

func (s *EvalScoring) putAs(ctx context.Context, score store.EvalScore, policy scorePolicy) error {
	if len(score.Reason) > maxScoreReason {
		score.Reason = score.Reason[:maxScoreReason]
	}
	written, err := s.db.PutEvalScore(ctx, score)
	if err != nil {
		return err
	}
	if !written {
		// Another writer scored this key first: its score stands, and this
		// one is neither tallied nor told.
		return nil
	}
	if policy.written != nil {
		policy.written.add(score.RunID, score.EvalName)
	}
	if policy.tally != nil {
		policy.tally(score)
	}
	return nil
}

// put writes a score and notes it among what was written.
func (s *EvalScoring) put(ctx context.Context, written *scoresWritten, score store.EvalScore) error {
	return s.putAs(ctx, score, scorePolicy{written: written})
}

// Write writes scores over the live rows of their keys and tells of them
// once (Changed): the one way scores are written, so that every process
// hears of each (LEG-934). The scores before a failed one are written and
// told.
func (s *EvalScoring) Write(ctx context.Context, scores ...store.EvalScore) error {
	written := &scoresWritten{}
	defer func() { s.Changed(written.payload()) }()
	for _, score := range scores {
		if err := s.put(ctx, written, score); err != nil {
			return err
		}
	}
	return nil
}

// Changed tells of scores written or superseded, here on the bus and to the
// other processes: its runs and evals sorted, once each, or as a resync past
// EvalScoreRunsNamed runs. A payload naming nothing, and no resync, is not
// told. Write calls it; a writer that changes scores another way (a
// re-score superseding them) calls it after.
func (s *EvalScoring) Changed(p events.EvalScoresChangedPayload) {
	p.RunIDs, p.Evals = sortedOnce(p.RunIDs), sortedOnce(p.Evals)
	if len(p.RunIDs) == 0 && !p.Resync {
		return
	}
	p = LimitEvalScores(p)
	if s.opts.Bus != nil {
		s.opts.Bus.Publish(events.Event{Type: events.EventEvalScoresChanged, At: s.opts.Now(), Payload: p})
	}
	if s.opts.Tell != nil {
		s.opts.Tell(p)
	}
}

// EvalScoreRunsNamed is how many runs one EventEvalScoresChanged names: more
// are told as a resync.
const EvalScoreRunsNamed = 100

// LimitEvalScores makes a payload naming more than EvalScoreRunsNamed runs
// a resync naming none; its evals stay.
func LimitEvalScores(p events.EvalScoresChangedPayload) events.EvalScoresChangedPayload {
	if p.Resync || len(p.RunIDs) > EvalScoreRunsNamed {
		p.Resync, p.RunIDs = true, nil
	}
	return p
}

func sortedOnce(values []string) []string {
	out := slices.DeleteFunc(slices.Clone(values), func(v string) bool { return v == "" })
	slices.Sort(out)
	return slices.Compact(out)
}

// scoresWritten are the runs and evals whose scores one pass wrote.
type scoresWritten struct {
	runs, evals []string
}

func (w *scoresWritten) add(runID, eval string) {
	w.runs, w.evals = append(w.runs, runID), append(w.evals, eval)
}

func (w *scoresWritten) payload() events.EvalScoresChangedPayload {
	return events.EvalScoresChangedPayload{RunIDs: w.runs, Evals: w.evals}
}

// outcome scores one target with its kind, within EvalScoreTimeout.
func (s *EvalScoring) outcome(ctx context.Context, loaded workflowengine.LoadedEval, scorer workflowengine.Scorer, view *store.WorkflowRunView, facts *scoreFacts, refs evalReferenceRead, target scoreTarget, policy scorePolicy) workflowengine.ScoreOutcome {
	if code := infraCode(view); code != "" {
		return workflowengine.ScoreOutcome{Status: workflowengine.ScoreUnknown, Reason: EvalInfra + ": " + code}
	}
	input := facts.input(view, target)
	input.Dir = filepath.Dir(loaded.Path)
	input.Roots["reference"] = refs.values
	maps.Copy(input.Unknown, refs.unknown)
	input.Unreadable = refs.unreadable
	req := EvalScoreRequest{Eval: loaded, Scorer: scorer, Run: view.Run, StepPath: target.path, Input: input, TokensCaptured: facts.tokensCaptured}
	if s.opts.Budget != nil {
		if allowed, reason := s.opts.Budget(ctx, req, policy.overBudget); !allowed {
			return workflowengine.ScoreOutcome{Status: workflowengine.ScorePending, Reason: reason}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, EvalScoreTimeout)
	defer cancel()
	done := make(chan workflowengine.ScoreOutcome, 1)
	score := s.kind(scorer.Kind)
	go func() { done <- score(ctx, req) }()
	select {
	case outcome := <-done:
		return outcome
	case <-ctx.Done():
		return workflowengine.ScoreOutcome{Status: workflowengine.ScoreError, Code: workflowengine.ScoreErrorTimeout, Reason: fmt.Sprintf("scoring took over %s", EvalScoreTimeout)}
	}
}

// fillScore puts an outcome on a score: its status, value and pass, and the
// coverage of the trace fields it read.
func fillScore(score *store.EvalScore, outcome workflowengine.ScoreOutcome, facts *scoreFacts, refs evalReferenceRead, target scoreTarget) {
	score.Status, score.ErrorCode, score.Reason = outcome.Status, outcome.Code, outcome.Reason
	if outcome.Status == workflowengine.ScoreScored {
		score.Value, score.Pass = outcome.Value, outcome.Pass
	}
	evidence := map[string]any{"run": score.RunID}
	if target.attempt != nil {
		evidence["attempt"] = target.attempt.ID
	}
	if execution := facts.executionOf(target); execution != "" {
		evidence["execution"] = execution
	}
	// The reference snapshots it read, by digest.
	read := map[string]string{}
	for _, path := range outcome.Read {
		name, _, _ := strings.Cut(strings.TrimPrefix(path, "reference."), ".")
		if digest, ok := refs.digests[name]; ok && strings.HasPrefix(path, "reference.") {
			read[name] = digest
		}
	}
	if len(read) > 0 {
		evidence["references"] = read
	}
	// What the check found: a finding_overlap's matches and misses.
	for key, value := range outcome.Evidence {
		if _, taken := evidence[key]; !taken {
			evidence[key] = value
		}
	}
	score.EvidenceJSON = mustJSON(evidence)
	coverage := map[string]Coverage{}
	for _, path := range outcome.Read {
		if field, ok := facts.coverageOf(target, path); ok {
			coverage[path] = field
		}
	}
	score.CoverageJSON = mustJSON(coverage)
}

func mustJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(data)
}

// scoreTargets are what a scorer scores in a run: the run, or each
// instance of its step that ran, at its final attempt.
func scoreTargets(view *store.WorkflowRunView, scorer workflowengine.Scorer) []scoreTarget {
	if scorer.At.Run {
		return []scoreTarget{{}}
	}
	var out []scoreTarget
	for _, step := range view.Steps {
		if !stepNamed(step, scorer.At.Step) || step.LatestAttempt == 0 {
			continue
		}
		for i := range view.Attempts {
			attempt := &view.Attempts[i]
			if attempt.Path == step.Path && attempt.AttemptNumber == step.LatestAttempt {
				out = append(out, scoreTarget{path: step.Path, attempt: attempt})
			}
		}
	}
	return out
}

// stepNamed says an eval's step reference (an ID, or loop/id) names a step
// instance of a run, whose path holds its loop passes.
func stepNamed(step store.WorkflowStep, ref string) bool {
	return step.StepID == ref || definitionPath(step.Path) == ref
}

// infraCode is the infrastructure code of a failed run's failure, "" when
// it has none.
func infraCode(view *store.WorkflowRunView) string {
	if view.Run.Status != "failed" {
		return ""
	}
	for _, step := range view.Steps {
		if slices.Contains(EvalInfraCodes, step.ErrorCode) {
			return step.ErrorCode
		}
	}
	return ""
}

// ScoresOf are a run's live scores, as kept (the route reads them through
// EvalScoreReader).
func (s *EvalScoring) ScoresOf(ctx context.Context, runID string) ([]store.EvalScore, error) {
	return s.db.ListEvalScores(ctx, store.EvalScoreFilter{RunID: runID})
}
