package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The review loop steps (spec LEG-559 § The five steps; LEG-585): catalog
// steps over the engine's operations on one loop record, which
// github.pr.review.open opens and hands to the run's later steps by its ID.
// Every one is a service waiting step: starting it only checks its inputs
// and writes the step, and the review engine's tick, in the Legato that
// serves the broker, does the GitHub and agent work and ends it (D9). So a
// process without the engine never fails one: it waits for the holder.

// The review loop step types.
// The review loop step types (workflowengine.ReviewOpenStepType and the
// rest; TestEveryWorkflowExecutorHasACatalogEntry holds them to the
// catalog).
const (
	ReviewOpenStepType    = "github.pr.review.open"
	ReviewPassStepType    = "github.pr.review.pass"
	ReviewWaitStepType    = "github.pr.review.wait"
	ReviewConfirmStepType = "github.pr.review.confirm"
	ReviewCloseStepType   = "github.pr.review.close"
	ReviewReadyStepType   = "github.pr.ready"
	ReviewBriefStepType   = "github.pr.review.brief"
)

// Refusal codes of the review loop steps (error_code), beside
// review_loop_active and author_loop_active (review_loop_lifecycle.go) and
// loop_not_found and loop_closed (review_loop_ops.go).
const (
	ReviewRefusalLoopNotOwned            = "loop_not_owned"
	ReviewRefusalPassesOff               = "review_passes_off"
	ReviewRefusalAppMissing              = "reviewer_app_missing"
	ReviewRefusalPRNotOpen               = "pr_not_open"
	ReviewRefusalInvalidSubject          = "invalid_subject"
	ReviewRefusalNoAuthor                = "no_author"
	ReviewRefusalReviewerNotAdvertised   = "reviewer_not_advertised"
	ReviewRefusalSkillNotAdvertised      = "skill_not_advertised"
	ReviewRefusalStewardNeedsAgentAuthor = "steward_needs_agent_author"
	ReviewRefusalHandoffInput            = "handoff_input_refused"
	// ReviewRefusalMaxReentriesRaised: max_reentries above this Legato's
	// review_passes.max_reentries, which a workflow may lower, never raise.
	ReviewRefusalMaxReentriesRaised = "max_reentries_raised"
	// ReviewRefusalInvalidSettings: a max_passes or max_reentries below 0.
	ReviewRefusalInvalidSettings = "invalid_settings"
	// ReviewRefusalNotApprovedAtHeads: github.pr.ready before the loop is
	// approved, or a layer without legato-reviews' APPROVE at its head on
	// GitHub (moved since, withheld from an outsider, or held).
	ReviewRefusalNotApprovedAtHeads = "not_approved_at_heads"
	// ReviewRefusalReadyFailed: a layer GitHub would not mark ready.
	ReviewRefusalReadyFailed = "ready_failed"
	// ReviewRefusalUnknownPreset: the open step's preset, or
	// review_passes.preset when it names none, is no review preset.
	ReviewRefusalUnknownPreset = "unknown_preset"
	// ReviewRefusalInvalidPreset: that review preset cannot be used.
	ReviewRefusalInvalidPreset = "invalid_preset"
	// ReviewRefusalTrialRepo: a trial repository (eval.<run>/<name>) named
	// by a run other than that pure trial's own, or under another name
	// than its fixture's (LEG-1088).
	ReviewRefusalTrialRepo = "trial_repo_refused"
	// ReviewRefusalFixtureUnreadable: a pure trial's review fixture cannot
	// be read (LEG-1088).
	ReviewRefusalFixtureUnreadable = "fixture_unreadable"
)

// ReviewOutcomeEnded is a loop the operator ended while its steward
// watched (End), or one its workflow closed before it was approved, stuck
// or closed by GitHub.
const ReviewOutcomeEnded = "ended"

// reviewRefused is a step refusal with its code.
func reviewRefused(code, format string, args ...any) error {
	return &WorkflowStepError{Code: code, Message: code + ": " + fmt.Sprintf(format, args...)}
}

// reviewStepError gives an error of the engine its code and link as a
// step's failure: another loop's refusal (with that loop's link), or a
// loop by ID refused. Any other error is as it was.
func reviewStepError(err error) error {
	var typed *WorkflowStepError
	if err == nil || errors.As(err, &typed) {
		return err
	}
	var active *ReviewLoopActiveError
	if errors.As(err, &active) {
		return &WorkflowStepError{Code: active.Code(), Link: active.Link, Message: err.Error(), Err: err}
	}
	var author *AuthorLoopActiveError
	if errors.As(err, &author) {
		return &WorkflowStepError{Code: author.Code(), Link: author.Link, Message: err.Error(), Err: err}
	}
	var byID *ReviewLoopError
	if errors.As(err, &byID) {
		return &WorkflowStepError{Code: byID.Code(), Message: err.Error(), Err: err}
	}
	return err
}

// reviewOpenInput is what an open step asks for, as its inputs resolved.
type reviewOpenInput struct {
	Repo   string
	Number int
	// PRs are the pull requests of a list subject, bottom first; nil for
	// a pull request (Number) and its scope.
	PRs          []int
	Scope        string
	AgentAuthor  bool
	Reviewer     string
	Skill        string
	MaxPasses    int
	MaxReentries int
	Ready        bool
	Steward      bool
	// Brief and HumanGate, resolved: brief from the input or this Legato's
	// review_passes.brief, the gate none, ready or merge.
	Brief     bool
	HumanGate string
	// Preset is the review preset the loop freezes; "" for
	// review_passes.preset.
	Preset string
	// ReviewerVariant is an eval variant's reviewer (its agent, tier,
	// model and account), over Reviewer; nil for none (LEG-1086).
	ReviewerVariant *ReviewPassOverride
}

// applyVariant puts an eval's variant on the loop it opens: its review
// preset, and its agent, tier, model and account as the reviewer's
// (LEG-1086). The baseline changes nothing.
func (in *reviewOpenInput) applyVariant(v *RunVariant) {
	if v == nil || v.Variant.IsBaseline() {
		return
	}
	if v.Variant.ReviewPreset != "" {
		in.Preset = v.Variant.ReviewPreset
	}
	if v.Variant.Agent != "" || v.Variant.Tier != "" || v.Variant.Model != "" || v.Variant.Account != "" {
		in.ReviewerVariant = &ReviewPassOverride{Agent: v.Variant.Agent, Tier: v.Variant.Tier, Model: v.Variant.Model, Account: v.Variant.Account}
	}
}

// numbers are the pull requests the subject names before its stack is
// found.
func (in reviewOpenInput) numbers() []int {
	if len(in.PRs) > 0 {
		return in.PRs
	}
	return []int{in.Number}
}

// present says whether a resolved input names something: an input that
// resolved to nothing, an empty text or list, or 0 does not.
func present(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(v) != ""
	case []any:
		return len(v) > 0
	case float64:
		return v != 0
	case int:
		return v != 0
	case int64:
		return v != 0
	}
	return true
}

// inputBool reads a resolved boolean input: a boolean, or its text.
func inputBool(with map[string]any, key string) (bool, error) {
	switch v := with[key].(type) {
	case nil:
		return false, nil
	case bool:
		return v, nil
	case string:
		switch strings.TrimSpace(strings.ToLower(v)) {
		case "", "false":
			return false, nil
		case "true":
			return true, nil
		}
	}
	return false, fmt.Errorf("%s must be true or false, not %v", key, with[key])
}

// reviewPRList reads prs: a list of pull request numbers (or its JSON text).
func reviewPRList(value any) ([]int, error) {
	if text, ok := value.(string); ok {
		var decoded any
		if err := json.Unmarshal([]byte(text), &decoded); err != nil {
			return nil, errors.New("prs must be a list of pull request numbers")
		}
		value = decoded
	}
	list, ok := value.([]any)
	if !ok {
		return nil, errors.New("prs must be a list of pull request numbers")
	}
	seen := map[int]bool{}
	var out []int
	for _, item := range list {
		n, err := workflowInt(item)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("prs must be a list of pull request numbers, not %v", item)
		}
		if seen[n] {
			return nil, fmt.Errorf("prs names #%d twice", n)
		}
		seen[n] = true
		out = append(out, n)
	}
	return out, nil
}

