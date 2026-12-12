package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Shadow start (LEG-919, spec LEG-905 § Shadow). A primary run of a workflow
// that a loaded shadow eval covers gets one shadow trial (eval_trials), made
// when the primary is recorded and before its first step; the trial's
// shadow run starts off the schedule tick (StartPending). The shadow runs
// the primary's definition, its trigger values normalized again (so task
// inputs resolve), and the non-baseline variant with the fewest completed
// shadow trials; its task is marked legato.eval_shadow. At most one per eval
// and primary, so a reconcile never starts a second.

// ShadowStartEnabled is the one gate on shadow runs. While it is false no
// trial is made and no shadow starts, whatever evals are loaded, and
// `legato eval show` says "shadow start not enabled yet". It was off until
// a shadow was contained: its budget and meter checks (LEG-920), its
// read-only agent (LEG-921) and its engram booted in a copy (LEG-922),
// which turned it on.
const ShadowStartEnabled = true

// ShadowStartDisabledNote is what a shadow eval says while
// ShadowStartEnabled is off.
const ShadowStartDisabledNote = "shadow start not enabled yet"

// Why a shadow trial was skipped (EvalTrial.Reason).
const (
	// EvalSkipSandboxOff: Legato's sandbox is off, which a trial's agent
	// needs.
	EvalSkipSandboxOff = "sandbox_off"
	// EvalSkipMaxConcurrent: evals.max_concurrent trials already hold a
	// place.
	EvalSkipMaxConcurrent = "max_concurrent"
	// EvalSkipCheckFailed: a pre-start check could not tell (fail closed).
	EvalSkipCheckFailed = "check_failed"
)

// EvalUnscoredStartFailed is the reason of a trial whose run could not be
// started; EvalInfra's ("infra: <code>") of one whose run failed with an
// infrastructure code.
const EvalUnscoredStartFailed = "start_failed"

// EvalTrialCandidate is a trial about to be made: its eval, the primary
// run it shadows, and the trial as it would be recorded.
type EvalTrialCandidate struct {
	Eval    workflowengine.LoadedEval
	Primary store.WorkflowRun
	Trial   store.EvalTrial
	// Parts is how many trials it starts at once: a shadow pass of several
	// review parts counts each (LEG-1100); 0 is one. Held is how many of
	// them the eval's counts already hold (the shadow pass's own row).
	Parts, Held int
}

// EvalTrialCheck is a pre-start check of a shadow trial: it returns the
// reason to skip it ("" to go on). An error skips the trial too
// (EvalSkipCheckFailed): a check that cannot tell never lets a shadow
// start. Budgets and the meter ceiling (LEG-920) are checks; the sandbox
// and evals.max_concurrent are built in, and the engram copy (LEG-922,
// EvalShadowOptions.Engrams) comes after them all.
type EvalTrialCheck func(ctx context.Context, candidate EvalTrialCandidate) (skip string, err error)

// EvalShadowOptions are what shadow start reads, each on every call.
type EvalShadowOptions struct {
	// Evals are the loaded evals (EvalService.List).
	Evals func(ctx context.Context) []workflowengine.LoadedEval
	// Enabled says shadows start; nil is off. The runtime passes
	// ShadowStartEnabled.
	Enabled func() bool
	// SandboxOn says Legato's sandbox is on; nil is off.
	SandboxOn func(ctx context.Context) bool
	// MaxConcurrent is evals.max_concurrent: trials that may hold a place
	// at once; nil or under 1 is config.DefaultEvalsMaxConcurrent.
	MaxConcurrent func(ctx context.Context) int
	// PreStart are the checks a trial passes before it is queued, in
	// order, after the sandbox and the concurrency.
	PreStart []EvalTrialCheck
	// Engrams copies the engrams a trial's agents boot (LEG-922), after
	// every other check, so no copy is taken for a shadow that would not
	// start; nil takes none, and a trial's agent that boots an engram is
	// then refused.
	Engrams EvalTrialEngrams
	// Ended are told of each trial whose run ended, before its engram copy
	// is removed: its artifacts kept, then its skill_check scorers (LEG-929).
	Ended []EvalTrialEnded
	// Queued is told a trial was queued, to wake what starts it; nil for
	// nothing.
	Queued func()
}

// EvalTrialEngrams take and remove a trial's engram copy
// (EvalEngramCopies).
type EvalTrialEngrams interface {
	// Take copies the engrams the trial's agents boot: "" when taken or
	// none is needed, else the reason to skip the trial.
	Take(ctx context.Context, candidate EvalTrialCandidate) string
	// Remove removes the trial's copy, if it has one.
	Remove(trialID string)
}

