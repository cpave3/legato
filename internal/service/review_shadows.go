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
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Shadow reviews (LEG-1091, spec LEG-1055 phase 3, decided in LEG-1059 and
// LEG-1062). A live eval of review-loop in mode shadow never re-runs the
// workflow (EvalShadows.RunCreated leaves it alone): each of its
// non-baseline variants rides along with every real review loop as a
// shadow review (an eval_trials row of mode review_shadow, tied to the
// loop's run), which gets one shadow pass for each real pass, at the same
// pins and baseline, under the variant's preset and reviewer. A shadow pass
// never tells the author, never posts, never claims a pull request and
// never touches the real loop: it is written only to review_shadow_passes.
// There is no queue: a pass the sandbox, evals.max_concurrent, the budget or
// a meter does not allow is skipped with its reason, and the variant then
// reviews the next pass in full.

// Why a shadow pass was skipped or failed (store.ReviewShadowPass.Reason),
// besides the shadow trial's (EvalSkipSandboxOff, EvalSkipMaxConcurrent,
// EvalSkipCheckFailed and the budget's).
const (
	// ReviewShadowSkipBusy: the variant's shadow pass of an earlier pass
	// still reviews.
	ReviewShadowSkipBusy = "busy"
	// ReviewShadowSkipPresetChanged: the variant's preset resolves to
	// another digest than the one its shadow review started with.
	ReviewShadowSkipPresetChanged = "preset_changed"
	// ReviewShadowFailedDecide: the shadow pass's start could not be
	// decided.
	ReviewShadowFailedDecide = "decide_failed"
	// ReviewShadowFailedNoReviewer: this Legato has no shadow reviewer to
	// start (ReviewShadowOptions.Reviewer, LEG-1092).
	ReviewShadowFailedNoReviewer = "no_reviewer"
	// ReviewShadowFailedStart: the shadow reviewer could not start.
	ReviewShadowFailedStart = "start_failed"
	// ReviewShadowFailedRecord: what the shadow pass's start decided could
	// not be recorded.
	ReviewShadowFailedRecord = "record_failed"
	// ReviewShadowFailedPanic: deciding the shadow pass panicked (a
	// variant's preset module runs only here).
	ReviewShadowFailedPanic = "panicked"
	// ReviewShadowFailedInterrupted: the process deciding or reviewing the
	// shadow pass ended first; Sweep found it.
	ReviewShadowFailedInterrupted = "interrupted"
	// ReviewShadowFailedReviewerExited: the shadow pass's reviewer ended
	// without submitting; Watch found it (LEG-1092).
	ReviewShadowFailedReviewerExited = "reviewer_exited"
)

// ShadowReviewer starts a shadow pass's reviewer (LEG-1092): in its own
// slot, read-only, at the pass's pins. It returns the reviewer's execution.
// Its submission goes to the shadow pass, never to the real one.
type ShadowReviewer interface {
	StartShadowPass(ctx context.Context, run ShadowPassRun) (executionID string, err error)
}

// ShadowPassRun is a shadow pass whose reviewer is to start.
type ShadowPassRun struct {
	// Pass is its row, as decided: its pins, baseline (0 a full review,
	// after which its reviewer starts fresh), manifest and prompt.
	Pass  store.ReviewShadowPass
	Trial store.EvalTrial
	// TaskID hosts the real loop, and Repo is its repository; Pins are the
	// real pass's pinned pull requests. Card is the task whose slots the
	// loop's reviewers run in, and Dir the real pass's checkout, at its pins.
	TaskID, Repo string
	Card, Dir    string
	Pins         []store.HandoffReviewPR
	Settings     ReviewPassSettings
	Prompt       string
	// Part is the review part it starts, from 1, in Slot, on its own
	// Prompt and Pins (LEG-1100); 0 for a shadow pass of one part, whose
	// reviewer runs in its variant's slot. A part that carries over no
	// baseline part starts Fresh; one that does resumes the conversation
	// that part's reviewer, ResumeExecution, saved.
	Part            int
	Slot            string
	Fresh           bool
	ResumeExecution string
}

// shadowReviewerStopper is a ShadowReviewer that can stop a reviewer it
// started: the parts started before one that could not start.
type shadowReviewerStopper interface {
	StopShadowReviewer(ctx context.Context, card, slot string) error
}

// ReviewShadowOptions are what shadow reviews read, each on every pass.
type ReviewShadowOptions struct {
	// Evals are the loaded evals (EvalService.List).
	Evals func(ctx context.Context) []workflowengine.LoadedEval
	// SandboxOn says Legato's sandbox is on, which a shadow reviewer
	// needs; nil is off.
	SandboxOn func(ctx context.Context) bool
	// MaxConcurrent is evals.max_concurrent, taken as it is: 0 allows no
	// shadow pass. Nil is config.DefaultEvalsMaxConcurrent.
	MaxConcurrent func(ctx context.Context) int
	// PreStart are the checks a shadow pass passes before it starts, in
	// order, after the sandbox and the concurrency: the budget and the
	// meter ceiling (EvalBudgets.ShadowCheck), the availability preflight.
	PreStart []EvalTrialCheck
	// Reviewer starts each shadow pass's reviewer; nil decides each pass,
	// then fails it (ReviewShadowFailedNoReviewer).
	Reviewer ShadowReviewer
	// Run runs a real pass's shadow passes in the background, so the real
	// pass never waits, and a closed loop's scoring; the caller's goroutine
	// when nil.
	Run func(func())
	// Now is the clock the scoring reads (ReviewShadowSettleWait);
	// time.Now when nil.
	Now func() time.Time
	// Bus is told EventEvalScoresChanged, naming the eval, when a shadow
	// review is scored (LEG-1093); nil tells no one.
	Bus *events.Bus
}

// ReviewShadows starts the shadow passes riding along with real review
// passes (ReviewPassShadows).
type ReviewShadows struct {
	db   *store.Store
	opts ReviewShadowOptions
	// mu makes a shadow pass's place and its row one step at a time, so
	// two loops' passes never both take the last place.
	mu sync.Mutex
	// first is when this process wrote its first shadow pass (zero until
	// then): a pass starting since may be its own, which Sweep leaves
	// alone. Guarded by mu.
	first time.Time
}

// NewReviewShadows makes the shadow reviews of a database.
func NewReviewShadows(db *store.Store, opts ReviewShadowOptions) *ReviewShadows {
	return &ReviewShadows{db: db, opts: opts}
}

// PassStarted starts the shadow passes of a real pass that started: one
// for each non-baseline variant of each live shadow eval of review-loop.
// It never fails the real pass, and with ReviewShadowOptions.Run never
// makes it wait.
func (r *ReviewShadows) PassStarted(ctx context.Context, start ReviewShadowStart) {
	ctx = context.WithoutCancel(ctx)
	ride := func() { r.ride(ctx, start) }
	if r.opts.Run != nil {
		r.opts.Run(ride)
		return
	}
	ride()
}

func (r *ReviewShadows) ride(ctx context.Context, start ReviewShadowStart) {
	defer func() {
		// Nothing a shadow does may stop the process the real loop runs in.
		if p := recover(); p != nil {
			log.Printf("evals: shadow passes of pass %d of loop %s panicked: %v", start.Pass, start.LoopID, p)
		}
	}()
	primary, ok := r.primary(ctx, start.LoopID)
	if !ok {
		return
	}
	evals := r.reviewEvals(ctx)
	if len(evals) > 0 {
		// What the author's push changed, for the outcomes (LEG-1093).
		r.recordPush(ctx, start)
	}
	for _, loaded := range evals {
		for _, v := range loaded.Eval.Variants {
			if v.IsBaseline() {
				continue
			}
			if err := r.shadowPass(ctx, loaded, v, primary, start); err != nil {
				log.Printf("evals: shadow pass %d of loop %s for %s/%s: %v", start.Pass, start.LoopID, loaded.Name, v.Name, err)
			}
		}
	}
}

// primary is the run of the real loop: none for a loop no run owns, or one
// an eval's run owns (a trial is never shadowed).
func (r *ReviewShadows) primary(ctx context.Context, loopID string) (store.WorkflowRun, bool) {
	rec, err := r.db.GetReviewLoop(ctx, loopID)
	if err != nil || rec.RunID == "" {
		return store.WorkflowRun{}, false
	}
	if eval, err := IsEvalRun(ctx, r.db, rec.RunID); err != nil || eval {
		return store.WorkflowRun{}, false
	}
	view, err := r.db.GetWorkflowRun(ctx, rec.RunID)
	if err != nil {
		return store.WorkflowRun{}, false
	}
	return view.Run, true
}

// reviewEvals are the valid live shadow evals of review-loop.
func (r *ReviewShadows) reviewEvals(ctx context.Context) []workflowengine.LoadedEval {
	if r.opts.Evals == nil {
		return nil
	}
	var out []workflowengine.LoadedEval
	for _, loaded := range r.opts.Evals(ctx) {
		if reviewShadowEval(loaded) {
			out = append(out, loaded)
		}
	}
	return out
}

// reviewShadowEval says an eval rides along with real review loops.
func reviewShadowEval(loaded workflowengine.LoadedEval) bool {
	e := loaded.Eval
	return loaded.Valid && e != nil && e.Kind == workflowengine.EvalLive && e.Mode == workflowengine.EvalModeShadow && e.ReviewsLoop()
}

// shadowPass starts one variant's shadow pass of a real pass, or records
// it skipped.
func (r *ReviewShadows) shadowPass(ctx context.Context, loaded workflowengine.LoadedEval, v workflowengine.Variant, primary store.WorkflowRun, start ReviewShadowStart) error {
	trial, err := r.trial(ctx, loaded, v, primary, start.LoopID)
	if err != nil {
		return err
	}
	row, started, err := r.admit(ctx, EvalTrialCandidate{Eval: loaded, Primary: primary, Trial: trial}, start)
	if err != nil || !started {
		return err
	}
	return r.prepareSafely(ctx, EvalTrialCandidate{Eval: loaded, Primary: primary, Trial: trial}, row, v, start)
}

// prepareSafely is prepare, with a panic (in a variant's preset module, say)
// failing the shadow pass instead of the process.
func (r *ReviewShadows) prepareSafely(ctx context.Context, candidate EvalTrialCandidate, row store.ReviewShadowPass, v workflowengine.Variant,
	start ReviewShadowStart) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = r.fail(ctx, row, store.ReviewShadowFailed, ReviewShadowFailedPanic, fmt.Errorf("%v", p))
		}
	}()
	return r.prepare(ctx, candidate, row, v, start)
}