// parseReviewOpen reads an open step's inputs and refuses what a workflow
// may not ask for, with its code: what any process can say of the step
// without GitHub. instanceReentries is this Legato's
// review_passes.max_reentries (0: not known here), briefDefault its
// review_passes.brief.
func parseReviewOpen(with map[string]any, instanceReentries int, briefDefault bool) (reviewOpenInput, error) {
	if _, ok := with["handoff"]; ok {
		return reviewOpenInput{}, reviewRefused(ReviewRefusalHandoffInput, "the handoff binding is set by Legato's handoff service, never by a workflow, a launcher or the API")
	}
	var in reviewOpenInput
	repo, _ := with["repo"].(string)
	in.Repo = strings.TrimSpace(repo)
	if !strings.Contains(in.Repo, "/") {
		return in, reviewRefused(ReviewRefusalInvalidSubject, "a review loop needs repo (owner/name)")
	}
	hasNumber, hasList := present(with["pr_number"]), present(with["prs"])
	switch {
	case hasNumber && hasList:
		return in, reviewRefused(ReviewRefusalInvalidSubject, "give pr_number or prs, not both")
	case !hasNumber && !hasList:
		return in, reviewRefused(ReviewRefusalInvalidSubject, "give pr_number or prs")
	case hasNumber:
		n, err := workflowInt(with["pr_number"])
		if err != nil || n <= 0 {
			return in, reviewRefused(ReviewRefusalInvalidSubject, "pr_number must be a pull request's number, not %v", with["pr_number"])
		}
		in.Number = n
		scope, err := reviewScope(with)
		if err != nil {
			return in, reviewRefused(ReviewRefusalInvalidSubject, "%v", err)
		}
		in.Scope = scope
	default:
		prs, err := reviewPRList(with["prs"])
		if err != nil {
			return in, reviewRefused(ReviewRefusalInvalidSubject, "%v", err)
		}
		if len(prs) > workflowengine.MaxReviewLoopPRs {
			return in, reviewRefused(ReviewRefusalInvalidSubject, "a review loop takes at most %d pull requests, not %d", workflowengine.MaxReviewLoopPRs, len(prs))
		}
		if present(with["scope"]) {
			return in, reviewRefused(ReviewRefusalInvalidSubject, "scope goes with pr_number: prs names every pull request the loop reviews")
		}
		in.PRs, in.Scope = prs, ReviewScopePR
	}
	var err error
	for key, target := range map[string]*bool{"agent_author": &in.AgentAuthor, "ready": &in.Ready, "steward": &in.Steward} {
		if *target, err = inputBool(with, key); err != nil {
			return in, reviewRefused(ReviewRefusalInvalidSettings, "%v", err)
		}
	}
	if in.Steward && !in.AgentAuthor {
		return in, reviewRefused(ReviewRefusalStewardNeedsAgentAuthor, "steward needs agent_author: Legato looks after a pull request only for the agent that wrote it")
	}
	for key, target := range map[string]*int{"max_passes": &in.MaxPasses, "max_reentries": &in.MaxReentries} {
		if !present(with[key]) {
			continue
		}
		n, err := workflowInt(with[key])
		if err != nil || n < 0 {
			return in, reviewRefused(ReviewRefusalInvalidSettings, "%s must be 0 (this Legato's setting) or more, not %v", key, with[key])
		}
		*target = n
	}
	if instanceReentries > 0 && in.MaxReentries > instanceReentries {
		return in, reviewRefused(ReviewRefusalMaxReentriesRaised, "max_reentries %d is more than this Legato's review_passes.max_reentries (%d): a workflow may lower it, never raise it", in.MaxReentries, instanceReentries)
	}
	in.Reviewer, _ = with["reviewer"].(string)
	in.Reviewer = strings.TrimSpace(in.Reviewer)
	in.Skill, _ = with["skill"].(string)
	in.Skill = strings.TrimSpace(in.Skill)
	in.Preset, _ = with["preset"].(string)
	in.Preset = strings.TrimSpace(in.Preset)
	if in.Brief, in.HumanGate, err = parseBriefGate(with, briefDefault); err != nil {
		return in, err
	}
	return in, nil
}

// The human gates of a loop with a brief: none (the brief informs), ready
// (the run waits until the operator works through it), or merge (it is
// shown before the merge wait).
const (
	HumanGateNone  = "none"
	HumanGateReady = "ready"
	HumanGateMerge = "merge"
)

// ReviewRefusalBriefOff: a human_gate other than none on a loop without a
// brief.
const ReviewRefusalBriefOff = "brief_off"

// parseBriefGate reads an open step's brief and human_gate: an empty brief
// is briefDefault (review_passes.brief), an empty human_gate ready with a
// brief and none without. A gate other than none needs a brief.
func parseBriefGate(with map[string]any, briefDefault bool) (bool, string, error) {
	brief := briefDefault
	if present(with["brief"]) {
		var err error
		if brief, err = inputBool(with, "brief"); err != nil {
			return false, "", reviewRefused(ReviewRefusalInvalidSettings, "%v", err)
		}
	}
	gate, _ := with["human_gate"].(string)
	switch gate = strings.TrimSpace(strings.ToLower(gate)); gate {
	case "":
		gate = HumanGateNone
		if brief {
			gate = HumanGateReady
		}
	case HumanGateNone, HumanGateReady, HumanGateMerge:
	default:
		return false, "", reviewRefused(ReviewRefusalInvalidSettings, "human_gate must be none, ready or merge, not %q", gate)
	}
	if !brief && gate != HumanGateNone {
		return false, "", reviewRefused(ReviewRefusalBriefOff, "human_gate %s needs a brief: give brief: true, or turn on review_passes.brief", gate)
	}
	return brief, gate, nil
}

// ReviewLoopSteps are the review loop step executors every workflow service
// registers (Executors). Starting one only checks its inputs and writes the
// step; the review engine's tick, in the Legato that serves the broker,
// moves it on through the run caller (Attach). With no caller attached,
// every step that checks out waits for the holder.
type ReviewLoopSteps struct {
	mu           sync.RWMutex
	caller       *ReviewRunCaller
	enabled      func() bool
	maxReentries func() int
	briefDefault func() bool
}

// NewReviewLoopSteps are the steps with no caller yet.
func NewReviewLoopSteps() *ReviewLoopSteps { return &ReviewLoopSteps{} }

// SetEnabled gives the steps review_passes.enabled as this process reads
// it: an open while it is off is refused (review_passes_off).
func (s *ReviewLoopSteps) SetEnabled(enabled func() bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enabled = enabled
}

// SetMaxReentries gives the steps review_passes.max_reentries, which a
// workflow may lower but never raise.
func (s *ReviewLoopSteps) SetMaxReentries(max func() int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.maxReentries = max
}

// SetBriefDefault gives the steps review_passes.brief: the brief of an open
// step that names none.
func (s *ReviewLoopSteps) SetBriefDefault(brief func() bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.briefDefault = brief
	if s.caller != nil {
		s.caller.briefDefault = brief
	}
}

func (s *ReviewLoopSteps) instanceBrief() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.briefDefault != nil && s.briefDefault()
}

// Attach runs the steps on caller.
func (s *ReviewLoopSteps) Attach(caller *ReviewRunCaller) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.caller = caller
	if caller != nil {
		caller.maxReentries = s.maxReentries
		caller.briefDefault = s.briefDefault
	}
}

func (s *ReviewLoopSteps) current() *ReviewRunCaller {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.caller
}

func (s *ReviewLoopSteps) instanceReentries() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.maxReentries == nil {
		return 0
	}
	return s.maxReentries()
}