// EvalShadows makes shadow trials and starts their runs.
type EvalShadows struct {
	db        *store.Store
	workflows *WorkflowService
	opts      EvalShadowOptions
	// mu makes a trial's place and its start one step at a time in this
	// process; the store's unique index and SetEvalTrialRun hold across
	// processes.
	mu sync.Mutex
}

// NewEvalShadows makes the shadow starter of a workflow service.
func NewEvalShadows(db *store.Store, workflows *WorkflowService, opts EvalShadowOptions) *EvalShadows {
	return &EvalShadows{db: db, workflows: workflows, opts: opts}
}

func (s *EvalShadows) enabled() bool { return s.opts.Enabled != nil && s.opts.Enabled() }

func (s *EvalShadows) sandboxOn(ctx context.Context) bool {
	return s.opts.SandboxOn != nil && s.opts.SandboxOn(ctx)
}

func (s *EvalShadows) maxConcurrent(ctx context.Context) int {
	if s.opts.MaxConcurrent != nil {
		if n := s.opts.MaxConcurrent(ctx); n > 0 {
			return n
		}
	}
	return config.DefaultEvalsMaxConcurrent
}

// RunCreated makes a shadow trial of a primary run for each loaded shadow
// eval of its workflow (WorkflowRunCreatedListener): pending, or skipped
// with its reason. It never fails the primary.
func (s *EvalShadows) RunCreated(ctx context.Context, created WorkflowRunCreated) {
	if !s.enabled() || s.opts.Evals == nil {
		return
	}
	primary := created.Run
	if primary.ParentRunID != "" || primary.TrialMode != "" {
		return
	}
	if eval, err := IsEvalRun(ctx, s.db, primary.ID); err != nil || eval {
		// An eval's own run is never a primary; one that cannot be told is
		// not shadowed.
		return
	}
	queued := false
	for _, loaded := range s.opts.Evals(ctx) {
		if !shadowsRuns(loaded, primary.WorkflowName) {
			continue
		}
		made, err := s.queue(ctx, loaded, primary, created.RawInputs)
		if err != nil {
			log.Printf("evals: the shadow of run %s for %s: %v", primary.ID, loaded.Name, err)
		}
		queued = queued || made
	}
	if queued && s.opts.Queued != nil {
		s.opts.Queued()
	}
}

// shadowsRuns says an eval re-runs each run of a workflow as a shadow: a
// valid live shadow eval of it. A review loop's eval rides along with each
// real loop as shadow reviews instead (ReviewShadows, LEG-1091), never a
// re-run of the whole workflow.
func shadowsRuns(loaded workflowengine.LoadedEval, workflow string) bool {
	e := loaded.Eval
	return loaded.Valid && e != nil && e.Kind == workflowengine.EvalLive && e.Mode == workflowengine.EvalModeShadow &&
		e.Subject.Workflow == workflow && !e.ReviewsLoop()
}

// queue records one eval's shadow trial of a primary: true when it is
// pending, to start.
func (s *EvalShadows) queue(ctx context.Context, loaded workflowengine.LoadedEval, primary store.WorkflowRun, rawInputs map[string]string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot, err := json.Marshal(loaded.Eval)
	if err != nil {
		return false, err
	}
	variant, err := s.pickVariant(ctx, loaded)
	if err != nil {
		return false, err
	}
	bound := RunVariantFor(loaded.Eval, variant)
	boundJSON, err := json.Marshal(bound)
	if err != nil {
		return false, err
	}
	if rawInputs == nil {
		rawInputs = map[string]string{}
	}
	inputs, err := json.Marshal(rawInputs)
	if err != nil {
		return false, err
	}
	trial := store.EvalTrial{ID: workflowID("et-"), EvalName: loaded.Name, EvalJSON: string(snapshot), EvalDigest: loaded.Digest,
		Mode: store.TrialShadow, VariantName: variant.Name, VariantJSON: string(boundJSON), PrimaryRunID: primary.ID,
		InputsJSON: string(inputs), DueAt: s.dueAt(ctx, primary), Status: store.EvalTrialPending}
	if reason := s.preStart(ctx, EvalTrialCandidate{Eval: loaded, Primary: primary, Trial: trial}); reason != "" {
		trial.Status, trial.Reason = store.EvalTrialSkipped, reason
	}
	if trial.Status != store.EvalTrialPending {
		// A skipped trial keeps no copy (a failed copy leaves none).
		s.removeCopy(trial.ID)
	}
	// Reference snapshots (LEG-913) are taken when the shadow's run starts,
	// by the run-start hook (EvalReferences.RunStarted) every run of a
	// covered workflow passes through: keyed by run, a trial has none to
	// key them by until its run is made.
	err = s.db.InsertEvalTrial(ctx, trial)
	if err != nil {
		// A trial not written keeps no copy: the one written before has
		// its own.
		s.removeCopy(trial.ID)
	}
	if errors.Is(err, store.ErrEvalTrialExists) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return trial.Status == store.EvalTrialPending, nil
}