// Sweep fails, as interrupted, the shadow passes no process carries on any
// more: those another process left starting (written before this
// ReviewShadows wrote its first, or before the sweep when it has written
// none, so never one of its own goroutines'), and those reviewing
// whose reviewer is gone. Call it in the process that owns shadow passes
// (the review engine's holder) when it takes them over; until then each
// such pass held an evals.max_concurrent place and made its variant's later
// passes busy.
func (r *ReviewShadows) Sweep(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	before := r.first
	if before.IsZero() {
		before = time.Now()
	}
	n, err := r.db.FailInterruptedReviewShadowPasses(ctx, ReviewShadowFailedInterrupted, before)
	if n > 0 {
		log.Printf("evals: %d interrupted shadow passes failed", n)
	}
	return err
}

// Watch fails the shadow passes whose reviewer ended without submitting
// (its execution missing or no longer running), as reviewer_exited, so
// none holds an evals.max_concurrent place or makes its variant's later
// passes busy for good; the variant then reviews its next pass in full. A
// shadow reviewer that submits has its pass captured or failed first. Then
// it scores the shadow reviews of closed loops whose passes settled
// (Score, LEG-1093). Call it on the review engine's tick, where shadow
// passes start.
func (r *ReviewShadows) Watch(ctx context.Context) error {
	// No pass is made before the zero time: only those reviewing are failed.
	n, err := r.db.FailInterruptedReviewShadowPasses(ctx, ReviewShadowFailedReviewerExited, time.Time{})
	if n > 0 {
		log.Printf("evals: %d shadow passes whose reviewer exited failed", n)
	}
	// Then the shadow reviews of closed loops whose passes settled
	// (LEG-1093), a loop's close not told to this process among them.
	return errors.Join(err, r.Score(ctx))
}