// Executors are the step executors, one per step type.
func (s *ReviewLoopSteps) Executors() []WorkflowExecutor {
	return []WorkflowExecutor{reviewOpenExecutor{s}, reviewPassExecutor{reviewObserver{s, ReviewPassStepType}},
		reviewWaitExecutor{reviewObserver{s, ReviewWaitStepType}}, reviewConfirmExecutor{reviewObserver{s, ReviewConfirmStepType}}, reviewCloseExecutor{s},
		reviewReadyExecutor{s}, reviewBriefExecutor{s}}
}

// reviewOpenExecutor is github.pr.review.open.
type reviewOpenExecutor struct{ steps *ReviewLoopSteps }

// ReviewLoopStepsOf is the step set a review loop step's executor belongs
// to, nil for any other executor: the runtime attaches the run caller to
// it.
func ReviewLoopStepsOf(executor WorkflowExecutor) *ReviewLoopSteps {
	if member, ok := executor.(interface{ loopSteps() *ReviewLoopSteps }); ok {
		return member.loopSteps()
	}
	return nil
}

func (e reviewOpenExecutor) loopSteps() *ReviewLoopSteps  { return e.steps }
func (e reviewCloseExecutor) loopSteps() *ReviewLoopSteps { return e.steps }
func (e reviewObserver) loopSteps() *ReviewLoopSteps      { return e.steps }
func (e reviewReadyExecutor) loopSteps() *ReviewLoopSteps { return e.steps }
func (e reviewBriefExecutor) loopSteps() *ReviewLoopSteps { return e.steps }

func (e reviewOpenExecutor) Type() string { return ReviewOpenStepType }

// Start checks the open's inputs and the pull requests no loop holds, and
// waits: the holder's tick opens the loop (OpenWaiting) and completes the
// step with its outputs.
func (e reviewOpenExecutor) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	e.steps.mu.RLock()
	enabled := e.steps.enabled
	e.steps.mu.RUnlock()
	if db := e.steps.store(); db != nil {
		// A handoff's run: the handoff service opened the loop with its
		// binding, which the step adopts (openStep).
		if rec, err := db.ReviewLoopForStep(ctx, step.RunID, step.StepID); err == nil && handoffBound(rec) {
			if err := checkHandoffOpen(step); err != nil {
				return WorkflowExecutionResult{}, err
			}
			return WorkflowExecutionResult{Status: WorkflowStepWaiting}, nil
		}
	}
	in, err := parseReviewOpen(step.With, e.steps.instanceReentries(), e.steps.instanceBrief())
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	if enabled != nil && !enabled() {
		return WorkflowExecutionResult{}, reviewRefused(ReviewRefusalPassesOff, "review passes are off on this Legato: turn on review_passes, with a reviewer App credential, to run a review loop")
	}
	if caller := e.steps.current(); caller != nil {
		for _, n := range in.numbers() {
			if active := caller.engine.activeLoopOn(ctx, in.Repo, n, step.TaskID); active != nil {
				return WorkflowExecutionResult{}, reviewStepError(active)
			}
		}
	}
	return WorkflowExecutionResult{Status: WorkflowStepWaiting}, nil
}

// checkHandoffOpen refuses what a handoff's open step may not take: a
// steward (a handoff's loop ends at approval) or a handoff input of its own.
func checkHandoffOpen(step ResolvedWorkflowStep) error {
	if _, ok := step.With["handoff"]; ok {
		return reviewRefused(ReviewRefusalHandoffInput, "the handoff binding is set by Legato's handoff service, never by a workflow, a launcher or the API")
	}
	if steward, err := inputBool(step.With, "steward"); err != nil || steward {
		return reviewRefused(ReviewRefusalHandoffInput, "a handed-off task's review loop ends at approval: its handoff binding takes no steward")
	}
	return nil
}

// Cancel leaves nothing to undo: a loop the step opened belongs to its run,
// whose end closes it.
func (e reviewOpenExecutor) Cancel(context.Context, store.WorkflowStepAttempt) error { return nil }

// Details says the step waits for the review engine.
func (e reviewOpenExecutor) Details(_ context.Context, attempt store.WorkflowStepAttempt) any {
	if attempt.Status != WorkflowStepWaiting {
		return nil
	}
	return ReviewRunDetails{Phase: ReviewPhaseOpening, Summary: reviewOpeningSummary, Reviews: []ReviewRunReview{}}
}

// reviewCloseExecutor is github.pr.review.close.
type reviewCloseExecutor struct{ steps *ReviewLoopSteps }

func (e reviewCloseExecutor) Type() string { return ReviewCloseStepType }

// Start checks the step's loop is its run's, and waits: the holder's tick
// closes it and completes the step with its outputs (SettleSteps).
// Closing a closed loop changes nothing.
func (e reviewCloseExecutor) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	db := e.steps.store()
	if db == nil {
		return WorkflowExecutionResult{Status: WorkflowStepWaiting}, nil
	}
	if _, err := ownedStepLoop(ctx, db, step, true); err != nil {
		return WorkflowExecutionResult{}, err
	}
	return WorkflowExecutionResult{Status: WorkflowStepWaiting}, nil
}

func (e reviewCloseExecutor) Cancel(context.Context, store.WorkflowStepAttempt) error { return nil }

// store is the store the steps read, from the attached caller; nil without
// one.
func (s *ReviewLoopSteps) store() *store.Store {
	if caller := s.current(); caller != nil {
		return caller.engine.db
	}
	return nil
}

// ownedStepLoop is the loop a step's loop input names, refused with its
// code when there is none (loop_not_found), another run owns it
// (loop_not_owned), or it is closed (loop_closed) and closed is false.
func ownedStepLoop(ctx context.Context, db *store.Store, step ResolvedWorkflowStep, closed bool) (*store.ReviewLoop, error) {
	id, _ := step.With["loop"].(string)
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, reviewRefused(ReviewRefusalLoopNotFound, "the step needs loop: ${{ steps.<open step>.outputs.loop_id }}")
	}
	rec, err := db.GetReviewLoop(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, reviewRefused(ReviewRefusalLoopNotFound, "there is no review loop %s", id)
	}
	if err != nil {
		return nil, err
	}
	if rec.OwnerKind != store.ReviewLoopOwnerRun || rec.RunID != step.RunID {
		name, _ := reviewLoopName(rec)
		return nil, reviewRefused(ReviewRefusalLoopNotOwned, "review loop %s belongs to %s, not to this run: a step acts only on its own run's loop", id, name)
	}
	if !closed && rec.State != store.ReviewLoopOpenState {
		return nil, reviewRefused(ReviewRefusalLoopClosed, "review loop %s is closed", id)
	}
	return rec, nil
}

// stepOwned says the loop a run task hosts was opened by an open step and
// belongs to its run (not to a waiting inline step).
func (c *ReviewRunCaller) stepOwned(ctx context.Context, taskID string) bool {
	l, err := c.engine.db.CurrentReviewLoop(ctx, taskID)
	return err == nil && l != nil && l.OwnerKind == store.ReviewLoopOwnerRun && c.engine.db.ReviewLoopOpenedByStep(ctx, l.AttemptID)
}

// runRunning says a run still runs, so its loop moves on; a failed run
// keeps its loop for Retry and moves nothing (D1).
func (c *ReviewRunCaller) runRunning(ctx context.Context, runID string) bool {
	view, err := c.engine.db.GetWorkflowRun(ctx, runID)
	if err != nil {
		return false
	}
	return view.Run.Status == "running" || view.Run.Status == "waiting"
}

// stepLoops are the open loops open steps handed to runs that still run,
// which the engine moves on as it moves an inline step's.
func (c *ReviewRunCaller) stepLoops(ctx context.Context) []ReviewLoop {
	open, err := c.engine.db.ListOpenReviewLoops(ctx)
	if err != nil {
		return nil
	}
	var out []ReviewLoop
	for _, rec := range open {
		// A handoff's loop is moved on by the handoff caller.
		if rec.OwnerKind != store.ReviewLoopOwnerRun || handoffBound(&rec) || !c.engine.db.ReviewLoopOpenedByStep(ctx, rec.AttemptID) || !c.runRunning(ctx, rec.RunID) {
			continue
		}
		if l, ok := c.Loop(ctx, rec.HostTask); ok {
			out = append(out, l)
		}
	}
	return out
}