// preStart runs the checks a trial passes before it is queued: the
// sandbox, evals.max_concurrent, then the checks given. It returns the
// reason to skip, "" to queue.
func (s *EvalShadows) preStart(ctx context.Context, candidate EvalTrialCandidate) string {
	if !s.sandboxOn(ctx) {
		return EvalSkipSandboxOff
	}
	active, err := s.db.ActiveEvalTrials(ctx)
	if err != nil {
		return EvalSkipCheckFailed + ": " + err.Error()
	}
	if active >= s.maxConcurrent(ctx) {
		return EvalSkipMaxConcurrent
	}
	if skip := runTrialChecks(ctx, s.opts.PreStart, candidate); skip != "" {
		return skip
	}
	// The engram copy is last: it is taken only for a trial that starts.
	if s.opts.Engrams != nil {
		return s.opts.Engrams.Take(ctx, candidate)
	}
	return ""
}

// removeCopy removes a trial's engram copy, if it has one.
func (s *EvalShadows) removeCopy(trialID string) {
	if s.opts.Engrams != nil {
		s.opts.Engrams.Remove(trialID)
	}
}

// pickVariant is the non-baseline variant with the fewest completed shadow
// trials, ties in list order: the primary is the baseline. An eval with
// none (load refuses it) runs its first variant.
func (s *EvalShadows) pickVariant(ctx context.Context, loaded workflowengine.LoadedEval) (workflowengine.Variant, error) {
	counts, err := s.db.CompletedEvalTrials(ctx, loaded.Name, store.TrialShadow)
	if err != nil {
		return workflowengine.Variant{}, err
	}
	var best *workflowengine.Variant
	for i := range loaded.Eval.Variants {
		v := &loaded.Eval.Variants[i]
		if v.IsBaseline() {
			continue
		}
		if best == nil || counts[v.Name] < counts[best.Name] {
			best = v
		}
	}
	if best == nil {
		if len(loaded.Eval.Variants) == 0 {
			return workflowengine.Variant{}, fmt.Errorf("eval %s has no variant to shadow with", loaded.Name)
		}
		return loaded.Eval.Variants[0], nil
	}
	return *best, nil
}

// dueAt is the primary's schedule time: the due time its schedule trigger
// fired for, "" for a run no schedule started.
func (s *EvalShadows) dueAt(ctx context.Context, primary store.WorkflowRun) string {
	if primary.TriggerRequestID == "" {
		return ""
	}
	request, err := s.db.GetWorkflowTriggerRequest(ctx, primary.TriggerRequestID)
	if err != nil || request.TriggerKind != workflowengine.TriggerSchedule {
		return ""
	}
	var record triggerEventRecord
	_ = json.Unmarshal([]byte(request.EventJSON), &record)
	schedule, _ := record.Context["schedule"].(map[string]any)
	at, _ := schedule["time"].(string)
	return at
}

// StartPending starts the run of each pending trial, the oldest first: off
// the schedule tick, so it delays neither the primary nor other due
// workflows. Called after a trial is queued and at each reconcile; a trial
// whose run exists is never started again.
func (s *EvalShadows) StartPending(ctx context.Context) {
	if !s.enabled() {
		return
	}
	trials, err := s.db.PendingEvalTrials(ctx)
	if err != nil {
		log.Printf("evals: the pending trials: %v", err)
		return
	}
	for _, trial := range trials {
		if trial.Mode != store.TrialShadow {
			// Pure trials are started by their cells (LEG-927).
			continue
		}
		if err := s.start(ctx, trial); err != nil {
			log.Printf("evals: starting trial %s of %s: %v", trial.ID, trial.EvalName, err)
		}
	}
}