// trial is the variant's shadow review of the loop, made on its first pass.
func (r *ReviewShadows) trial(ctx context.Context, loaded workflowengine.LoadedEval, v workflowengine.Variant, primary store.WorkflowRun, loopID string) (store.EvalTrial, error) {
	snapshot, err := json.Marshal(loaded.Eval)
	if err != nil {
		return store.EvalTrial{}, err
	}
	bound, err := json.Marshal(RunVariantFor(loaded.Eval, v))
	if err != nil {
		return store.EvalTrial{}, err
	}
	trial := store.EvalTrial{ID: workflowID("et-"), EvalName: loaded.Name, EvalJSON: string(snapshot), EvalDigest: loaded.Digest,
		Mode: store.EvalTrialReviewShadow, VariantName: v.Name, VariantJSON: string(bound), PrimaryRunID: primary.ID,
		ReviewLoopID: loopID, Status: store.EvalTrialApplied}
	err = r.db.InsertEvalTrial(ctx, trial)
	if errors.Is(err, store.ErrEvalTrialExists) {
		return r.db.ReviewShadowTrialOf(ctx, loaded.Name, loopID, v.Name)
	}
	return trial, err
}

// admit writes the shadow pass's row: starting, holding a place, or
// skipped with its reason. started is false for a skip, and for a pass
// already written (a real pass told twice).
func (r *ReviewShadows) admit(ctx context.Context, candidate EvalTrialCandidate, start ReviewShadowStart) (store.ReviewShadowPass, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	pins, err := json.Marshal(shadowPins(start.Pins))
	if err != nil {
		return store.ReviewShadowPass{}, false, err
	}
	row := store.ReviewShadowPass{ID: workflowID("rsp-"), TrialID: candidate.Trial.ID, LoopID: start.LoopID, Pass: start.Pass,
		VariantName: candidate.Trial.VariantName, State: store.ReviewShadowStarting, BaselinePass: start.Baseline, Pins: string(pins)}
	if reason := r.skip(ctx, candidate, start.Pass); reason != "" {
		row.State, row.Reason = store.ReviewShadowSkipped, reason
	}
	if r.first.IsZero() {
		r.first = time.Now()
	}
	err = r.db.InsertReviewShadowPass(ctx, row)
	if errors.Is(err, store.ErrReviewShadowPassExists) {
		return row, false, nil
	}
	return row, err == nil && row.State == store.ReviewShadowStarting, err
}