// openSteps opens the open steps that wait with no loop yet, and completes
// each with its loop's outputs; a step it cannot open fails with its code.
// Only the engine's tick calls it, with c.opening held.
func (c *ReviewRunCaller) openSteps(ctx context.Context) {
	attempts, err := c.workflows.WaitingAttempts(ctx, ReviewOpenStepType)
	if err != nil {
		log.Printf("review passes: the open steps waiting: %v", err)
		return
	}
	for _, attempt := range attempts {
		step, err := c.waitingStep(ctx, attempt)
		var rec *store.ReviewLoop
		var warnings []string
		if err == nil {
			rec, warnings, err = c.openStep(ctx, step)
		}
		if err != nil {
			c.failWaitingLogged(ctx, attempt, reviewStepError(err))
			continue
		}
		c.engine.draftLayers(ctx, rec, nil, draftWhyOpened)
		outputs, err := c.openOutputs(ctx, rec, warnings)
		if err != nil {
			log.Printf("review passes: the outputs of %s's open: %v", attempt.RunID, err)
			continue
		}
		c.completeWaitingLogged(ctx, attempt, outputs, "open")
	}
}

// failWaitingLogged fails a waiting review step with failure. A step that
// another tick or process ended first (a state conflict) is left as it is;
// any other refusal is logged, and the next tick tries again.
func (c *ReviewRunCaller) failWaitingLogged(ctx context.Context, attempt store.WorkflowStepAttempt, failure error) {
	if _, err := c.workflows.FailWaitingError(ctx, attempt.RunID, attempt.Path, attempt.ID, failure); err != nil && !errors.Is(err, store.ErrWorkflowStateConflict) {
		log.Printf("review passes: failing %s: %v", attempt.RunID, err)
	}
}

// completeWaitingLogged completes a waiting review step (what names it in
// the log) with outputs, as failWaitingLogged fails one.
func (c *ReviewRunCaller) completeWaitingLogged(ctx context.Context, attempt store.WorkflowStepAttempt, outputs map[string]any, what string) {
	if _, err := c.workflows.CompleteWaiting(ctx, attempt.RunID, attempt.Path, attempt.ID, outputs); err != nil && !errors.Is(err, store.ErrWorkflowStateConflict) {
		log.Printf("review passes: completing %s's %s: %v", attempt.RunID, what, err)
	}
}

// openStep opens an open step's loop: the one it opened already (a holder
// that stopped before completing it), else a new one (open).
func (c *ReviewRunCaller) openStep(ctx context.Context, step ResolvedWorkflowStep) (*store.ReviewLoop, []string, error) {
	if rec, err := c.engine.db.ReviewLoopForStep(ctx, step.RunID, step.StepID); err != nil {
		return nil, nil, err
	} else if handoffBound(rec) {
		return c.adoptHandoffLoop(ctx, step, rec)
	} else if rec != nil {
		return rec, nil, nil
	}
	reentries := 0
	if c.maxReentries != nil {
		reentries = c.maxReentries()
	}
	in, err := parseReviewOpen(step.With, reentries, c.briefDefault != nil && c.briefDefault())
	if err != nil {
		return nil, nil, err
	}
	if in.MaxReentries == 0 {
		in.MaxReentries = reentries
	}
	warnings, err := c.open(ctx, step, in)
	if err != nil {
		return nil, nil, err
	}
	rec, err := c.engine.db.ReviewLoopForStep(ctx, step.RunID, step.StepID)
	if err == nil && rec == nil {
		err = fmt.Errorf("run %s's step %s opened no review loop", step.RunID, step.StepID)
	}
	return rec, warnings, err
}