// start starts one pending shadow trial's run.
func (s *EvalShadows) start(ctx context.Context, trial store.EvalTrial) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A run made for it before its row heard of it is adopted.
	if existing, err := s.db.RunMarkedForTrial(ctx, trial.ID); err != nil {
		return err
	} else if existing != "" {
		_, err := s.db.SetEvalTrialRun(ctx, trial.ID, existing)
		return err
	}
	if !s.sandboxOn(ctx) {
		s.removeCopy(trial.ID)
		return s.db.SetEvalTrialStatus(ctx, trial.ID, store.EvalTrialSkipped, EvalSkipSandboxOff)
	}
	primary, err := s.db.GetWorkflowRun(ctx, trial.PrimaryRunID)
	if err != nil {
		return s.unscored(ctx, trial, fmt.Errorf("read the primary run: %w", err))
	}
	var definition workflowengine.Definition
	if err := json.Unmarshal([]byte(primary.Run.DefinitionJSON), &definition); err != nil {
		return s.unscored(ctx, trial, fmt.Errorf("the primary's definition: %w", err))
	}
	var inputs map[string]string
	if err := json.Unmarshal([]byte(trial.InputsJSON), &inputs); err != nil {
		return s.unscored(ctx, trial, fmt.Errorf("the trial's inputs: %w", err))
	}
	bound, err := parseRunVariant(trial.VariantJSON)
	if err != nil {
		return s.unscored(ctx, trial, err)
	}
	marked := WithEvalRun(ctx, EvalShadowMarkKey, EvalMark{Eval: trial.EvalName, Trial: trial.ID})
	_, err = s.workflows.StartEvalRun(marked, &definition, inputs, EvalRunOptions{TrialMode: store.TrialShadow, Variant: bound,
		Recorded: func(runID string) error {
			claimed, err := s.db.SetEvalTrialRun(ctx, trial.ID, runID)
			if err == nil && !claimed {
				err = fmt.Errorf("trial %s already has a run", trial.ID)
			}
			return err
		}})
	if err != nil {
		if current, getErr := s.db.GetEvalTrial(ctx, trial.ID); getErr == nil && current.RunID != nil {
			// The run is recorded and fails as runs do; its end says
			// what the trial is.
			return nil
		}
		return s.unscored(ctx, trial, err)
	}
	return nil
}

func (s *EvalShadows) unscored(ctx context.Context, trial store.EvalTrial, cause error) error {
	s.removeCopy(trial.ID)
	if err := s.db.SetEvalTrialStatus(ctx, trial.ID, store.EvalTrialUnscored, EvalUnscoredStartFailed+": "+cause.Error()); err != nil {
		return err
	}
	return cause
}

// RunEnded ends a shadow trial whose run ended (WorkflowRunEndedListener),
// and no other (a pure trial's end is EvalPure.RunEnded's): a failure
// with an infrastructure code ends it unscored: infra, the Ended hooks
// are told (its artifacts kept, then its skill_check scorers,
// LEG-929), then its engram copy is removed. It is idempotent.
func (s *EvalShadows) RunEnded(ctx context.Context, end WorkflowRunEnd) {
	trial, err := s.db.EvalTrialOfRun(ctx, end.RunID)
	if err != nil || trial.Mode != store.TrialShadow {
		// A pure trial's end is EvalPure's, which tells the same hooks.
		return
	}
	defer s.removeCopy(trial.ID)
	if !end.Gone && end.Status == "failed" && trial.Status != store.EvalTrialUnscored {
		if view, err := s.db.GetWorkflowRun(ctx, end.RunID); err == nil {
			if code := infraCode(view); code != "" {
				if err := s.db.SetEvalTrialStatus(ctx, trial.ID, store.EvalTrialUnscored, EvalInfra+": "+code); err != nil {
					log.Printf("evals: ending trial %s unscored: %v", trial.ID, err)
				}
			}
		}
	}
	for _, ended := range s.opts.Ended {
		ended(ctx, trial)
	}
}

// RunsHeld holds no run: a trial's run is found by its row.
func (s *EvalShadows) RunsHeld(context.Context) ([]string, error) { return nil, nil }

// Trials are an eval's trials, the newest first, at most limit (all when
// 0).
func (s *EvalShadows) Trials(ctx context.Context, evalName string, limit int) ([]store.EvalTrial, error) {
	return ListEvalTrials(ctx, s.db, evalName, limit)
}

// ListEvalTrials are an eval's trials, the newest first, at most limit
// (all when 0): what `legato eval show` lists.
func ListEvalTrials(ctx context.Context, db *store.Store, evalName string, limit int) ([]store.EvalTrial, error) {
	return db.ListEvalTrials(ctx, store.EvalTrialFilter{EvalName: evalName, Limit: limit})
}

// EvalShadowStartEvery is how often the starter looks for pending trials
// besides being woken: a trial queued by another process, or left pending
// by a restart.
const EvalShadowStartEvery = 30 * time.Second

// EvalShadowStartNote is what an eval says of its shadows' start:
// ShadowStartDisabledNote for a shadow eval while ShadowStartEnabled is
// off, "" otherwise.
func EvalShadowStartNote(e *workflowengine.Eval) string {
	if e == nil || e.Mode != workflowengine.EvalModeShadow || ShadowStartEnabled {
		return ""
	}
	return ShadowStartDisabledNote
}