// ReviewShadowPin is one pull request a shadow pass reviews, at its real
// pass's pin (store.ReviewShadowPass.Pins).
type ReviewShadowPin struct {
	Number  int    `json:"number"`
	Branch  string `json:"branch,omitempty"`
	Base    string `json:"base,omitempty"`
	HeadSHA string `json:"head_sha"`
	BaseSHA string `json:"base_sha,omitempty"`
}

func shadowPins(layers []store.HandoffReviewPR) []ReviewShadowPin {
	out := make([]ReviewShadowPin, 0, len(layers))
	for _, l := range layers {
		out = append(out, ReviewShadowPin{Number: l.Number, Branch: l.Branch, Base: l.Base, HeadSHA: l.HeadSHA, BaseSHA: l.BaseSHA})
	}
	return out
}

// skip is the reason a shadow pass may not start, "" when it may: the
// variant's earlier pass still reviewing, the sandbox, evals.max_concurrent,
// then the pre-start checks. A check that cannot tell skips it.
func (r *ReviewShadows) skip(ctx context.Context, candidate EvalTrialCandidate, pass int) string {
	if busy, err := r.busy(ctx, candidate.Trial, pass); err != nil {
		return EvalSkipCheckFailed + ": " + err.Error()
	} else if busy != 0 {
		return fmt.Sprintf("%s: pass %d still reviews", ReviewShadowSkipBusy, busy)
	}
	if r.opts.SandboxOn == nil || !r.opts.SandboxOn(ctx) {
		return EvalSkipSandboxOff
	}
	active, err := r.db.ActiveEvalTrials(ctx)
	if err != nil {
		return EvalSkipCheckFailed + ": " + err.Error()
	}
	if active >= r.maxConcurrent(ctx) {
		return EvalSkipMaxConcurrent
	}
	return runTrialChecks(ctx, r.opts.PreStart, candidate)
}