// adoptHandoffLoop makes the loop a handoff's binding opened its open step's
// (spec LEG-559 github.pr.review.open, the handoff binding): the step's
// attempt owns it from now, as an open step's loop. It refuses a steward.
func (c *ReviewRunCaller) adoptHandoffLoop(ctx context.Context, step ResolvedWorkflowStep, rec *store.ReviewLoop) (*store.ReviewLoop, []string, error) {
	if err := checkHandoffOpen(step); err != nil {
		return nil, nil, err
	}
	if rec.AttemptID == step.AttemptID || rec.State != store.ReviewLoopOpenState {
		return rec, nil, nil
	}
	adopted, err := c.engine.db.UpdateReviewLoop(ctx, rec.ID, rec.Rev, func(t *store.ReviewLoopTx) error {
		t.Loop.AttemptID = step.AttemptID
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return adopted, nil, nil
}

// noStewardDraftWarning is the open step's warning for an agent's loop
// that marks ready with no steward.
const noStewardDraftWarning = "ready with no steward: after approval nothing turns these pull requests back into drafts on a push, so a later push leaves them ready for review unreviewed"

// openOutputs are an open step's outputs: the loop's ID, its linked task
// and its pull requests.
func (c *ReviewRunCaller) openOutputs(ctx context.Context, rec *store.ReviewLoop, warnings []string) (map[string]any, error) {
	layers, err := c.engine.db.ListReviewLoopPRs(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	prs := []map[string]any{}
	for _, layer := range layers {
		prs = append(prs, map[string]any{"number": layer.Number, "url": layer.URL, "branch": layer.Branch, "base": layer.Base, "author_task": layer.AuthorTask})
	}
	if warnings == nil {
		warnings = []string{}
	}
	if rec.AgentAuthor && rec.Ready && !rec.Steward {
		// Draft until approved (LEG-712) holds only while the loop is open:
		// with no steward, nothing turns a pull request back into a draft
		// on a push after approval.
		warnings = append(warnings, noStewardDraftWarning)
	}
	return map[string]any{"loop_id": rec.ID, "linked_task": rec.LinkedTask, "prs": prs, "warnings": warnings,
		"brief": rec.Brief, "human_gate": humanGate(rec)}, nil
}

// reviewSettler is a caller whose waiting steps the engine's tick settles
// once its loops have moved on, outside the engine's lock.
type reviewSettler interface {
	SettleSteps(ctx context.Context)
}

// settleSteps settles every caller's waiting steps.
func (s *ReviewPassService) settleSteps(ctx context.Context) {
	s.mu.Lock()
	callers := append([]ReviewCaller(nil), s.callers...)
	s.mu.Unlock()
	for _, caller := range callers {
		if settler, ok := caller.(reviewSettler); ok {
			settler.SettleSteps(ctx)
		}
	}
}

// SettleSteps ends the review loop steps whose loop has got where they
// wait for: a close step closes its loop and completes with the contract's
// outputs. Only the engine's tick calls it, outside the engine's lock.
func (c *ReviewRunCaller) SettleSteps(ctx context.Context) {
	if c.workflows == nil {
		return
	}
	for _, kind := range []string{ReviewPassStepType, ReviewWaitStepType, ReviewConfirmStepType} {
		c.settleObservers(ctx, kind)
	}
	c.settleReady(ctx)
	c.settleBriefs(ctx)
	attempts, err := c.workflows.WaitingAttempts(ctx, ReviewCloseStepType)
	if err != nil {
		log.Printf("review passes: the close steps waiting: %v", err)
		return
	}
	for _, attempt := range attempts {
		step, err := c.waitingStep(ctx, attempt)
		if err != nil {
			continue
		}
		rec, err := ownedStepLoop(ctx, c.engine.db, step, true)
		if err != nil {
			c.failWaitingLogged(ctx, attempt, err)
			continue
		}
		outputs, err := c.closeStepLoop(ctx, rec)
		if err != nil {
			log.Printf("review passes: closing loop %s of %s, trying again: %v", rec.ID, rec.RunID, err)
			continue
		}
		c.completeWaitingLogged(ctx, attempt, outputs, "close")
	}
}

// stepOutcome is the outcome a run's open loop closes with: approved once
// confirmed at GitHub's heads, stuck while it waits for the operator, else
// ended (its workflow closed it on the way).
func (c *ReviewRunCaller) stepOutcome(ctx context.Context, rec *store.ReviewLoop) string {
	loop, err := c.engine.db.GetHandoffReview(ctx, rec.HostTask)
	if err != nil || loop == nil || loop.LoopID != rec.ID {
		return ReviewOutcomeEnded
	}
	switch {
	case confirmed(loop):
		return ReviewOutcomeApproved
	case loop.Phase == ReviewPhaseStuck:
		return ReviewOutcomeStuck
	case loop.Phase == ReviewPhaseSkipped && handoffBound(rec):
		// A handoff with no pull request left to review: done as without
		// review passes.
		return ReviewOutcomeClosed
	}
	return ReviewOutcomeEnded
}

// closeStepLoop closes a run's loop with its outcome (Close; a closed one
// keeps its own) and gives the close step's outputs.
func (c *ReviewRunCaller) closeStepLoop(ctx context.Context, rec *store.ReviewLoop) (map[string]any, error) {
	if rec.State == store.ReviewLoopOpenState {
		outcome := c.stepOutcome(ctx, rec)
		var err error
		if handoffBound(rec) && outcome == ReviewOutcomeClosed {
			// The handoff's Done reads the phase (skipped): keep it.
			_, err = c.engine.closeKeepingPhase(ctx, rec.ID, outcome)
		} else {
			_, err = c.engine.Close(ctx, rec.ID, outcome)
		}
		if err != nil {
			return nil, err
		}
		fresh, err := c.engine.db.GetReviewLoop(ctx, rec.ID)
		if err != nil {
			return nil, err
		}
		rec = fresh
	}
	return c.closeOutputs(ctx, rec)
}

// closeOutputs are a closed loop's outputs (spec LEG-559
// github.pr.review.close): its outcome and passes, the clean pass and when
// GitHub confirmed it, the findings counted, each pull request's state and
// review, and the summary file of every pass.
func (c *ReviewRunCaller) closeOutputs(ctx context.Context, rec *store.ReviewLoop) (map[string]any, error) {
	findings, err := c.engine.db.ListReviewLoopFindings(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	n := countFindings(findings)
	counts := map[string]int{"total": n.Total, "blocking": n.Blocking, "nits": n.Nits, "open": n.Open}
	layers, err := c.engine.db.ListReviewLoopPRs(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	approved := rec.Outcome == ReviewOutcomeApproved
	events := map[int]string{}
	if approved && rec.CleanPass > 0 {
		events = c.engine.cleanPassEvents(ctx, rec)
	}
	withheld := false
	prs := []map[string]any{}
	for _, layer := range layers {
		state, draft := layer.State, layer.Draft
		if gh := c.github(ctx, rec.Repo); gh != nil {
			if pr, read, err := gh.PullRequest(ctx, rec.Repo, layer.Number); err == nil {
				state, draft = read, pr.Draft
			}
		}
		head := layer.CleanHead
		if head == "" {
			head = layer.PinnedHead
		}
		// An approval a later pass kept (the layer did not change) stands.
		layerApproved := approved && (events[layer.Number] == ReviewApprove || events[layer.Number] == ReviewKept)
		if approved && approvalWithheldOn(rec, events[layer.Number]) {
			withheld = true
		}
		prs = append(prs, map[string]any{"number": layer.Number, "url": layer.URL, "state": state, "draft": draft,
			"author_task": layer.AuthorTask, "approved": layerApproved, "head_sha": head, "review_url": layer.ReviewURL})
	}
	path, err := c.writeSummary(ctx, rec, counts)
	if err != nil {
		return nil, err
	}
	briefID := ""
	if brief, err := c.engine.db.LatestReviewBrief(ctx, rec.ID); err == nil {
		briefID = brief.ID
	}
	return map[string]any{"outcome": rec.Outcome, "passes": c.postedPasses(ctx, rec.ID), "clean_pass": rec.CleanPass, "confirmed_at": rec.ConfirmedAt,
		"findings": counts, "prs": prs, "approval_withheld": withheld, "summary_path": path, "linked_task": rec.LinkedTask, "loop_id": rec.ID,
		"brief_id": briefID}, nil
}

// postedPasses counts a loop's passes posted to GitHub: one discarded at
// the close (or re-pinned when a head moved) is not counted; none when
// they cannot be read.
func (c *ReviewRunCaller) postedPasses(ctx context.Context, loopID string) int {
	posted := 0
	if passes, err := c.engine.db.ListReviewLoopPasses(ctx, loopID); err == nil {
		for _, p := range passes {
			if p.State == store.ReviewLoopPassPosted {
				posted++
			}
		}
	}
	return posted
}

// writeSummary writes a loop's summary file: every pass with its verdict
// and reviews, and the findings. "" without a summary folder.
func (c *ReviewRunCaller) writeSummary(ctx context.Context, rec *store.ReviewLoop, counts map[string]int) (string, error) {
	if c.opts.SummaryDir == "" {
		return "", nil
	}
	var numbers []int
	if layers, err := c.engine.db.ListReviewLoopPRs(ctx, rec.ID); err == nil {
		for _, l := range layers {
			numbers = append(numbers, l.Number)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Review loop %s on %s: %s after %d %s.\n", rec.ID, reviewStackName(rec.Repo, numbers), rec.Outcome, rec.Pass, plural(rec.Pass, "pass", "passes"))
	passes, _ := c.engine.db.ListReviewLoopPasses(ctx, rec.ID)
	for _, p := range passes {
		fmt.Fprintf(&b, "\n## Pass %d: %s", p.Pass, p.State)
		if p.Verdict != "" {
			fmt.Fprintf(&b, ", %s", p.Verdict)
		}
		b.WriteString("\n")
		if pins, err := c.engine.db.ListHandoffReviewPRs(ctx, rec.HostTask, p.Pass); err == nil {
			for _, pin := range pins {
				if pin.ReviewURL != "" {
					fmt.Fprintf(&b, "\n- #%d at %s: %s %s", pin.Number, short(pin.HeadSHA), pin.Event, pin.ReviewURL)
				}
			}
		}
	}
	fmt.Fprintf(&b, "\n\n%d %s: %d blocking (%d still open), %d %s.\n", counts["total"], plural(counts["total"], "finding", "findings"),
		counts["blocking"], counts["open"], counts["nits"], plural(counts["nits"], "nit", "nits"))
	dir := filepath.Join(c.opts.SummaryDir, rec.RunID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "review-loop-"+rec.ID+".md")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// reviewObserver is github.pr.review.pass, .wait (mode author) or .confirm:
// a step that waits until its loop gets where it says, which the holder's
// tick moves the loop to (Tick: a pass pinned, reviewed and posted; the
// author's round; Confirm at GitHub's heads). Its outputs come from the
// record (SettleSteps), so it is tied to no session: a Retry, a restart or
// another process finds the same loop where it stands.
type reviewObserver struct {
	steps *ReviewLoopSteps
	kind  string
}

// The observer steps, each its own type so its Type names it.
type (
	reviewPassExecutor    struct{ reviewObserver }
	reviewWaitExecutor    struct{ reviewObserver }
	reviewConfirmExecutor struct{ reviewObserver }
)

func (reviewPassExecutor) Type() string    { return ReviewPassStepType }
func (reviewWaitExecutor) Type() string    { return ReviewWaitStepType }
func (reviewConfirmExecutor) Type() string { return ReviewConfirmStepType }

// Start checks the step's loop is its run's and open, and the wait's mode,
// and waits. A watch (the steward) needs a loop opened with steward, and
// may start on one that closed: it says how it ended.
func (e reviewObserver) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	watch, gate := false, false
	if e.kind == ReviewWaitStepType {
		switch mode := waitMode(step); mode {
		case ReviewWaitModeAuthor:
		case ReviewWaitModeWatch:
			watch = true
		case ReviewWaitModeBrief:
			gate = true
		default:
			return WorkflowExecutionResult{}, reviewRefused(ReviewRefusalInvalidSettings, "a wait takes mode author, watch or brief, not %q", mode)
		}
	}
	if gate {
		// The human gate waits on the loop's brief, closed loops too.
		if db := e.steps.store(); db != nil {
			if _, err := ownedStepLoop(ctx, db, step, true); err != nil {
				return WorkflowExecutionResult{}, err
			}
		}
		return WorkflowExecutionResult{Status: WorkflowStepWaiting}, nil
	}
	if db := e.steps.store(); db != nil {
		rec, err := ownedStepLoop(ctx, db, step, watch)
		if err != nil {
			return WorkflowExecutionResult{}, err
		}
		if watch && !rec.Steward {
			return WorkflowExecutionResult{}, reviewRefused(ReviewRefusalInvalidSettings, "review loop %s was not opened with steward: true, so nothing watches it after approval", rec.ID)
		}
	}
	return WorkflowExecutionResult{Status: WorkflowStepWaiting}, nil
}

// waitMode is a wait step's mode, author when it names none.
func waitMode(step ResolvedWorkflowStep) string {
	mode, _ := step.With["mode"].(string)
	if mode = strings.TrimSpace(mode); mode == "" {
		return ReviewWaitModeAuthor
	}
	return mode
}

// Cancel leaves the loop to its run, whose end closes it.
func (e reviewObserver) Cancel(context.Context, store.WorkflowStepAttempt) error { return nil }

// Details is where the step's loop stands, as the run page shows it.
func (e reviewObserver) Details(ctx context.Context, attempt store.WorkflowStepAttempt) any {
	if caller := e.steps.current(); caller != nil {
		if e.kind == ReviewWaitStepType {
			if step, err := caller.waitingStep(ctx, attempt); err == nil && waitMode(step) == ReviewWaitModeBrief {
				if details, ok := caller.briefGate(ctx, step); ok {
					return details
				}
				return nil
			}
		}
		return caller.loopDetails(ctx, caller.stepHost(ctx, attempt))
	}
	return nil
}

// stepHost is the task that hosts a step's loop: the run's own task, or a
// handoff's card (a handoff's run).
func (c *ReviewRunCaller) stepHost(ctx context.Context, attempt store.WorkflowStepAttempt) string {
	if rec, err := c.engine.db.ReviewLoopForStep(ctx, attempt.RunID, ReviewLoopOpenStepID); err == nil && handoffBound(rec) {
		return rec.HostTask
	}
	return attempt.TaskID
}

// Need is why the step's loop needs the operator (review_steward_attention.go),
// or for the human gate, what its brief asks of them.
func (e reviewObserver) Need(ctx context.Context, attempt store.WorkflowStepAttempt) WorkflowStepNeed {
	caller := e.steps.current()
	if caller == nil {
		return WorkflowStepNeed{}
	}
	if e.kind == ReviewWaitStepType {
		if step, err := caller.waitingStep(ctx, attempt); err == nil && waitMode(step) == ReviewWaitModeBrief {
			return caller.briefNeed(ctx, step)
		}
	}
	return caller.need(ctx, caller.stepHost(ctx, attempt))
}

// Notices are the steward's idle-end notices, raised once, by the wait
// step's executor.
func (e reviewWaitExecutor) Notices(ctx context.Context) []WorkflowNotice {
	caller := e.steps.current()
	if caller == nil {
		return nil
	}
	return caller.stewardNotices(ctx)
}

// Act takes the operator's action on the step's loop by its ID: Another
// pass, Message the author, or End (outcome stuck).
func (e reviewObserver) Act(ctx context.Context, attempt store.WorkflowStepAttempt, action, text string) error {
	caller := e.steps.current()
	if caller == nil {
		return errors.New("review passes are off on this Legato")
	}
	step, err := caller.waitingStep(ctx, attempt)
	if err != nil {
		return err
	}
	rec, err := ownedStepLoop(ctx, caller.engine.db, step, false)
	if err != nil {
		return err
	}
	return caller.engine.ActOnLoop(ctx, rec.ID, action, text)
}

// The modes of github.pr.review.wait: the author's round, or the steward's
// watch after approval (review_steward.go).
const (
	ReviewWaitModeAuthor = workflowengine.ReviewWaitModeAuthor
	ReviewWaitModeWatch  = workflowengine.ReviewWaitModeWatch
	ReviewWaitModeBrief  = workflowengine.ReviewWaitModeBrief
)

// settleObservers ends the waiting steps of one observer kind whose loop
// got where they wait for; a loop no longer the run's fails its step.
func (c *ReviewRunCaller) settleObservers(ctx context.Context, kind string) {
	attempts, err := c.workflows.WaitingAttempts(ctx, kind)
	if err != nil {
		log.Printf("review passes: the %s steps waiting: %v", kind, err)
		return
	}
	for _, attempt := range attempts {
		step, err := c.waitingStep(ctx, attempt)
		if err != nil {
			continue
		}
		rec, err := ownedStepLoop(ctx, c.engine.db, step, true)
		var outputs map[string]any
		if err == nil {
			outputs, err = c.observe(ctx, kind, step, rec)
		}
		if err != nil {
			c.failWaitingLogged(ctx, attempt, reviewStepError(err))
			continue
		}
		if outputs == nil {
			continue // not there yet
		}
		c.completeWaitingLogged(ctx, attempt, outputs, kind)
	}
}

// observe is an observer step's outputs once its loop got where it waits
// for, nil while it has not.
func (c *ReviewRunCaller) observe(ctx context.Context, kind string, step ResolvedWorkflowStep, rec *store.ReviewLoop) (map[string]any, error) {
	if ended, err := c.endStuckTrial(ctx, rec); err != nil {
		return nil, err
	} else if ended != nil {
		rec = ended
	}
	switch kind {
	case ReviewPassStepType:
		return c.observePass(ctx, step, rec)
	case ReviewWaitStepType:
		switch waitMode(step) {
		case ReviewWaitModeWatch:
			return c.observeWatch(ctx, step, rec)
		case ReviewWaitModeBrief:
			return c.observeBrief(ctx, step, rec)
		}
		return c.observeWait(ctx, rec)
	case ReviewConfirmStepType:
		return c.observeConfirm(ctx, step, rec)
	}
	return nil, nil
}

// endedState is what a loop closed under a waiting step says to it: stuck
// (the operator ended it while stuck), closed (its pull requests closed),
// ended (the operator ended its steward, during a re-entry's review too),
// merged (a steward's, every pull request merged while a re-entry's step
// waited), or, for a loop approved and closed, approved. A loop cancelled
// with its run says nothing: the run is ending.
func endedState(rec *store.ReviewLoop) string {
	switch rec.Outcome {
	case ReviewOutcomeStuck, ReviewOutcomeClosed, ReviewOutcomeApproved, ReviewOutcomeEnded, ReviewOutcomeMerged:
		return rec.Outcome
	}
	return ""
}

// consumedPass is the newest pass an earlier github.pr.review.pass step of
// the run already reported: a pass step reports only a later one, so a
// clean pass that checks sent back to its author is never read twice.
func (c *ReviewRunCaller) consumedPass(ctx context.Context, runID, loopID string) int {
	view, err := c.engine.db.GetWorkflowRun(ctx, runID)
	if err != nil {
		return 0
	}
	newest := 0
	for _, step := range view.Steps {
		if step.ExecutorType != ReviewPassStepType || step.Status != "succeeded" || step.OutputsJSON == "" {
			continue
		}
		var out struct {
			Pass int    `json:"pass"`
			Loop string `json:"loop_id"`
		}
		if json.Unmarshal([]byte(step.OutputsJSON), &out) == nil && out.Loop == loopID && out.Pass > newest {
			newest = out.Pass
		}
	}
	return newest
}

// observePass completes a pass step once a pass later than the run's last
// is posted (verdict clean or changes, state posted), or the loop ended
// (state stuck or closed). While the loop is stuck the step waits, with
// Another pass, Message the author and End.
func (c *ReviewRunCaller) observePass(ctx context.Context, step ResolvedWorkflowStep, rec *store.ReviewLoop) (map[string]any, error) {
	consumed := c.consumedPass(ctx, step.RunID, rec.ID)
	out := func(state, verdict string, pass int) map[string]any {
		return map[string]any{"state": state, "verdict": verdict, "pass": pass, "loop_id": rec.ID}
	}
	if rec.State != store.ReviewLoopOpenState {
		if state := endedState(rec); state != "" {
			return out(state, "", rec.Pass), nil
		}
		return nil, nil
	}
	result, err := c.engine.Pass(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	switch result.State {
	case ReviewPassStatePosted:
		if result.Pass <= consumed {
			return nil, nil // the run read this one already: the next one
		}
		return out(ReviewPassStatePosted, result.Verdict, result.Pass), nil
	case ReviewPassStateNone:
		return out(ReviewOutcomeClosed, "", result.Pass), nil
	}
	return nil, nil // pending, or stuck for the operator
}

// observeWait completes a wait (mode author) once the author is done (state
// ready), the pull requests closed (closed), or the operator ended the loop
// while stuck (stuck). It waits while the author works, and while the loop
// is stuck.
func (c *ReviewRunCaller) observeWait(ctx context.Context, rec *store.ReviewLoop) (map[string]any, error) {
	out := func(state string) map[string]any { return map[string]any{"state": state, "loop_id": rec.ID} }
	if rec.State != store.ReviewLoopOpenState {
		if state := endedState(rec); state != "" {
			if state == ReviewOutcomeApproved {
				state = ReviewWaitReady
			}
			return out(state), nil
		}
		return nil, nil
	}
	result, err := c.engine.Wait(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	switch result.State {
	case ReviewWaitReady, ReviewWaitClosed:
		return out(result.State), nil
	}
	return nil, nil
}

// observeWatch completes a watch (mode watch, the steward) with what woke
// it: pushed or disputed once the loop went back to review (a pass is to
// start), closed when a pull request closed unmerged, and merged, idle or
// ended as the loop closed so. It begins the steward's watch on a loop the
// review approved, and waits while the loop is approved and watched (held
// too), waits for its author, or is stuck.
func (c *ReviewRunCaller) observeWatch(ctx context.Context, step ResolvedWorkflowStep, rec *store.ReviewLoop) (map[string]any, error) {
	out := func(woke string) map[string]any { return map[string]any{"woke": woke, "loop_id": rec.ID} }
	if rec.State != store.ReviewLoopOpenState {
		switch rec.Outcome {
		case ReviewOutcomeClosed, StewardWokeMerged, StewardWokeIdle, StewardWokeEnded:
			return out(rec.Outcome), nil
		case ReviewOutcomeStuck, ReviewOutcomeApproved:
			return out(StewardWokeEnded), nil
		}
		return nil, nil // cancelled with its run
	}
	loop, err := c.engine.db.GetHandoffReview(ctx, rec.HostTask)
	if err != nil || loop == nil || loop.LoopID != rec.ID {
		return nil, err
	}
	if !stewarding(rec) {
		if !confirmed(loop) {
			return nil, nil // not approved yet: the review's
		}
		if err := c.engine.beginWatch(ctx, rec); err != nil {
			return nil, err
		}
		return nil, nil
	}
	switch loop.Phase {
	case ReviewPhaseReady, ReviewPhaseWaitingForReviewer, ReviewPhaseReviewing:
		woke := rec.LastWake
		if woke != StewardWokeDisputed {
			woke = StewardWokePushed
		}
		return out(woke), nil
	case ReviewPhaseSkipped, ReviewPhaseEnded:
		return out(StewardWokeClosed), nil
	case ReviewPhaseClean:
		if confirmed(loop) && c.passUnread(ctx, step.RunID, rec) {
			// A re-entry's pass ran while a step of the run was paused: the
			// run reads it now, with its confirm, brief and ready.
			return out(StewardWokePushed), nil
		}
	}
	return nil, nil
}

// observeConfirm completes a confirm once the holder's Confirm read
// GitHub's heads after the run's last clean pass: approved (confirmed at
// them), or moved (a head moved: the loop goes on to a new pass); a loop
// that closed says closed or stuck. While a counted check sent the clean
// pass back to its author, it waits.
func (c *ReviewRunCaller) observeConfirm(ctx context.Context, step ResolvedWorkflowStep, rec *store.ReviewLoop) (map[string]any, error) {
	out := func(state string) map[string]any {
		o := map[string]any{"state": state, "loop_id": rec.ID, "confirmed_at": "", "pass": rec.Pass}
		if state == ReviewConfirmApproved {
			o["confirmed_at"], o["pass"] = rec.ConfirmedAt, rec.CleanPass
		}
		return o
	}
	if rec.State != store.ReviewLoopOpenState {
		if state := endedState(rec); state != "" {
			return out(state), nil
		}
		return nil, nil
	}
	loop, err := c.engine.db.GetHandoffReview(ctx, rec.HostTask)
	if err != nil || loop == nil || loop.LoopID != rec.ID {
		return nil, err
	}
	consumed := c.consumedPass(ctx, step.RunID, rec.ID)
	switch {
	case confirmed(loop) && loop.Pass == consumed && handoffBound(rec) && !c.engine.checksHandled(ctx, loop):
		// A handoff is approved as its Done is allowed: once its counted
		// checks on the reviewed heads are finished and each failing one
		// answered by a reply. The handoff caller sends a failing one
		// back to the author meanwhile.
		return nil, nil
	case confirmed(loop) && loop.Pass == consumed:
		return out(ReviewConfirmApproved), nil
	case loop.Phase == ReviewPhaseClean, loop.Phase == ReviewPhaseStuck:
		return nil, nil // GitHub's heads not read yet, or the operator decides
	case loop.Pass > consumed:
		return out(ReviewConfirmMoved), nil // a later pass already
	}
	switch loop.Phase {
	case ReviewPhaseReady, ReviewPhaseWaitingForReviewer, ReviewPhaseReviewing:
		// A head moved since the clean pass: a new pass reviews it.
		return out(ReviewConfirmMoved), nil
	}
	// The author handles a counted check that failed at the clean pass
	// (checksReopen): a reply settles it and the same pass is approved, a
	// push starts a new pass. Either way, wait.
	return nil, nil
}

// loopDetails is where the loop a run task hosts stands, for the run page:
// as the inline step's, once it has a loop.
func (c *ReviewRunCaller) loopDetails(ctx context.Context, taskID string) any {
	return c.details(ctx, taskID)
}

// reviewReadyExecutor is github.pr.ready (LEG-588): it marks a loop's
// approved stack ready, as the author App, in the holder's tick.
type reviewReadyExecutor struct{ steps *ReviewLoopSteps }

func (e reviewReadyExecutor) Type() string { return ReviewReadyStepType }

// Start checks the step's loop is its run's, and waits for the holder.
func (e reviewReadyExecutor) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	if db := e.steps.store(); db != nil {
		if _, err := ownedStepLoop(ctx, db, step, true); err != nil {
			return WorkflowExecutionResult{}, err
		}
	}
	return WorkflowExecutionResult{Status: WorkflowStepWaiting}, nil
}

func (e reviewReadyExecutor) Cancel(context.Context, store.WorkflowStepAttempt) error { return nil }

// ReviewReadyGitHub marks a pull request ready for review as the author App
// (ReviewPublisher.MarkReady): false when it was not a draft.
type ReviewReadyGitHub interface {
	MarkReady(ctx context.Context, repo string, number int) (bool, error)
}

// settleReady runs the waiting ready steps: each completes with the layers
// it marked ready, or (on_moved review) as moved when the loop goes back to
// review, or fails with not_approved_at_heads or ready_failed. A
// GitHub read that fails is tried again on the next tick.
func (c *ReviewRunCaller) settleReady(ctx context.Context) {
	attempts, err := c.workflows.WaitingAttempts(ctx, ReviewReadyStepType)
	if err != nil {
		log.Printf("review passes: the ready steps waiting: %v", err)
		return
	}
	for _, attempt := range attempts {
		step, err := c.waitingStep(ctx, attempt)
		if err != nil {
			continue
		}
		rec, err := ownedStepLoop(ctx, c.engine.db, step, true)
		var outputs map[string]any
		if err == nil {
			outputs, err = c.readyOrMoved(ctx, step, rec)
		}
		var refused *WorkflowStepError
		if err != nil && !errors.As(err, &refused) {
			log.Printf("review passes: marking loop %s ready, trying again: %v", attempt.RunID, err)
			continue
		}
		if err != nil {
			c.failWaitingLogged(ctx, attempt, err)
			continue
		}
		c.completeWaitingLogged(ctx, attempt, outputs, "ready")
	}
}

// markStackReady marks a loop's approved stack ready (spec LEG-559
// github.pr.ready): only when the loop is approved and every open layer is
// approved at its head on GitHub now (approvedOpenLayers), so a withheld,
// held or dismissed approval, a failing counted check, or a push since,
// never makes a pull request ready (not_approved_at_heads). Then
// each open draft, bottom first, as the author App; one already ready is
// left alone. An agent's loop turns them back into drafts when they go
// back to review (keepDraft, LEG-712). One GitHub will not mark ready
// fails the step (ready_failed), naming it; those below it stay ready.
func (c *ReviewRunCaller) markStackReady(ctx context.Context, rec *store.ReviewLoop) (map[string]any, error) {
	if !approvedAtConfirm(rec) {
		return nil, notApprovedAtHeads("review loop %s is not approved at GitHub's heads", rec.ID)
	}
	if err := c.briefNotWorked(ctx, rec); err != nil {
		return nil, err
	}
	gh := c.github(ctx, rec.Repo)
	ready, ok := gh.(ReviewReadyGitHub)
	if !ok {
		return nil, reviewRefused(ReviewRefusalReadyFailed, "this Legato cannot mark pull requests ready")
	}
	open, err := c.engine.approvedOpenLayers(ctx, rec, gh)
	if err != nil {
		return nil, err
	}
	flipped := []int{}
	for _, l := range open {
		if !l.draft {
			c.clearDraftProblem(ctx, rec, l.number)
			continue
		}
		// Nearest the write: the run still runs and still owns the loop
		// (D11); the window after this read is accepted.
		if fresh, err := c.engine.db.GetReviewLoop(ctx, rec.ID); err != nil || fresh.RunID != rec.RunID || !c.runRunning(ctx, rec.RunID) {
			return nil, fmt.Errorf("loop %s is no longer its run's to mark ready", rec.ID)
		}
		changed, err := ready.MarkReady(ctx, rec.Repo, l.number)
		if err != nil {
			return nil, &WorkflowStepError{Code: ReviewRefusalReadyFailed, Err: err, Outputs: map[string]any{"flipped": flipped},
				Message: fmt.Sprintf("%s: #%d would not be marked ready: %v", ReviewRefusalReadyFailed, l.number, err)}
		}
		if changed {
			flipped = append(flipped, l.number)
		}
		c.clearDraftProblem(ctx, rec, l.number)
	}
	return map[string]any{"ready": true, "flipped": flipped, "state": ReviewConfirmApproved, "loop_id": rec.ID}, nil
}

// clearDraftProblem records a layer as ready: GitHub's word now, so any
// problem turning it into a draft goes (LEG-712).
func (c *ReviewRunCaller) clearDraftProblem(ctx context.Context, rec *store.ReviewLoop, number int) {
	// codeeval-ignore lost-errors/log-and-continue: GitHub has the layer ready, which observePRState below reports; only a stale draft problem stays on the record
	if err := c.engine.db.SetReviewLoopPRDraft(ctx, rec.ID, number, false, "", ""); err != nil {
		log.Printf("review passes: %s: recording #%d as ready: %v", rec.ID, number, err)
	}
	observePRState(ctx, c.engine.db, c.engine.opts.Bus, rec.Repo, c.engine.opts.Now(), &store.PRMeta{PRNumber: number, State: "OPEN"})
}

// humanGate is a loop's human gate, none for a loop from before it had one.
func humanGate(rec *store.ReviewLoop) string {
	if rec.HumanGate == "" {
		return HumanGateNone
	}
	return rec.HumanGate
}

// approvedAtConfirm says a loop is approved: its latest pass is the clean
// pass GitHub's heads were confirmed at, and it is open or closed approved.
func approvedAtConfirm(rec *store.ReviewLoop) bool {
	return rec.ConfirmedAt != "" && rec.CleanPass != 0 && rec.CleanPass == rec.Pass &&
		(rec.State == store.ReviewLoopOpenState || rec.Outcome == ReviewOutcomeApproved)
}

// approvalWithheldOn says a clean pass's review of a layer withheld its
// approval: a COMMENT instead of an APPROVE, its author outside the
// repository.
func approvalWithheldOn(rec *store.ReviewLoop, event string) bool {
	return event == ReviewComment && !rec.AgentAuthor
}

// withheldApproval says an approved loop withheld the approval of any of
// its layers (approvalWithheldOn).
func (c *ReviewRunCaller) withheldApproval(ctx context.Context, rec *store.ReviewLoop) bool {
	if !approvedAtConfirm(rec) {
		return false
	}
	for _, event := range c.engine.cleanPassEvents(ctx, rec) {
		if approvalWithheldOn(rec, event) {
			return true
		}
	}
	return false
}

// pullRequestReader reads one pull request: its state and head.
type pullRequestReader interface {
	PullRequest(ctx context.Context, repo string, number int) (ReviewGitHubPR, string, error)
}

// readyLayer is an open layer of an approved stack, and whether GitHub
// has it as a draft.
type readyLayer struct {
	number int
	draft  bool
}

// approvedOpenLayers are a loop's layers that are open on GitHub now, in
// stack order, each at the head its clean pass approved and approved there
// (readyLayerRefusal: an APPROVE of the loop's at that head that nothing
// overrides); any other open layer refuses the stack as
// not_approved_at_heads, saying why. Merged and closed layers are left out.
func (s *ReviewPassService) approvedOpenLayers(ctx context.Context, rec *store.ReviewLoop, gh pullRequestReader) ([]readyLayer, error) {
	layers, err := s.db.ListReviewLoopPRs(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	items, err := s.db.ListReviewLoopItems(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	var open []readyLayer
	for _, l := range layers {
		pr, state, err := gh.PullRequest(ctx, rec.Repo, l.Number)
		if err != nil {
			return nil, fmt.Errorf("reading #%d: %w", l.Number, err)
		}
		if state != "open" {
			continue // merged or closed: nothing to make ready
		}
		if pr.HeadSHA != l.CleanHead {
			return nil, movedOn("#%d's head on GitHub is %s, not %s, which the review approved", l.Number, short(pr.HeadSHA), short(l.CleanHead))
		}
		if why := readyLayerRefusal(s.layerFacts(ctx, rec, l, items)); why != "" {
			return nil, notApprovedAtHeads("%s", why)
		}
		open = append(open, readyLayer{number: l.Number, draft: pr.Draft})
	}
	return open, nil
}

// notApprovedAtHeads refuses a ready step whose stack is not approved at
// GitHub's heads.
func notApprovedAtHeads(format string, args ...any) error {
	return reviewRefused(ReviewRefusalNotApprovedAtHeads, format, args...)
}

// cleanPassEvents are the review event the loop's clean pass posted on
// each layer, by number (APPROVE, COMMENT, or kept from an earlier pass);
// none when they cannot be read.
func (s *ReviewPassService) cleanPassEvents(ctx context.Context, rec *store.ReviewLoop) map[int]string {
	events := map[int]string{}
	if pins, err := s.db.ListHandoffReviewPRs(ctx, rec.HostTask, rec.CleanPass); err == nil {
		for _, pin := range pins {
			events[pin.Number] = pin.Event
		}
	}
	return events
}