// runTrialChecks runs pre-start checks in order: the first reason to skip,
// "" when all pass. A check that cannot tell skips (EvalSkipCheckFailed).
func runTrialChecks(ctx context.Context, checks []EvalTrialCheck, candidate EvalTrialCandidate) string {
	for _, check := range checks {
		skip, err := check(ctx, candidate)
		if err != nil {
			return EvalSkipCheckFailed + ": " + err.Error()
		}
		if skip != "" {
			return skip
		}
	}
	return ""
}

// busy is the variant's earlier shadow pass that still starts or reviews,
// 0 for none.
func (r *ReviewShadows) busy(ctx context.Context, trial store.EvalTrial, pass int) (int, error) {
	passes, err := r.db.ReviewShadowPassesOfLoop(ctx, trial.ReviewLoopID)
	if err != nil {
		return 0, err
	}
	for _, p := range passes {
		if p.TrialID == trial.ID && p.Pass < pass && holdsPlace(p.State) {
			return p.Pass, nil
		}
	}
	return 0, nil
}

func holdsPlace(state string) bool {
	return state == store.ReviewShadowStarting || state == store.ReviewShadowReviewing
}

func (r *ReviewShadows) maxConcurrent(ctx context.Context) int {
	if r.opts.MaxConcurrent == nil {
		return config.DefaultEvalsMaxConcurrent
	}
	return r.opts.MaxConcurrent(ctx)
}

// prepare decides a started shadow pass under the variant's preset and
// reviewer, admits its parts when it has several (LEG-1100), records it,
// and starts its reviewers.
func (r *ReviewShadows) prepare(ctx context.Context, candidate EvalTrialCandidate, row store.ReviewShadowPass, v workflowengine.Variant, start ReviewShadowStart) error {
	trial := candidate.Trial
	plan, decided, err := r.decide(ctx, trial, row, v, start)
	if err != nil || !decided {
		return err
	}
	row.BaselinePass = plan.baseline
	if err := r.keepPreset(ctx, trial, plan.Preset); err != nil {
		return r.fail(ctx, row, store.ReviewShadowSkipped, ReviewShadowSkipPresetChanged, err)
	}
	if admitted, err := r.admitParts(ctx, candidate, row, plan.ReviewShadowPlan); err != nil || !admitted {
		return err
	}
	if err := r.db.SetReviewShadowPassPlan(ctx, row.ID, row.BaselinePass, plan.SettingsJSON, plan.ManifestJSON, plan.Prompt); err != nil {
		return errors.Join(err, r.fail(ctx, row, store.ReviewShadowFailed, ReviewShadowFailedRecord, err))
	}
	return r.startReviewer(ctx, trial, row, plan.ReviewShadowPlan, start)
}

// decidedShadowPass is a shadow pass's plan, reviewing since baseline.
type decidedShadowPass struct {
	ReviewShadowPlan
	baseline int
}

// decide decides a started shadow pass: since the real pass's baseline,
// or in full when its shadow pass there captured no review, its parts
// carrying over that shadow pass's. decided is false when it failed, its
// row then saying why.
func (r *ReviewShadows) decide(ctx context.Context, trial store.EvalTrial, row store.ReviewShadowPass, v workflowengine.Variant,
	start ReviewShadowStart) (decidedShadowPass, bool, error) {
	full, err := r.reviewsInFull(ctx, trial, start.Baseline)
	if err != nil {
		return decidedShadowPass{}, false, r.fail(ctx, row, store.ReviewShadowFailed, ReviewShadowFailedDecide, err)
	}
	if full {
		row.BaselinePass = 0
	}
	baseline, err := r.baselineParts(ctx, trial, row.BaselinePass)
	if err != nil {
		return decidedShadowPass{}, false, r.fail(ctx, row, store.ReviewShadowFailed, ReviewShadowFailedDecide, err)
	}
	plan, err := start.Decide(ctx, ReviewShadowAsk{Preset: v.ReviewPreset, Reviewer: variantReviewer(v), Baseline: row.BaselinePass,
		Eval: trial.EvalName, Variant: v.Name, baselineParts: baseline})
	if err != nil {
		return decidedShadowPass{}, false, r.fail(ctx, row, store.ReviewShadowFailed, ReviewShadowFailedDecide, err)
	}
	return decidedShadowPass{ReviewShadowPlan: plan, baseline: row.BaselinePass}, true, nil
}

// reviewsInFull says a shadow pass reviews in full rather than since the
// real pass's baseline: the variant's shadow pass of that baseline captured
// no review (it was skipped, failed or still runs).
func (r *ReviewShadows) reviewsInFull(ctx context.Context, trial store.EvalTrial, baseline int) (bool, error) {
	if baseline == 0 {
		return false, nil
	}
	prev, err := r.db.ReviewShadowPassOf(ctx, trial.ID, baseline)
	if errors.Is(err, store.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return prev.State != store.ReviewShadowCaptured, nil
}

// variantReviewer is a variant's reviewer as an override, nil when it
// names none (the real pass's).
func variantReviewer(v workflowengine.Variant) *ReviewPassOverride {
	if v.Agent == "" && v.Tier == "" && v.Model == "" && v.Account == "" {
		return nil
	}
	return &ReviewPassOverride{Agent: v.Agent, Tier: v.Tier, Model: v.Model, Account: v.Account}
}

// keepPreset records the preset the shadow review started with on its
// trial, and refuses a later pass whose preset resolves to another digest:
// a shadow review's preset never changes, as a loop's does not.
func (r *ReviewShadows) keepPreset(ctx context.Context, trial store.EvalTrial, p ResolvedReviewPreset) error {
	current, err := r.db.GetEvalTrial(ctx, trial.ID)
	if err != nil {
		return err
	}
	digest := p.Digest()
	if current.ReviewPresetDigest == "" {
		return r.db.SetEvalTrialReviewPresetOf(ctx, trial.ID, p.Name, digest)
	}
	if current.ReviewPresetDigest != digest {
		return fmt.Errorf("review preset %q is %s now, not %s", p.Name, digest, current.ReviewPresetDigest)
	}
	return nil
}

// startReviewer starts the shadow pass's reviewer.
func (r *ReviewShadows) startReviewer(ctx context.Context, trial store.EvalTrial, row store.ReviewShadowPass, plan ReviewShadowPlan, start ReviewShadowStart) error {
	if r.opts.Reviewer == nil {
		return r.fail(ctx, row, store.ReviewShadowFailed, ReviewShadowFailedNoReviewer, errors.New("this Legato starts no shadow reviewer"))
	}
	decided, err := r.db.GetReviewShadowPass(ctx, row.ID)
	if err != nil {
		return errors.Join(err, r.fail(ctx, row, store.ReviewShadowFailed, ReviewShadowFailedRecord, err))
	}
	if len(plan.Parts) > 0 {
		return r.startParts(ctx, trial, decided, plan, start)
	}
	execution, err := r.opts.Reviewer.StartShadowPass(ctx, ShadowPassRun{Pass: decided, Trial: trial, TaskID: start.TaskID, Repo: start.Repo,
		Card: start.Card, Dir: start.Dir, Pins: start.Pins, Settings: plan.Settings, Prompt: plan.Prompt})
	if err != nil {
		return r.fail(ctx, row, store.ReviewShadowFailed, ReviewShadowFailedStart, err)
	}
	if err := r.db.StartReviewShadowPass(ctx, row.ID, execution); err != nil {
		return errors.Join(err, r.fail(ctx, row, store.ReviewShadowFailed, ReviewShadowFailedRecord, err))
	}
	return nil
}

// fail ends a shadow pass in state with "<code>: <cause>"; it returns
// only the store's error, since the pass's row says why.
func (r *ReviewShadows) fail(ctx context.Context, row store.ReviewShadowPass, state, code string, cause error) error {
	return r.db.SetReviewShadowPassState(ctx, row.ID, state, code+": "+cause.Error())
}
