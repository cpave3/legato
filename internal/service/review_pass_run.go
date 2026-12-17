package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/stackgraph"
	"github.com/cpave3/legato/internal/engine/store"
)

// ReviewPassesStepType is the workflow step that runs a review loop on any
// pull request.
const ReviewPassesStepType = "github.pr.review_passes"

// Outcomes of a review loop a run started.
const (
	ReviewOutcomeApproved  = "approved"
	ReviewOutcomeStuck     = "stuck"
	ReviewOutcomeClosed    = "closed"
	ReviewOutcomeCancelled = "cancelled"
)

// ReviewRunGitHub is what a run's review loop asks of GitHub as the reviewer
// App, beyond what every loop does (ReviewPublisher).
type ReviewRunGitHub interface {
	// Installed checks the reviewer App can read repo.
	Installed(ctx context.Context, repo string) error
	// PullRequest is one pull request and its state: open, closed or
	// merged.
	PullRequest(ctx context.Context, repo string, number int) (ReviewGitHubPR, string, error)
}

// ReviewRunClones are the job clones a run's loop reviews in
// (RepositoryService, and a reset of the clone to a pull request's head).
type ReviewRunClones interface {
	// PullHead fetches a pull request's head into the repository's cache,
	// from its pull ref, so a fork's head can be cloned too.
	PullHead(ctx context.Context, repo string, number int) error
	JobClone(ctx context.Context, req JobCloneRequest) (store.JobClone, error)
	RemoveJobClone(ctx context.Context, id int64) error
	// Reset puts a clone's branch, checked out and clean, at sha.
	Reset(ctx context.Context, dir, branch, sha string) error
}

// ReviewRunOwners finds the board task a pull request belongs to
// (OwnerLookupService).
type ReviewRunOwners interface {
	Lookup(ctx context.Context, q OwnerQuery) ([]OwnerMatch, error)
}

// ReviewRunDiscover looks again for the pull requests of a repository's
// tasks (PRTrackingService's DiscoverRepository).
type ReviewRunDiscover interface {
	DiscoverRepository(ctx context.Context, repo string) error
}

// ReviewRunWorkflows ends a run's review step (WorkflowService).
type ReviewRunWorkflows interface {
	WaitingAttempts(ctx context.Context, executorType string) ([]store.WorkflowStepAttempt, error)
	CompleteWaiting(ctx context.Context, runID, stepID, attemptID string, outputs map[string]any) (*store.WorkflowRunView, error)
	FailWaiting(ctx context.Context, runID, stepID, attemptID, reason string) (*store.WorkflowRunView, error)
	// FailWaitingError fails it with an error that may carry a code
	// (WorkflowStepError).
	FailWaitingError(ctx context.Context, runID, stepID, attemptID string, failure error) (*store.WorkflowRunView, error)
}

// ReviewRunOptions are what the run caller uses.
type ReviewRunOptions struct {
	GitHub ReviewRunGitHub
	Clones ReviewRunClones
	Owners ReviewRunOwners
	// Discover is PR tracking, asked to look again in the repository when
	// an agent-authored loop finds no task linked to its pull request: an
	// agent may have opened it a moment ago. Nil: no second look.
	Discover ReviewRunDiscover
	// SummaryDir holds each run's Markdown summary of its loop.
	SummaryDir string
	// ReeveWakes is reeve.watch.wake: a message to the Reeve starts one, so
	// an author's question has a Reeve to answer it (Shipping's author).
	ReeveWakes bool
	// EvalScratch is <data_dir>/eval-scratch, under whose trial folders a
	// pure trial's reviewer clone is made (review_trial.go).
	EvalScratch string
}

// github is GitHub for a loop's repository: the run caller's, or a pure
// trial's fixture stand-ins (review_trial.go).
func (c *ReviewRunCaller) github(ctx context.Context, repo string) ReviewRunGitHub {
	if _, ok := TrialReviewRun(repo); ok {
		return trialReviewGitHub(ctx, c.engine.db, c.engine.fixtures, repo)
	}
	return c.opts.GitHub
}

// clones are the job clones of a loop's repository: the run caller's, or a
// pure trial's clones of its world (review_trial.go).
func (c *ReviewRunCaller) clones(ctx context.Context, repo string) ReviewRunClones {
	if _, ok := TrialReviewRun(repo); ok {
		fixture, err := c.engine.fixtures.of(ctx, repo)
		return trialReviewClones{fixture: fixture, err: err, git: c.engine.fixtures.git, reset: c.opts.Clones, scratch: c.opts.EvalScratch}
	}
	return c.opts.Clones
}

// ReviewRunCaller is the review-pass engine's caller for workflow runs: the
// github.pr.review_passes step. Its loop record is opened by the step's
// attempt (OpenReviewLoop) and hosted by the run's own task, the
// reviewer reviews a job clone of the pull request's head, the author is the
// branch's owner (who pushes and replies on GitHub; Legato only reviews), and
// only the reviewer's findings count. No card moves. A clean pass completes
// the step as approved; cancelling the run ends the loop; every end removes
// the clone.
type ReviewRunCaller struct {
	engine    *ReviewPassService
	opts      ReviewRunOptions
	workflows ReviewRunWorkflows
	// opening keeps two ticks from opening one step twice.
	opening sync.Mutex
	// maxReentries is review_passes.max_reentries, briefDefault
	// review_passes.brief (ReviewLoopSteps.Attach).
	maxReentries func() int
	briefDefault func() bool
	// refresh is the Shipping page's last read of GitHub (RefreshShipping).
	refresh shippingRefreshState
	// work is what the Shipping page reads the items' states from (SetWork).
	workMu sync.Mutex
	work   WorkReader
}

// NewReviewRunCaller registers the run caller with the engine. It is also the
// step's executor; SetWorkflows gives it the workflow service it ends steps
// through.
func NewReviewRunCaller(engine *ReviewPassService, opts ReviewRunOptions) *ReviewRunCaller {
	c := &ReviewRunCaller{engine: engine, opts: opts}
	engine.AddCaller(c)
	return c
}

// SetWorkflows gives the caller the workflow service, and subscribes it to
// the service's run-ended hook (OnRunEnded) when it has one: a run that
// ends succeeded, cancelled or stopped closes its loop.
func (c *ReviewRunCaller) SetWorkflows(workflows ReviewRunWorkflows) {
	c.workflows = workflows
	if hook, ok := workflows.(interface {
		OnRunEnded(WorkflowRunEndedListener)
	}); ok {
		hook.OnRunEnded(c)
	}
}

// reviewRun is what the engine reads of a run's loop record (the run loop
// its task hosts): its owner, its pull requests and the reviewer's clone,
// and what the run caller notes between passes.
type reviewRun struct {
	RunID      string `json:"run_id"`
	StepID     string `json:"step_id"`
	AttemptID  string `json:"attempt_id"`
	Repo       string `json:"repo"`
	PR         int    `json:"pr"`
	Branch     string `json:"branch"`
	CloneID    int64  `json:"clone_id"`
	Dir        string `json:"dir"`
	LinkedTask string `json:"linked_task"`
	// AuthorTask is the board task whose agent is the author (agent_author);
	// empty for the branch's owner.
	AuthorTask string `json:"author_task,omitempty"`
	// SeenHead is the pull request's head the loop last saw move, and
	// SeenAt when: the next pass waits for it to stay still for the quiet
	// time.
	SeenHead string `json:"seen_head,omitempty"`
	SeenAt   string `json:"seen_at,omitempty"`
	// Replies are the thread replies the loop has taken as answers.
	Replies []int64 `json:"replies,omitempty"`
	// SlotTask is the card whose reviewer and briefer slots the loop's
	// agents run in (store.ReviewLoop.SlotTask): the work's own card, else
	// the run's task. Fixed when the loop opens.
	SlotTask string `json:"slot_task,omitempty"`
	// Scope is stack or pr (ReviewScope*); Stack the pull requests a
	// stack run reviews, bottom first, PR among them (empty for a run
	// started before stacks: PR alone, on Branch).
	Scope string        `json:"scope,omitempty"`
	Stack []reviewRunPR `json:"stack,omitempty"`
	// closed says the loop record is closed: history, which nothing
	// moves on.
	closed bool
	// handoff says the loop is a handoff's, under its review-loop run's
	// binding: the handoff caller moves it on, not the run caller.
	handoff bool
}

func (c *ReviewRunCaller) run(ctx context.Context, taskID string) (*reviewRun, error) {
	return readReviewRun(ctx, c.engine.db, taskID)
}

// readReviewRun is the run loop a run's task hosts on the loop record (its
// open one, else its newest).
func readReviewRun(ctx context.Context, db *store.Store, taskID string) (*reviewRun, error) {
	l, err := db.CurrentReviewLoop(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if l == nil || l.OwnerKind != store.ReviewLoopOwnerRun {
		return nil, fmt.Errorf("%s has no review loop", taskID)
	}
	layers, err := db.ListReviewLoopPRs(ctx, l.ID)
	if err != nil {
		return nil, err
	}
	subject := l.SubjectPR
	if subject == 0 && len(layers) > 0 {
		// A loop on a list of pull requests: its clone is at the top's.
		subject = layers[len(layers)-1].Number
	}
	run := reviewRun{RunID: l.RunID, StepID: l.StepPath, AttemptID: l.AttemptID, Repo: l.Repo, PR: subject,
		CloneID: l.CloneID, Dir: l.CloneDir, LinkedTask: l.LinkedTask, SeenHead: l.SeenHead, SeenAt: l.SeenAt,
		Scope: l.Scope, SlotTask: l.ReviewerTask(), closed: l.State != store.ReviewLoopOpenState, handoff: handoffBound(l)}
	if l.AgentAuthor {
		run.AuthorTask = l.AuthorTask
	}
	if l.Replies != "" {
		if err := json.Unmarshal([]byte(l.Replies), &run.Replies); err != nil {
			return nil, fmt.Errorf("reading the replies of %s: %w", l.ID, err)
		}
	}
	for _, layer := range layers {
		branch := layer.LocalBranch
		if branch == "" {
			branch = layer.Branch
		}
		if layer.Number == run.PR {
			run.Branch = branch
		}
		if len(layers) > 1 {
			run.Stack = append(run.Stack, reviewRunPR{Number: layer.Number, Branch: branch})
		}
	}
	return &run, nil
}

// saveReviewRun writes what the run caller notes of a run's loop (its
// attempt and clone, the head it last saw move, the replies it took, a
// clean pass to confirm, its branches) onto the loop record, in one
// transition.
func saveReviewRun(ctx context.Context, db *store.Store, taskID string, run *reviewRun) error {
	replies := []byte("[]")
	if len(run.Replies) > 0 {
		var err error
		if replies, err = json.Marshal(run.Replies); err != nil {
			return err
		}
	}
	_, err := db.UpdateHostedReviewLoop(ctx, taskID, func(t *store.ReviewLoopTx) error {
		l := t.Loop
		if l.OwnerKind != store.ReviewLoopOwnerRun {
			return fmt.Errorf("%s hosts no run's review loop", taskID)
		}
		l.AttemptID, l.CloneID, l.CloneDir, l.LinkedTask = run.AttemptID, run.CloneID, run.Dir, run.LinkedTask
		// confirm_clean is the engine's (Confirm), written with the phase.
		l.SeenHead, l.SeenAt, l.Replies = run.SeenHead, run.SeenAt, string(replies)
		for _, p := range run.prs() {
			if err := t.SetLocalBranch(p.Number, p.Branch); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		return nil
	})
	return err
}

// openReviewRun opens a run's loop on the loop record, owned by its step
// attempt and hosted by its task, with its pull requests claimed, in one
// transaction (OpenReviewLoop): pass 1 starts on the next tick. prs are
// the pull requests as GitHub gave them, when read.
func openReviewRun(ctx context.Context, db *store.Store, taskID string, run reviewRun, settings ReviewPassSettings, prs []ReviewGitHubPR) error {
	_, created, err := db.OpenReviewLoop(ctx, reviewRunOpen(taskID, run, settings, prs))
	if err != nil {
		return err
	}
	if !created {
		return fmt.Errorf("run %s's step %s has opened its review loop already", run.RunID, run.StepID)
	}
	return nil
}

// reviewRunOpen is the loop a run's step opens (ReviewPassService.Open):
// owned by its attempt, hosted by its task, on its pull requests.
func reviewRunOpen(taskID string, run reviewRun, settings ReviewPassSettings, prs []ReviewGitHubPR) store.ReviewLoopOpen {
	read := map[int]ReviewGitHubPR{}
	for _, pr := range prs {
		read[pr.Number] = pr
	}
	open := store.ReviewLoopOpen{Loop: store.ReviewLoop{OwnerKind: store.ReviewLoopOwnerRun, RunID: run.RunID, StepPath: run.StepID,
		AttemptID: run.AttemptID, HostTask: taskID, SlotTask: run.SlotTask, Repo: run.Repo, SubjectPR: run.PR, Scope: run.Scope,
		AgentAuthor: run.AuthorTask != "", AuthorTask: run.AuthorTask, LinkedTask: run.LinkedTask, Phase: ReviewPhaseReady,
		PassesOff: !settings.Enabled, MaxPasses: settings.MaxPasses, Reviewer: settings.Agent, ReviewerModel: settings.Model,
		ReviewerTier: settings.Tier, Skill: settings.Skill, SkillManaged: settings.SkillManaged,
		SeenHead: run.SeenHead, SeenAt: run.SeenAt,
		// No marker key: OpenReviewLoop gives the loop's own ID, so a
		// later step's loop on this task never finds this one's reviews
		// on GitHub for its own (LEG-605 review).
		CloneID: run.CloneID, CloneDir: run.Dir}}
	freezeReviewPreset(&open.Loop)
	if settings.ReviewerOverride != nil {
		data, _ := json.Marshal(settings.ReviewerOverride)
		open.Loop.ReviewerOverride = string(data)
	}
	for _, p := range run.prs() {
		pr := read[p.Number]
		// Each layer's author task is the engine's to derive (Open).
		open.PRs = append(open.PRs, store.ReviewLoopPR{Number: p.Number, Branch: pr.Branch, Base: pr.Base, Title: pr.Title, URL: pr.URL,
			HeadRepo: pr.HeadRepo, Author: pr.Author, AuthorAssociation: pr.AuthorAssociation, LocalBranch: p.Branch})
	}
	return open
}

func (c *ReviewRunCaller) Type() string { return ReviewPassesStepType }

// ErrReviewAppMissing is a repository the reviewer App cannot read.
var ErrReviewAppMissing = errors.New("the reviewer App cannot read this repository")

// reviewStepPR is a review step's repository and pull request, checked for
// shape only: what any process can say of a step without GitHub.
func reviewStepPR(with map[string]any) (string, int, error) {
	repo, _ := with["repo"].(string)
	repo = strings.TrimSpace(repo)
	number, err := workflowInt(with["pr_number"])
	if err != nil || number <= 0 || !strings.Contains(repo, "/") {
		return "", 0, fmt.Errorf("a review loop needs repo (owner/name) and pr_number")
	}
	if _, err := reviewScope(with); err != nil {
		return "", 0, err
	}
	return repo, number, nil
}

// Start writes the step and nothing more (spec LEG-559 D9): the step waits,
// and the review engine's tick, in the Legato that serves the broker, opens
// its loop (OpenWaiting). A start on a pull request another loop holds, or
// another step waiting to open names, is refused at once.
func (c *ReviewRunCaller) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	repo, number, err := reviewStepPR(step.With)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	// Not its own run's loop, which a failed attempt keeps for a Retry.
	if active := c.engine.activeLoopOn(ctx, repo, number, step.TaskID); active != nil {
		return WorkflowExecutionResult{}, active
	}
	return WorkflowExecutionResult{Status: WorkflowStepWaiting}, nil
}

// OpenWaiting opens every review step that waits with no loop yet: the
// steps any process started (Start), this tick's to open. A step it cannot
// open fails with the reason. Only the review engine's tick calls it.
func (c *ReviewRunCaller) OpenWaiting(ctx context.Context) {
	if c.workflows == nil {
		return
	}
	c.opening.Lock()
	defer c.opening.Unlock()
	c.closeEnded(ctx)
	defer c.openSteps(ctx)
	attempts, err := c.workflows.WaitingAttempts(ctx, ReviewPassesStepType)
	if err != nil {
		log.Printf("review passes: the steps waiting to open: %v", err)
		return
	}
	for _, attempt := range attempts {
		if c.opened(ctx, attempt) != nil {
			continue
		}
		step, err := c.waitingStep(ctx, attempt)
		if err == nil {
			err = c.openInline(ctx, step)
		}
		if err == nil {
			if !c.stillWaiting(ctx, attempt) {
				// Cancelled while it opened: undo what it made.
				_ = c.Cancel(ctx, attempt)
			}
			continue
		}
		if _, failErr := c.workflows.FailWaitingError(ctx, attempt.RunID, attempt.Path, attempt.ID, reviewStepError(err)); failErr != nil && !errors.Is(failErr, store.ErrWorkflowStateConflict) {
			log.Printf("review passes: failing %s: %v", attempt.RunID, failErr)
		}
	}
}

// closeEnded closes the open loops whose run ended where the run caller
// never heard of it (a Cancel in a process without the review engine, or
// while Legato was down), as the run-ended hook's sweep does (RunEnded),
// and those whose review step finished while the run goes on. A failed
// run's loop stays for Retry (D1).
func (c *ReviewRunCaller) closeEnded(ctx context.Context) {
	loops, err := c.engine.db.ListOpenReviewLoops(ctx)
	if err != nil {
		log.Printf("review passes: the open review loops: %v", err)
		return
	}
	for _, l := range loops {
		if l.OwnerKind != store.ReviewLoopOwnerRun {
			continue
		}
		end, ended, err := workflowRunEnd(ctx, c.engine.db, l.RunID)
		if err != nil {
			continue
		}
		if ended && !closesLoop(end) {
			continue
		}
		if handoffBound(&l) {
			// A handoff's loop outlives its open step: only its run's end
			// (or its close step) closes it.
			if ended {
				c.closeRunLoop(ctx, l)
			}
			continue
		}
		// A loop an open step handed on outlives that step: its run's end
		// closes it, or a close step.
		if ended || (!c.engine.db.ReviewLoopOpenedByStep(ctx, l.AttemptID) && c.stepEnded(ctx, l.RunID, l.StepPath)) {
			c.closeRunLoop(ctx, l)
		}
	}
}

// closesLoop says a run's end closes its review loop: succeeded, cancelled,
// stopped or gone. A failed run keeps it, open and claimed, for Retry,
// Cancel or End (spec LEG-559 D1).
func closesLoop(end WorkflowRunEnd) bool {
	return end.Gone || (end.Status != "failed" && WorkflowRunTerminal(end.Status))
}

// RunEnded closes the open review loops a run owns when it ends succeeded,
// cancelled or stopped, or is gone (the run-ended hook): Close releases
// their claims and discards a pass in flight, the reviewer stops and the
// clone goes. A failed run's loop is kept. Closing a closed loop changes
// nothing, so hearing of an end twice is harmless. It takes no lock of the
// engine's: it is told inside a tick too, when the tick's step completes a
// run. Any end forgets a pure trial run's fixture (review_trial.go).
func (c *ReviewRunCaller) RunEnded(ctx context.Context, end WorkflowRunEnd) {
	c.engine.fixtures.forget(end.RunID)
	if !closesLoop(end) {
		return
	}
	loops, err := c.engine.db.ListOpenReviewLoops(ctx)
	if err != nil {
		log.Printf("review passes: the open review loops: %v", err)
		return
	}
	for _, l := range loops {
		if l.OwnerKind == store.ReviewLoopOwnerRun && l.RunID == end.RunID {
			c.closeRunLoop(ctx, l)
		}
	}
}

// RunsHeld are the runs that own an open review loop, for the run-ended
// hook's sweep.
func (c *ReviewRunCaller) RunsHeld(ctx context.Context) ([]string, error) {
	loops, err := c.engine.db.ListOpenReviewLoops(ctx)
	if err != nil {
		return nil, err
	}
	var runs []string
	for _, l := range loops {
		if l.OwnerKind == store.ReviewLoopOwnerRun && !slices.Contains(runs, l.RunID) {
			runs = append(runs, l.RunID)
		}
	}
	return runs, nil
}

// closeRunLoop closes a run's loop as cancelled. Close does the rest: the
// claims go in its transaction, then the reviewer stops and the clone goes
// (loopClosed).
func (c *ReviewRunCaller) closeRunLoop(ctx context.Context, l store.ReviewLoop) {
	if _, err := c.engine.Close(ctx, l.ID, ReviewOutcomeCancelled); err != nil {
		log.Printf("review passes: closing the loop of run %s: %v", l.RunID, err)
	}
}

// stepEnded says a run's review step ended for good while the run goes on.
func (c *ReviewRunCaller) stepEnded(ctx context.Context, runID, stepPath string) bool {
	view, err := c.engine.db.GetWorkflowRun(ctx, runID)
	if err != nil {
		return false
	}
	for _, s := range view.Steps {
		if s.Path == stepPath {
			switch s.Status {
			case "succeeded", "skipped", "cancelled":
				return true
			}
		}
	}
	return false
}

// opened is the loop an attempt opened, nil while it waits to open. A loop
// an earlier attempt of the step opened (before a retry) is not its own.
func (c *ReviewRunCaller) opened(ctx context.Context, attempt store.WorkflowStepAttempt) *reviewRun {
	run, err := c.run(ctx, attempt.TaskID)
	if err != nil || run.AttemptID != attempt.ID {
		return nil
	}
	return run
}

// stillWaiting says the attempt still waits (no one cancelled it).
func (c *ReviewRunCaller) stillWaiting(ctx context.Context, attempt store.WorkflowStepAttempt) bool {
	attempts, err := c.workflows.WaitingAttempts(ctx, ReviewPassesStepType)
	if err != nil {
		return true
	}
	for _, a := range attempts {
		if a.ID == attempt.ID {
			return true
		}
	}
	return false
}

// waitingStep is a waiting attempt's step as the run resolved it.
func (c *ReviewRunCaller) waitingStep(ctx context.Context, attempt store.WorkflowStepAttempt) (ResolvedWorkflowStep, error) {
	view, err := c.engine.db.GetWorkflowRun(ctx, attempt.RunID)
	if err != nil {
		return ResolvedWorkflowStep{}, err
	}
	for _, s := range view.Steps {
		if s.Path != attempt.Path {
			continue
		}
		with := map[string]any{}
		if s.ResolvedInputsJSON != "" {
			if err := json.Unmarshal([]byte(s.ResolvedInputsJSON), &with); err != nil {
				return ResolvedWorkflowStep{}, fmt.Errorf("reading the step's inputs: %w", err)
			}
		}
		step := ResolvedWorkflowStep{RunID: attempt.RunID, AttemptID: attempt.ID, TaskID: attempt.TaskID, RelatedTaskID: view.Run.RelatedTaskID,
			StepID: attempt.Path, Title: s.Title, Type: s.ExecutorType, With: with}
		// An eval's variant the step opens its loop under (LEG-1086).
		variant, err := parseRunVariant(view.Run.VariantJSON)
		if err != nil {
			return ResolvedWorkflowStep{}, err
		}
		if variant.Governs(attempt.Path, s.StepID) {
			step.Variant = variant
		}
		// A pure trial's loop reviews its fixture (LEG-1088).
		if err := placeReviewInTrial(ctx, c.engine.db, view.Run, &step); err != nil {
			return ResolvedWorkflowStep{}, err
		}
		return step, nil
	}
	return ResolvedWorkflowStep{}, fmt.Errorf("run %s has no step %s", attempt.RunID, attempt.Path)
}

// waitingToOpenOn is a step waiting to open on the pull request, other than
// the run task except's, as an active loop's refusal; nil when there is
// none. Its stack's other layers are known only once it opens.
func (c *ReviewRunCaller) waitingToOpenOn(ctx context.Context, repo string, number int, except string) *ReviewLoopActiveError {
	if c.workflows == nil {
		return nil
	}
	held, err := c.passesStepWaitingOn(ctx, repo, number, except)
	if err != nil {
		return nil
	}
	if held == nil {
		// Open steps still waiting to open hold their pull requests too.
		if held, err = c.openStepWaitingOn(ctx, repo, number, except); err != nil || held == nil {
			return nil
		}
	}
	return &ReviewLoopActiveError{Repo: repo, PR: number, Name: "run " + held.RunID, Link: "/workflows/runs/" + held.RunID}
}

// passesStepWaitingOn is an inline github.pr.review_passes step, other than
// the run task except's, waiting to open its loop on the pull request; nil
// when there is none.
func (c *ReviewRunCaller) passesStepWaitingOn(ctx context.Context, repo string, number int, except string) (*store.WorkflowStepAttempt, error) {
	attempts, err := c.workflows.WaitingAttempts(ctx, ReviewPassesStepType)
	if err != nil {
		return nil, err
	}
	for _, attempt := range attempts {
		if attempt.TaskID == except || c.opened(ctx, attempt) != nil {
			continue
		}
		step, err := c.waitingStep(ctx, attempt)
		if err != nil {
			continue
		}
		if r, n, err := reviewStepPR(step.With); err == nil && n == number && strings.EqualFold(r, repo) {
			return &attempt, nil
		}
	}
	return nil, nil
}

// openStepWaitingOn is a github.pr.review.open step, other than the run
// task except's, waiting to open a loop that takes the pull request; nil
// when there is none.
func (c *ReviewRunCaller) openStepWaitingOn(ctx context.Context, repo string, number int, except string) (*store.WorkflowStepAttempt, error) {
	attempts, err := c.workflows.WaitingAttempts(ctx, ReviewOpenStepType)
	if err != nil {
		return nil, err
	}
	for _, attempt := range attempts {
		if attempt.TaskID == except {
			continue
		}
		step, err := c.waitingStep(ctx, attempt)
		if err != nil {
			continue
		}
		in, err := parseReviewOpen(step.With, 0, true)
		if err != nil || !strings.EqualFold(in.Repo, repo) {
			continue
		}
		if slices.Contains(in.numbers(), number) {
			return &attempt, nil
		}
	}
	return nil, nil
}

// openInline opens an inline github.pr.review_passes step's loop: the one
// its failed attempt kept (a Retry), else a new one (open).
func (c *ReviewRunCaller) openInline(ctx context.Context, step ResolvedWorkflowStep) error {
	repo, number, err := reviewStepPR(step.With)
	if err != nil {
		return err
	}
	if run := c.earlierLoop(ctx, step); run != nil {
		return c.adopt(ctx, step, run)
	}
	agentAuthor, _ := step.With["agent_author"].(bool)
	scope, err := reviewScope(step.With)
	if err != nil {
		return err
	}
	in := reviewOpenInput{Repo: repo, Number: number, Scope: scope, AgentAuthor: agentAuthor}
	in.Reviewer, _ = step.With["reviewer"].(string)
	in.Reviewer = strings.TrimSpace(in.Reviewer)
	if raw, ok := step.With["max_passes"]; ok && raw != nil && raw != "" {
		n, err := workflowInt(raw)
		if err != nil || n < 0 {
			return fmt.Errorf("max_passes must be a number of passes, not %v", raw)
		}
		in.MaxPasses = n
	}
	_, err = c.open(ctx, step, in)
	return err
}

// trialRepoOpen refuses a loop on a trial repository (TrialReviewRepo)
// unless the run opening it is that pure trial's own and the repository is
// exactly the one it names its fixture's with: any other run would review
// the trial's fixture with a reviewer marked as the trial's, and write its
// captured effects onto the trial's run.
func (c *ReviewRunCaller) trialRepoOpen(ctx context.Context, step ResolvedWorkflowStep, repo string) error {
	runID, _ := TrialReviewRun(repo)
	if runID != step.RunID {
		return reviewRefused(ReviewRefusalTrialRepo, "%s is the repository of run %s's pure trial: only that run reviews its fixture", repo, runID)
	}
	if trial, err := trialOfRun(ctx, c.engine.db, runID); err != nil || trial.Mode != store.TrialPure {
		return reviewRefused(ReviewRefusalTrialRepo, "%s names a trial repository, and run %s is no pure trial", repo, runID)
	}
	switch _, err := c.engine.fixtures.of(ctx, repo); {
	case errors.Is(err, errNotTrialRepoName):
		return reviewRefused(ReviewRefusalTrialRepo, "%v", err)
	case err != nil:
		return reviewRefused(ReviewRefusalFixtureUnreadable, "the trial's review fixture cannot be read: %v", err)
	}
	return nil
}

// open checks the run can review the pull requests, makes the job clone at
// their heads, and begins the loop: pass 1 starts on the tick. It returns
// what it warns of. A refusal carries its code. GitHub work, so only the
// holder's tick runs it.
func (c *ReviewRunCaller) open(ctx context.Context, step ResolvedWorkflowStep, in reviewOpenInput) ([]string, error) {
	repo, agentAuthor, scope := in.Repo, in.AgentAuthor, in.Scope
	cfg := c.engine.config()
	if !cfg.Enabled {
		return nil, reviewRefused(ReviewRefusalPassesOff, "review passes are off on this Legato: turn on review_passes, with a reviewer App credential, to run a review loop")
	}
	_, trial := TrialReviewRun(repo)
	if trial {
		if err := c.trialRepoOpen(ctx, step, repo); err != nil {
			return nil, err
		}
	}
	// A pure trial's loop never calls GitHub, so it needs no reviewer App.
	if (c.opts.GitHub == nil && !trial) || c.opts.Clones == nil {
		return nil, reviewRefused(ReviewRefusalPassesOff, "review loops are not wired on this Legato")
	}
	in.applyVariant(step.Variant)
	settings, err := c.settings(cfg, in)
	if err != nil {
		return nil, err
	}
	// The preset it freezes: an unknown or unusable one is refused before
	// any GitHub or clone work.
	preset, err := c.engine.openPreset(ctx, in.Preset)
	if err != nil {
		return nil, err
	}
	if err := c.github(ctx, repo).Installed(ctx, repo); err != nil {
		if trial {
			return nil, reviewRefused(ReviewRefusalFixtureUnreadable, "the trial's review fixture cannot be read: %v", err)
		}
		return nil, &WorkflowStepError{Code: ReviewRefusalAppMissing, Err: ErrReviewAppMissing, Message: fmt.Sprintf("%v: Legato's reviewer App cannot read %s (%v). Either the App is not installed on the account, %s is not among the repositories the installation selects, or there is no such repository. Install the App on %s, or run the find-only review-pr workflow instead", ErrReviewAppMissing, repo, err, repo, repo)}
	}
	var prs []ReviewGitHubPR
	for _, n := range in.numbers() {
		pr, state, err := c.github(ctx, repo).PullRequest(ctx, repo, n)
		if err != nil {
			return nil, fmt.Errorf("reading pull request #%d of %s: %w", n, repo, err)
		}
		if state != "open" {
			return nil, reviewRefused(ReviewRefusalPRNotOpen, "pull request #%d of %s is %s: a review loop needs an open pull request", n, repo, state)
		}
		pr.Number = n
		prs = append(prs, pr)
	}
	pr, number := prs[len(prs)-1], prs[len(prs)-1].Number
	if len(in.PRs) == 0 {
		if prs, err = c.runStack(ctx, repo, pr, scope); err != nil {
			return nil, err
		}
	}
	for _, p := range prs {
		// Not its own step, which waits to open.
		if active := c.engine.heldLoopOn(ctx, repo, p.Number, step.TaskID); active != nil {
			return nil, active
		}
	}
	findLinked := func() string {
		linked := c.linkedTask(ctx, repo, number, pr.Branch)
		for _, p := range prs {
			if linked == "" && p.Number != number {
				// A stack's card may track another of its layers.
				linked = c.linkedTask(ctx, repo, p.Number, p.Branch)
			}
		}
		return linked
	}
	linked := findLinked()
	var lookErr error
	if agentAuthor && linked == "" && c.opts.Discover != nil {
		// The agent may have opened it since the last poll: look once more.
		// A failed look is named in the refusal below.
		lookErr = c.opts.Discover.DiscoverRepository(ctx, repo)
		linked = findLinked()
	}
	if agentAuthor && linked == "" {
		head := pr.Branch
		if head == "" {
			head = "<head-branch>"
		}
		looked := ""
		switch {
		case lookErr != nil:
			looked = fmt.Sprintf(", and Legato could not look again (%v),", lookErr)
		case c.opts.Discover != nil:
			looked = ", even after Legato looked again,"
		}
		return nil, reviewRefused(ReviewRefusalNoAuthor, "pull request #%d of %s is not linked to any board task yet%s "+
			"and agent_author needs the task whose agent wrote it: Legato starts no fresh author. "+
			"Link it to its task with legato task link <task-id> --repo %s --branch %s, or p on the task's card on the board, then run again; "+
			"or run without agent_author, and the branch's owner is the author", number, repo, looked, repo, head)
	}
	author := ""
	if agentAuthor {
		author = linked
		// One loop per author: its feedback commands find one loop.
		if other := c.authoredLoop(ctx, author); other != nil {
			return nil, other
		}
	}
	for _, p := range prs {
		if err := c.clones(ctx, repo).PullHead(ctx, repo, p.Number); err != nil {
			return nil, fmt.Errorf("fetching the head of #%d: %w", p.Number, err)
		}
	}
	local := reviewRunBranches(repo, prs)
	card := c.reviewerCard(ctx, step.TaskID, author, linked)
	// Its own clone: the card may have one already, an author's, and the
	// reviewer resets its clone before each pass and removes it at the
	// end. Made for the reviewer slot of the card the reviewer runs on, no
	// later agent of the card works in it.
	clone, err := c.clones(ctx, repo).JobClone(ctx, JobCloneRequest{ExecutionID: step.AttemptID, TaskID: card, Repo: repo, Ref: pr.HeadSHA,
		FreshBranch: local[number], Own: true, Slot: SlotReviewer})
	if err != nil {
		return nil, fmt.Errorf("cloning %s at the head of #%d: %w", repo, number, err)
	}
	run := reviewRun{RunID: step.RunID, StepID: step.StepID, AttemptID: step.AttemptID, Repo: repo, PR: number, Branch: clone.Branch,
		CloneID: clone.ID, Dir: clone.Path, LinkedTask: linked, AuthorTask: author, Scope: scope, SlotTask: card}
	if len(prs) > 1 {
		// One branch of the clone per layer, each put at its head by
		// Checkout before every pass.
		for _, p := range prs {
			branch := local[p.Number]
			if p.Number == number {
				branch = clone.Branch
			}
			run.Stack = append(run.Stack, reviewRunPR{Number: p.Number, Branch: branch})
		}
		if err := c.engine.db.RetitleWorkflowRun(ctx, step.RunID, "Review loop on "+reviewStackName(repo, run.numbers())); err != nil {
			log.Printf("review passes: naming run %s after its stack: %v", step.RunID, err)
		}
	}
	// The loop and its record, which names this attempt, are written in
	// one transaction, so a holder that exits here leaves the step to open
	// again.
	open := reviewRunOpen(step.TaskID, run, settings, prs)
	if len(in.PRs) > 0 {
		open.Loop.SubjectPR = 0 // a list, not one pull request and its stack
	}
	open.Loop.MaxReentries, open.Loop.Ready, open.Loop.Steward = in.MaxReentries, in.Ready, in.Steward
	open.Loop.Brief, open.Loop.HumanGate = in.Brief, in.HumanGate
	open.Loop.FreezePreset(frozenReviewPreset(preset))
	_, created, err := c.engine.Open(ctx, open)
	if err == nil && !created {
		err = fmt.Errorf("run %s's step %s has opened its review loop already", run.RunID, run.StepID)
	}
	if err != nil {
		c.removeClone(ctx, &run)
		return nil, err
	}
	// An eval's trial records the preset its loop runs (LEG-1086). The
	// loop holds it too, so a failed write is only logged.
	if err := c.engine.db.SetEvalTrialReviewPreset(ctx, step.RunID, preset.Name, preset.Digest()); err != nil {
		log.Printf("review passes: recording run %s's review preset on its trial: %v", step.RunID, err)
	}
	return c.sameToolWarning(ctx, author, settings), nil
}

// reviewerCard is the card a new loop's reviewer and briefer run on (its
// reviewer and briefer slots, LEG-774): the work's own card, its author's
// else the board task its pull requests are linked to, unless no agent can
// start there (gone, or away on a worker) or another open loop's agents run
// there; else the run's own task, host.
func (c *ReviewRunCaller) reviewerCard(ctx context.Context, host, author, linked string) string {
	card := author
	if card == "" {
		card = linked
	}
	if card == "" || card == host {
		return host
	}
	if _, err := c.engine.db.GetTask(ctx, card); err != nil {
		return host
	}
	if RefuseAway(ctx, c.engine.db, card) != nil {
		return host
	}
	if free, err := c.engine.db.ReviewSlotFree(ctx, card); err != nil || !free {
		// codeeval-ignore lost-errors/log-and-continue: falling back to the run's own task is the safe choice: the reviewer still starts, on host
		if err != nil {
			log.Printf("review passes: whether %s's reviewer slot is free: %v", card, err)
		}
		return host
	}
	return card
}

// earlierLoop is the loop an earlier attempt of the step opened, which a
// Retry resumes; nil when there is none.
func (c *ReviewRunCaller) earlierLoop(ctx context.Context, step ResolvedWorkflowStep) *reviewRun {
	run, err := c.run(ctx, step.TaskID)
	if err != nil || run.closed || run.RunID != step.RunID || run.StepID != step.StepID || run.AttemptID == step.AttemptID {
		return nil
	}
	return run
}

// adopt resumes, for a retried step, the loop its failed attempt opened:
// the same passes, findings, rulings and items, on the same pull requests,
// in a fresh clone. A pass that was in flight is pinned again under its
// number. What open refuses for another loop's pull requests or author, it
// refuses here too: the failed step held neither.
func (c *ReviewRunCaller) adopt(ctx context.Context, step ResolvedWorkflowStep, run *reviewRun) error {
	if !c.engine.config().Enabled {
		return errors.New("review passes are off on this Legato: turn on review_passes, with a reviewer App credential, to run a review loop")
	}
	if _, trial := TrialReviewRun(run.Repo); (c.opts.GitHub == nil && !trial) || c.opts.Clones == nil {
		return errors.New("review loops are not wired on this Legato")
	}
	for _, number := range run.numbers() {
		if active := c.engine.heldLoopOn(ctx, run.Repo, number, step.TaskID); active != nil {
			return active
		}
	}
	if run.AuthorTask != "" {
		if other := c.authoredLoop(ctx, run.AuthorTask); other != nil {
			return other
		}
	}
	pr, state, err := c.github(ctx, run.Repo).PullRequest(ctx, run.Repo, run.PR)
	if err != nil {
		return fmt.Errorf("reading pull request #%d of %s: %w", run.PR, run.Repo, err)
	}
	if state != "open" {
		return fmt.Errorf("pull request #%d of %s is %s: a review loop needs an open pull request", run.PR, run.Repo, state)
	}
	for _, number := range run.numbers() {
		if err := c.clones(ctx, run.Repo).PullHead(ctx, run.Repo, number); err != nil {
			return fmt.Errorf("fetching the head of #%d: %w", number, err)
		}
	}
	// The loop first (its reviewer stopped, a pass in flight set aside),
	// then the record that makes it this attempt's: a crash between them
	// leaves the step waiting to open, and the next tick adopts the loop
	// again.
	if err := c.engine.holdForRetry(ctx, step.TaskID); err != nil {
		return err
	}
	c.removeClone(ctx, run) // a failure that left it
	clone, err := c.clones(ctx, run.Repo).JobClone(ctx, JobCloneRequest{ExecutionID: step.AttemptID, TaskID: run.SlotTask, Repo: run.Repo, Ref: pr.HeadSHA,
		FreshBranch: run.Branch, Own: true, Slot: SlotReviewer})
	if err != nil {
		return fmt.Errorf("cloning %s at the head of #%d: %w", run.Repo, run.PR, err)
	}
	for i := range run.Stack {
		if run.Stack[i].Number == run.PR {
			run.Stack[i].Branch = clone.Branch
		}
	}
	run.AttemptID, run.CloneID, run.Dir, run.Branch = step.AttemptID, clone.ID, clone.Path, clone.Branch
	if err := saveReviewRun(ctx, c.engine.db, step.TaskID, run); err != nil {
		c.removeClone(ctx, run)
		return err
	}
	c.Changed(step.TaskID)
	return nil
}

// FailStep keeps a failed step's loop for Retry (spec LEG-559 D1): the
// reviewer stops and a pass in flight is set aside, but the loop keeps
// where it stood, its passes, findings and items. The clone goes; Retry
// makes another.
func (c *ReviewRunCaller) FailStep(ctx context.Context, attempt store.WorkflowStepAttempt) error {
	run := c.opened(ctx, attempt)
	if run == nil {
		return nil // it never opened: there is no loop to keep
	}
	if err := c.engine.holdForRetry(ctx, attempt.TaskID); err != nil {
		return err
	}
	c.removeClone(ctx, run)
	run.CloneID, run.Dir = 0, ""
	return saveReviewRun(ctx, c.engine.db, attempt.TaskID, run)
}

// holdForRetry stops a loop's reviewer and keeps the loop for a Retry
// (HoldHandoffReviewForRetry).
func (s *ReviewPassService) holdForRetry(ctx context.Context, taskID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.opts.Agents != nil {
		s.killReviewers(ctx, s.reviewerTask(ctx, taskID), taskID)
	}
	changed, err := s.db.HoldHandoffReviewForRetry(ctx, taskID, "the workflow step failed before the pass was posted", s.now())
	if err != nil {
		return err
	}
	s.setWaiting(taskID, "")
	if changed {
		s.changed(taskID)
	}
	return nil
}

// Cancel ends a cancelled run's loop: the reviewer stops, nothing more is
// posted, and the clone goes. The loop ends in the store first, whatever
// its phase, so a post or an answer under way in a tick finds it ended at
// its next check before a GitHub write (mayWrite); StopReview then waits
// for that tick.
func (c *ReviewRunCaller) Cancel(ctx context.Context, attempt store.WorkflowStepAttempt) error {
	if c.opened(ctx, attempt) == nil {
		return nil // it never opened: there is no loop to end
	}
	// codeeval-ignore lost-errors/log-and-continue: the run's cancel goes on; closeEnded, at the start of each tick, closes an open loop whose run ended cancelled
	if err := c.engine.endLoop(ctx, attempt.TaskID, ReviewOutcomeCancelled); err != nil {
		log.Printf("review passes: ending the loop of %s: %v", attempt.TaskID, err)
	}
	c.engine.StopReview(ctx, attempt.TaskID)
	// codeeval-ignore lost-errors/log-and-continue: as above: closeEnded closes the loop of a cancelled run on the next tick
	if err := c.engine.endLoop(ctx, attempt.TaskID, ReviewOutcomeCancelled); err != nil {
		log.Printf("review passes: ending the loop of %s: %v", attempt.TaskID, err)
	}
	if run, err := c.run(ctx, attempt.TaskID); err == nil {
		c.removeClone(ctx, run)
	}
	return nil
}

// settings are a run's loop settings: this Legato's review-pass settings,
// with the step's max_passes, reviewer (an agent tool, or tool:tier) and
// skill on them when they are set. A reviewer or a skill this Legato does
// not offer is refused with its code.
func (c *ReviewRunCaller) settings(cfg ReviewPassConfig, in reviewOpenInput) (ReviewPassSettings, error) {
	var o ReviewPassOverride
	o.MaxPasses = in.MaxPasses
	if in.Reviewer != "" {
		o.Agent, o.Tier, _ = strings.Cut(in.Reviewer, ":")
	}
	if v := in.ReviewerVariant; v != nil {
		// An eval's variant sets the reviewer, over the step's.
		o.Agent, o.Tier, o.Model, o.Account = v.Agent, v.Tier, v.Model, v.Account
	}
	if o.MaxPasses == 0 && o.Agent == "" && o.Tier == "" && o.Model == "" && o.Account == "" && in.Skill == "" {
		settings := cfg.Defaults
		settings.ReviewerOverride = &ReviewPassOverride{}
		return settings, nil
	}
	settings, err := c.engine.variantOverride(o)
	if err != nil && (o.Agent != "" || o.Tier != "") {
		message := err.Error()
		if c.engine.opts.Advert != nil {
			if advert := c.engine.opts.Advert(); advert != nil {
				var names []string
				for _, a := range advert.Adapters {
					names = append(names, a.Name)
				}
				message = fmt.Sprintf("%v; this Legato's reviewers: %s", err, strings.Join(names, ", "))
			}
		}
		return ReviewPassSettings{}, reviewRefused(ReviewRefusalReviewerNotAdvertised, "%s", message)
	}
	if err != nil {
		return ReviewPassSettings{}, err
	}
	if in.Skill != "" {
		o.Skill = in.Skill
		if settings, err = c.engine.variantOverride(o); err != nil {
			return ReviewPassSettings{}, reviewRefused(ReviewRefusalSkillNotAdvertised, "%v", err)
		}
	}
	return settings, nil
}

// sameToolWarning warns when the reviewer runs the agent tool the author's
// agent last ran: its review is not independent by model (spec LEG-559
// story 28). A warning, never a refusal.
func (c *ReviewRunCaller) sameToolWarning(ctx context.Context, author string, settings ReviewPassSettings) []string {
	if author == "" || settings.Agent == "" {
		return nil
	}
	last, err := c.engine.db.LatestAgentSessionForTask(ctx, author)
	if err != nil || last == nil || last.AgentKind != settings.Agent {
		return nil
	}
	warning := fmt.Sprintf("the reviewer runs %s, the tool %s's agent authored with: pick another tool or model for an independent review", settings.Agent, author)
	log.Printf("review passes: %s", warning)
	return []string{warning}
}

// linkedTask is the board task the pull request belongs to, or ""
// (linkedPRTask).
func (c *ReviewRunCaller) linkedTask(ctx context.Context, repo string, number int, branch string) string {
	return linkedPRTask(ctx, c.engine.db, c.opts.Owners, repo, number, branch)
}

// loopClosed removes a closed run loop's clone (Close's side effect).
func (c *ReviewRunCaller) loopClosed(ctx context.Context, loop *store.ReviewLoop) {
	if loop.OwnerKind != store.ReviewLoopOwnerRun || c.opts.Clones == nil {
		return
	}
	c.removeClone(ctx, &reviewRun{Repo: loop.Repo, PR: loop.SubjectPR, CloneID: loop.CloneID, Dir: loop.CloneDir})
}

func (c *ReviewRunCaller) removeClone(ctx context.Context, run *reviewRun) {
	if _, trial := TrialReviewRun(run.Repo); trial {
		// A trial's reviewer clone has no row: its folder goes.
		if err := removeTrialClone(c.opts.EvalScratch, run.Dir); err != nil {
			log.Printf("review passes: removing the trial clone of %s#%d: %v", run.Repo, run.PR, err)
		}
		return
	}
	if run.CloneID == 0 {
		return
	}
	if err := c.opts.Clones.RemoveJobClone(ctx, run.CloneID); err != nil && !errors.Is(err, store.ErrNotFound) {
		log.Printf("review passes: removing the clone of %s#%d: %v", run.Repo, run.PR, err)
	}
}

func reviewRunBranch(number int) string { return fmt.Sprintf("legato-review/pr-%d", number) }

// reviewRunBranches names the branch of the reviewer's clone each pull
// request is checked out on: its head branch on GitHub, so git status says
// which pull request is under review, or legato-review/pr-<n> when the head
// is in a fork, or its name is its base's or another layer's.
func reviewRunBranches(repo string, prs []ReviewGitHubPR) map[int]string {
	out := map[int]string{}
	heads := map[string]bool{}
	for _, p := range prs {
		heads[p.Branch] = true
	}
	used := map[string]bool{} // the stack's bases that are no layer's head
	for _, p := range prs {
		if !heads[p.Base] {
			used[p.Base] = true
		}
	}
	for _, p := range prs {
		branch := p.Branch
		fork := p.HeadRepo != "" && !strings.EqualFold(p.HeadRepo, repo)
		if branch == "" || fork || used[branch] || !stackgraph.ValidBranchName(branch) {
			branch = reviewRunBranch(p.Number)
		}
		used[branch] = true
		out[p.Number] = branch
	}
	return out
}

// Loops are the runs whose review step waits on its loop.
func (c *ReviewRunCaller) Loops(ctx context.Context) ([]ReviewLoop, error) {
	if c.workflows == nil {
		return nil, nil
	}
	attempts, err := c.workflows.WaitingAttempts(ctx, ReviewPassesStepType)
	if err != nil {
		return nil, err
	}
	var out []ReviewLoop
	for _, attempt := range attempts {
		if run := c.opened(ctx, attempt); run == nil || run.closed {
			continue // waiting to open (OpenWaiting), or closed already
		}
		if l, ok := c.Loop(ctx, attempt.TaskID); ok {
			out = append(out, l)
		}
	}
	return append(out, c.stepLoops(ctx)...), nil
}

// Loop is a run task's loop: the person who owns the branch is its author,
// and only findings count.
func (c *ReviewRunCaller) Loop(ctx context.Context, taskID string) (ReviewLoop, bool) {
	run, err := c.run(ctx, taskID)
	if err != nil || run.handoff {
		return ReviewLoop{}, false // a handoff's loop is the handoff caller's
	}
	// An agent author handles failing checks (LEG-305), and counted
	// comments and reviews from pass 1 (spec LEG-559 § The steward,
	// reversing LEG-255 for agent-authored run loops only); a person's
	// loop is findings only (LEG-255).
	agent := run.AuthorTask != ""
	return ReviewLoop{TaskID: taskID, Repo: run.Repo, PR: run.PR, PRs: run.numbers(), AuthorTaskID: run.AuthorTask, CountChecks: agent, CountComments: agent,
		Name: "run " + run.RunID, Link: "/workflows/runs/" + run.RunID, Owner: store.HandoffReviewOwner{AttemptID: run.AttemptID}}, true
}

// Checkout puts each of the run's pull requests still open at its head on
// GitHub now, on its branch of the clone, bottom of the stack first (so
// HEAD ends at the top), and names them; none open leaves nothing to
// review.
func (c *ReviewRunCaller) Checkout(ctx context.Context, l ReviewLoop) (string, []ReviewGitHubPR, error) {
	run, err := c.run(ctx, l.TaskID)
	if err != nil {
		return "", nil, &ReviewCheckoutError{Err: err}
	}
	branches := map[int]string{}
	for _, p := range run.prs() {
		branches[p.Number] = p.Branch
	}
	open, err := c.openRunPRs(ctx, run)
	if err != nil {
		return "", nil, err
	}
	for i, pr := range open {
		if err := c.clones(ctx, run.Repo).PullHead(ctx, run.Repo, pr.Number); err != nil {
			return "", nil, err
		}
		if err := c.clones(ctx, run.Repo).Reset(ctx, run.Dir, branches[pr.Number], pr.HeadSHA); err != nil {
			return "", nil, &ReviewCheckoutError{Err: err}
		}
		open[i].LocalBranch = branches[pr.Number]
	}
	return run.Dir, open, nil
}

// PreviewCheckout is Checkout for the scope preview (LEG-1078): the run's
// clone and its pull requests still open, each named with its branch of
// the clone, with every head fetched into the repository's cache (whose
// objects the clone borrows) but no branch of the clone moved: a reviewer
// may be reading it.
func (c *ReviewRunCaller) PreviewCheckout(ctx context.Context, l ReviewLoop) (string, []ReviewGitHubPR, error) {
	run, err := c.run(ctx, l.TaskID)
	if err != nil {
		return "", nil, &ReviewCheckoutError{Err: err}
	}
	branches := map[int]string{}
	for _, p := range run.prs() {
		branches[p.Number] = p.Branch
	}
	open, err := c.openRunPRs(ctx, run)
	if err != nil {
		return "", nil, err
	}
	for i, pr := range open {
		if err := c.clones(ctx, run.Repo).PullHead(ctx, run.Repo, pr.Number); err != nil {
			return "", nil, err
		}
		open[i].LocalBranch = branches[pr.Number]
	}
	return run.Dir, open, nil
}

// OpenPRs are the run's pull requests still open.
func (c *ReviewRunCaller) OpenPRs(ctx context.Context, l ReviewLoop) ([]ReviewGitHubPR, error) {
	run, err := c.run(ctx, l.TaskID)
	if err != nil {
		return nil, err
	}
	return c.openRunPRs(ctx, run)
}

// AuthorDone says the branch's owner has finished a round: the pull
// request's head moved past the last pass's and stayed still for the quiet
// time, or someone replied in a blocking finding's thread (a dispute, which
// the next pass rules on). A pull request merged or closed ends the loop as
// closed. There is no timeout.
func (c *ReviewRunCaller) AuthorDone(ctx context.Context, l ReviewLoop) bool {
	run, err := c.run(ctx, l.TaskID)
	if err != nil {
		return false
	}
	if _, trial := TrialReviewRun(l.Repo); trial {
		return c.trialAuthorDone(ctx, l, run)
	}
	c.noteAuthor(ctx, l.TaskID, run)
	open, polls, watched, ok := c.roundPRs(ctx, l, run)
	if !ok {
		return false
	}
	if len(open) == 0 {
		c.finish(ctx, l.TaskID, c.closedOutcome(ctx, l.TaskID))
		return false
	}
	pushed := moved(open, c.pinnedHeads(ctx, l.TaskID))
	now := c.engine.opts.Now()
	disputed := false
	if watched {
		// The watch read the threads already, at no cost: replies to
		// blocking findings answer them whether or not a head moved, so
		// the answers the next pass waits for are there.
		disputed = c.disputed(ctx, l, run, open, polls)
	}
	if l.AuthorTaskID != "" && c.agentDone(ctx, l, pushed) {
		return true
	}
	if pushed {
		if heads := headsKey(open); heads != run.SeenHead {
			// A push, or another one to any layer (a restack moves
			// several): the quiet time starts again.
			run.SeenHead, run.SeenAt = heads, now.UTC().Format(time.RFC3339)
			_ = saveReviewRun(ctx, c.engine.db, l.TaskID, run)
			return false
		}
		seen, err := time.Parse(time.RFC3339, run.SeenAt)
		return err == nil && now.Sub(seen) >= c.engine.config().QuietTime
	}
	return disputed || c.disputed(ctx, l, run, open, polls)
}

// roundPRs are the open pull requests an author's round is read from: a
// stewarding loop's from its newest watch read, with the comments the
// watch read (watched), else GitHub's now. ok is false when there is
// nothing to read yet: no watch read, or GitHub did not answer.
func (c *ReviewRunCaller) roundPRs(ctx context.Context, l ReviewLoop, run *reviewRun) (open []ReviewGitHubPR, polls map[int]CommentPoll, watched, ok bool) {
	open, polls, watched = c.watchedPRs(ctx, l)
	if watched {
		return open, polls, true, open != nil // nil: no watch read yet, the next one tells
	}
	open, err := c.openRunPRs(ctx, run)
	if err != nil {
		return nil, nil, false, false // GitHub may answer next time
	}
	return open, nil, false, true
}

// closedOutcome is how a loop whose pull requests are no longer open
// ends: merged when every one merged, else closed. The steward's fresh
// watch says first; else each layer is read from GitHub, else from the one
// cache (LEG-787: a merged stack ended closed when only a watch could say
// merged).
func (c *ReviewRunCaller) closedOutcome(ctx context.Context, taskID string) string {
	if rec := c.engine.stewardRecord(ctx, taskID); rec != nil {
		if w, ok := c.engine.freshWatch(rec.ID); ok && watchEnd(w) == ReviewStageMerged {
			return ReviewOutcomeMerged
		}
	}
	rec, err := c.engine.db.CurrentReviewLoop(ctx, taskID)
	if err != nil || rec == nil {
		return ReviewOutcomeClosed
	}
	layers, err := c.engine.db.ListReviewLoopPRs(ctx, rec.ID)
	if err != nil || len(layers) == 0 {
		return ReviewOutcomeClosed
	}
	cached := layerStatusViews(ctx, c.engine.db, rec.Repo, layers)
	for _, layer := range layers {
		if c.layerState(ctx, rec.Repo, layer, cached[layer.Number]) != "merged" {
			return ReviewOutcomeClosed
		}
	}
	return ReviewOutcomeMerged
}

// layerState is where a loop's pull request stands: GitHub's answer now,
// else the cache's (cached, nil for none), else the loop's record.
func (c *ReviewRunCaller) layerState(ctx context.Context, repo string, layer store.ReviewLoopPR, cached *PRStatus) string {
	if gh := c.github(ctx, repo); gh != nil {
		if _, read, err := gh.PullRequest(ctx, repo, layer.Number); err == nil {
			return read
		}
	}
	if cached != nil {
		return cached.State
	}
	return layer.State
}

// watchedPRs are a stewarding loop's open pull requests and their comments
// as its newest watch read found them (spec LEG-559 C7: while the steward
// watches, GitHub is read only through the watch, one token per loop per
// tick, at the watch's cadence). watched is false for a loop no steward
// watches; open is nil while it has no good read yet.
func (c *ReviewRunCaller) watchedPRs(ctx context.Context, l ReviewLoop) (open []ReviewGitHubPR, polls map[int]CommentPoll, watched bool) {
	rec := c.engine.stewardRecord(ctx, l.TaskID)
	if rec == nil {
		return nil, nil, false
	}
	w, ok := c.engine.freshWatch(rec.ID)
	if !ok {
		return nil, nil, true
	}
	authors := map[int]string{}
	if layers, err := c.engine.db.ListReviewLoopPRs(ctx, rec.ID); err == nil {
		for _, layer := range layers {
			authors[layer.Number] = layer.Author
		}
	}
	open = []ReviewGitHubPR{}
	for _, layer := range w.Layers {
		if layer.State == "open" {
			open = append(open, ReviewGitHubPR{Number: layer.Number, Branch: layer.HeadBranch, Base: layer.BaseBranch,
				HeadSHA: layer.HeadSHA, Author: authors[layer.Number]})
		}
	}
	return open, w.Comments, true
}

// agentDone says an agent author finished its round: idle, every finding
// that needs an answer answered, and it pushed or disputed one. While the
// steward watches, only blocking findings wait for answers: a re-entry's
// pass never waits for checks or comments.
func (c *ReviewRunCaller) agentDone(ctx context.Context, l ReviewLoop, pushed bool) bool {
	if !c.engine.authorIdle(ctx, l.AuthorTaskID) {
		return false
	}
	loop, err := c.engine.db.GetHandoffReview(ctx, l.TaskID)
	if err != nil || loop == nil || loop.DeliveredPass < loop.Pass {
		return false
	}
	items, err := currentItems(ctx, c.engine.db, loop)
	if err != nil {
		return false
	}
	if c.engine.stewardRecord(ctx, l.TaskID) != nil {
		return stewardRoundDone(items, pushed)
	}
	return reviewRoundDone(items, pushed)
}

// stewardRoundDone says a round of a loop the steward watches is done:
// every blocking finding answered, and a push or one of them disputed.
// Nothing else waits for an answer.
func stewardRoundDone(items []store.HandoffReviewItem, pushed bool) bool {
	disputed := false
	for _, item := range items {
		if !mustAnswer(item.Kind) {
			continue
		}
		if item.Answer == "" {
			return false
		}
		disputed = disputed || item.Answer == AnswerReplied
	}
	return pushed || disputed
}

// reviewRoundDone says a round is done: every item but a nit answered, and
// a push, a blocking finding disputed, or only failing checks each
// answered by a reply.
func reviewRoundDone(items []store.HandoffReviewItem, pushed bool) bool {
	disputed := false
	// Only failing checks, each answered by a reply: nothing to review
	// again, and the loop can end.
	checksSettled, checks := true, 0
	for _, item := range items {
		if item.Kind == ItemCheck {
			checks++
		}
		if item.Kind != ItemNit && item.Answer == "" {
			return false
		}
		disputed = disputed || (mustAnswer(item.Kind) && item.Answer == AnswerReplied)
		repliedCheck := item.Kind == ItemCheck && item.Answer == AnswerReplied
		checksSettled = checksSettled && (item.Kind == ItemNit || repliedCheck)
	}
	return pushed || disputed || (checksSettled && checks > 0)
}

// disputed reads the pull request's threads, and takes a reply in the thread
// of an open blocking finding as its author's answer to it (a dispute, which
// the next pass rules on). Only a reply that may dispute counts (D7, X2):
// from the pull request's author, an OWNER, MEMBER or COLLABORATOR, or a
// counted bot, never Legato's own (by who posted it, never by a marker in
// its text), and made after the pass that raised the finding or raised it
// again: after Legato's last comment in the thread
// (the finding, or its "still open" ruling), and not before that pass
// started by GitHub's clock.
func (c *ReviewRunCaller) disputed(ctx context.Context, l ReviewLoop, run *reviewRun, open []ReviewGitHubPR, watched map[int]CommentPoll) bool {
	loop, err := c.engine.db.GetHandoffReview(ctx, l.TaskID)
	if err != nil || loop == nil {
		return false
	}
	items, err := currentItems(ctx, c.engine.db, loop)
	if err != nil {
		return false
	}
	threads := map[int64]store.HandoffReviewItem{}
	for _, item := range items {
		if item.Kind == ItemBlocking && item.ThreadCommentID != 0 && item.Answer == "" {
			threads[item.ThreadCommentID] = item
		}
	}
	if len(threads) == 0 {
		return false
	}
	var poll CommentPoll
	authors := map[int]string{}
	for _, pr := range open {
		got, ok := watched[pr.Number]
		if watched == nil {
			var err error
			if got, err = c.engine.github(ctx, run.Repo).PollComments(ctx, run.Repo, pr.Number, storePollPages{db: c.engine.db, taskID: l.TaskID, pr: pr.Number}); err != nil {
				return false
			}
		} else if !ok {
			continue // not read yet: the next watch reads it
		}
		poll.Comments = append(poll.Comments, got.Comments...)
		authors[pr.Number] = pr.Author
	}
	// Legato is known by who posted: the authors of the threads' roots,
	// which are the findings' comments whose IDs Legato recorded when it
	// posted them, and its Apps' logins (learned posting, or configured).
	// Never by a marker in a comment's text, which anyone can write.
	legato := c.engine.legatoLogins(ctx)
	for _, comment := range poll.Comments {
		if _, ok := threads[comment.ID]; ok && comment.Kind == "inline" && comment.ThreadRoot == comment.ID {
			legato = append(legato, comment.Author)
		}
	}
	isLegato := func(comment PRComment) bool { return anyLogin(legato, comment.Author) }
	// The newest of Legato's comments in each thread: a reply before it
	// came before the finding was last raised.
	raised := map[int64]int64{}
	for root := range threads {
		raised[root] = root
	}
	for _, comment := range poll.Comments {
		if _, ok := threads[comment.ThreadRoot]; ok && comment.Kind == "inline" && isLegato(comment) && comment.ID > raised[comment.ThreadRoot] {
			raised[comment.ThreadRoot] = comment.ID
		}
	}
	seen := map[int64]bool{}
	for _, id := range run.Replies {
		seen[id] = true
	}
	answered := false
	for _, comment := range poll.Comments {
		item, ok := threads[comment.ThreadRoot]
		if comment.Kind != "inline" || !ok || comment.ID == comment.ThreadRoot || seen[comment.ID] || isLegato(comment) {
			continue
		}
		if !c.mayDispute(comment, authors[item.PR]) || comment.ID <= raised[comment.ThreadRoot] || c.beforePass(ctx, l.TaskID, item.Pass, comment) {
			continue
		}
		note := strings.TrimSpace(comment.Body)
		if note == "" {
			continue
		}
		at := c.engine.opts.Now().UTC().Format(time.RFC3339)
		if err := c.engine.db.AnswerHandoffReviewItem(ctx, l.TaskID, item.ID, AnswerReplied, comment.Author+" replied on GitHub: "+note, at); err != nil {
			continue
		}
		// It is on GitHub already: nothing to post as the author App.
		_ = c.engine.db.MarkHandoffReviewItemPosted(ctx, l.TaskID, item.ID)
		run.Replies = append(run.Replies, comment.ID)
		delete(threads, comment.ThreadRoot)
		answered = true
	}
	if answered {
		_ = saveReviewRun(ctx, c.engine.db, l.TaskID, run)
	}
	return answered
}

// mayDispute says whether a comment's author may dispute a finding on a
// pull request whose author is prAuthor: that author (whatever its
// association), a repository insider, or a counted bot. A stranger's reply
// is no dispute, so an outsider cannot force passes or put text in front
// of the reviewer.
func (c *ReviewRunCaller) mayDispute(comment PRComment, prAuthor string) bool {
	return sameLogin(comment.Author, prAuthor) || insideRepository(comment.Association) || c.engine.countedBot(comment.Author)
}

// beforePass says whether GitHub dates a comment before the pass that
// raised its finding started: the guard when the ruling that raised it
// again is not in the thread (its post failed). Unknown either way is not
// before.
func (c *ReviewRunCaller) beforePass(ctx context.Context, taskID string, pass int, comment PRComment) bool {
	if comment.CreatedAt.IsZero() {
		return false
	}
	p, err := c.engine.db.GetHandoffReviewPass(ctx, taskID, pass)
	if err != nil || p == nil {
		return false
	}
	started, err := time.Parse(time.RFC3339, p.StartedAt)
	return err == nil && comment.CreatedAt.Before(started)
}

// Pushed says whether a pull request's head on GitHub moved past the head
// the last pass pinned.
func (c *ReviewRunCaller) Pushed(ctx context.Context, l ReviewLoop, pinned []store.HandoffReviewPR) (bool, error) {
	run, err := c.run(ctx, l.TaskID)
	if err != nil {
		return false, err
	}
	open, err := c.openRunPRs(ctx, run)
	if err != nil {
		return false, err
	}
	heads := map[int]string{}
	for _, pr := range open {
		heads[pr.Number] = pr.HeadSHA
	}
	for _, p := range pinned {
		if head, ok := heads[p.Number]; ok && head != p.HeadSHA {
			return true, nil
		}
	}
	return false, nil
}

// AnotherPass starts the next pass of a run's review step now: Run another
// pass, on the step's loop by its ID (the engine's AnotherPassOn). The step
// is the old inline one, or the review loop step that waits on the run's
// loop, or the loop step it is in. Refused unless the loop waits for its
// author or is stuck.
func (c *ReviewRunCaller) AnotherPass(ctx context.Context, runID, stepID string) error {
	if c.workflows == nil {
		return ErrReviewNotWaiting
	}
	id, err := c.inlineLoopID(ctx, runID, stepID)
	if err == nil && id == "" {
		id, err = c.stepLoopID(ctx, runID, stepID)
	}
	if err != nil {
		return err
	}
	if id == "" {
		return ErrReviewNotWaiting
	}
	return c.engine.AnotherPassOn(ctx, id)
}

// inlineLoopID is the loop of a run's waiting inline review step, "" for
// none.
func (c *ReviewRunCaller) inlineLoopID(ctx context.Context, runID, stepID string) (string, error) {
	attempts, err := c.workflows.WaitingAttempts(ctx, ReviewPassesStepType)
	if err != nil {
		return "", err
	}
	for _, attempt := range attempts {
		if attempt.RunID == runID && attempt.Path == stepID {
			return c.openedLoopID(ctx, attempt), nil
		}
	}
	return "", nil
}

// stepLoopID is the open loop a run's review loop steps wait on, when stepID
// is the step that waits or a loop step it is in; "" otherwise.
func (c *ReviewRunCaller) stepLoopID(ctx context.Context, runID, stepID string) (string, error) {
	waiting := waitingLoopStep(ctx, c.engine.db, runID)
	if waiting == "" || (waiting != stepID && !strings.HasPrefix(waiting, stepID+"/")) {
		return "", nil
	}
	open, err := c.engine.db.ListOpenReviewLoops(ctx)
	if err != nil {
		return "", err
	}
	for i := range open {
		if open[i].OwnerKind == store.ReviewLoopOwnerRun && open[i].RunID == runID {
			return open[i].ID, nil
		}
	}
	return "", nil
}

// openedLoopID is the ID of the loop an attempt opened, "" while it waits
// to open.
func (c *ReviewRunCaller) openedLoopID(ctx context.Context, attempt store.WorkflowStepAttempt) string {
	if c.opened(ctx, attempt) == nil {
		return ""
	}
	l, err := c.engine.db.CurrentReviewLoop(ctx, attempt.TaskID)
	if err != nil || l == nil {
		return ""
	}
	return l.ID
}

// The operator's actions on a run's loop by its ID (reviewLoopActor), which
// the engine's AnotherPassOn, MessageAuthorOn and EndOn reach: each acts
// only while the step that owns the loop waits on it.

func (c *ReviewRunCaller) ownsLoop(l *store.ReviewLoop) bool {
	return l.OwnerKind == store.ReviewLoopOwnerRun && !handoffBound(l)
}

// stepWaits says the step attempt that owns the loop waits on it (a failed
// step's loop, kept for Retry, takes no action).
func (c *ReviewRunCaller) stepWaits(ctx context.Context, l *store.ReviewLoop) bool {
	if c.workflows == nil {
		return false
	}
	if c.engine.db.ReviewLoopOpenedByStep(ctx, l.AttemptID) {
		// An open step's loop is its run's while the run runs.
		return c.runRunning(ctx, l.RunID)
	}
	attempts, err := c.workflows.WaitingAttempts(ctx, ReviewPassesStepType)
	if err != nil {
		return false
	}
	for _, attempt := range attempts {
		if attempt.ID == l.AttemptID && attempt.RunID == l.RunID {
			return true
		}
	}
	return false
}

func (c *ReviewRunCaller) anotherPassOn(ctx context.Context, l *store.ReviewLoop) error {
	if !c.stepWaits(ctx, l) {
		return ErrReviewNotWaiting
	}
	return c.anotherPass(ctx, l.HostTask)
}

func (c *ReviewRunCaller) messageAuthorOn(ctx context.Context, l *store.ReviewLoop, text string) error {
	if !c.stepWaits(ctx, l) {
		return ErrReviewNotWaiting
	}
	return c.messageAuthor(ctx, l.HostTask, text)
}

// endOn ends a stuck loop with outcome stuck, or a stewarding one with
// outcome ended (LEG-592): the step completes with its outputs, and the
// workflow goes on.
func (c *ReviewRunCaller) endOn(ctx context.Context, l *store.ReviewLoop) error {
	if !c.stepWaits(ctx, l) {
		return ErrReviewNotStuck
	}
	if stewarding(l) {
		c.finish(ctx, l.HostTask, ReviewOutcomeEnded)
		return nil
	}
	loop, err := c.engine.db.GetHandoffReview(ctx, l.HostTask)
	if err != nil || loop == nil || loop.Phase != ReviewPhaseStuck {
		return ErrReviewNotStuck
	}
	c.finish(ctx, l.HostTask, ReviewOutcomeStuck)
	return nil
}

// Stage ends the step when a clean pass is approved at GitHub's heads (the
// engine's Confirm), or when no open pull request is left to review.
func (c *ReviewRunCaller) Stage(ctx context.Context, l ReviewLoop, stage string) {
	switch stage {
	case ReviewStageClean:
		c.approved(ctx, l)
	case ReviewStageNone:
		// No pull request is left open: they merged or closed.
		c.finish(ctx, l.TaskID, c.closedOutcome(ctx, l.TaskID))
	case ReviewStageClosed:
		c.finish(ctx, l.TaskID, ReviewOutcomeClosed)
	case ReviewStageMerged:
		c.finish(ctx, l.TaskID, ReviewOutcomeMerged)
	}
}

// ResumeAuthor resumes an agent author that is not running from the
// conversation its main slot saved. Legato never starts a fresh one: with
// none saved, the loop goes stuck. A person cannot be resumed.
func (c *ReviewRunCaller) ResumeAuthor(ctx context.Context, l ReviewLoop) error {
	if l.AuthorTaskID == "" {
		return ErrCannotResumeAuthor
	}
	agents := c.engine.opts.Agents
	_ = agents.ReconcileSessions(ctx)
	if session, err := agents.GetAgentSession(ctx, l.AuthorTaskID); err == nil && session != nil {
		return nil
	}
	kind := ""
	if last, err := c.engine.db.LatestAgentSessionForTask(ctx, l.AuthorTaskID); err == nil && last != nil {
		kind = last.AgentKind
	}
	saved, err := agents.GetTaskResumeSessionInSlot(ctx, l.AuthorTaskID, store.SlotMain, kind)
	if err != nil {
		return fmt.Errorf("the author %s cannot be resumed: reading its saved conversation: %v", l.AuthorTaskID, err)
	}
	if saved == nil || saved.ID == "" {
		return fmt.Errorf("the author %s cannot be resumed: it has no saved conversation, and Legato starts no fresh author", l.AuthorTaskID)
	}
	opts := AgentSpawnOptions{Start: StartAuthorResume, AgentKind: kind, SessionPolicy: "resume", ResumeSessionID: saved.ID, ResumeStorageDir: saved.StorageDir, WorkingDir: saved.CWD}
	if err := agents.SpawnAgent(ctx, l.AuthorTaskID, 0, 0, opts); err != nil {
		return fmt.Errorf("the author %s cannot be resumed: %v", l.AuthorTaskID, err)
	}
	return nil
}

// Changed says the run changed, for its page.
func (c *ReviewRunCaller) Changed(taskID string) {
	if c.engine.opts.Bus == nil {
		return
	}
	if run, err := c.run(context.Background(), taskID); err == nil {
		c.engine.opts.Bus.Publish(events.Event{Type: events.EventWorkflowChanged, Payload: events.WorkflowChangedPayload{RunID: run.RunID, StepID: run.StepID, Kind: ReviewLoopChangedKind}, At: c.engine.opts.Now()})
	}
}

// Subject is what the reviewer reviews.
func (c *ReviewRunCaller) Subject() string { return "a pull request on GitHub" }

// finish ends a loop with its outcome: the step completes with its outputs,
// and the clone goes.
func (c *ReviewRunCaller) finish(ctx context.Context, taskID, outcome string) {
	run, err := c.run(ctx, taskID)
	if err != nil {
		log.Printf("review passes: ending %s: %v", taskID, err)
		return
	}
	if c.stepOwned(ctx, taskID) {
		c.finishStepLoop(ctx, taskID, outcome)
		return
	}
	if outcome != ReviewOutcomeApproved && c.engine.opts.Agents != nil {
		// Called inside a tick as well: stop the reviewer without the
		// engine's lock.
		c.engine.killReviewers(ctx, c.engine.reviewerTask(ctx, taskID), taskID)
	}
	// codeeval-ignore lost-errors/log-and-continue: the step completes with the outcome in its outputs; closeEnded closes a loop whose step ended on the next tick
	if err := c.engine.endLoop(ctx, taskID, outcome); err != nil {
		log.Printf("review passes: ending %s: %v", taskID, err)
	}
	outputs, err := c.outputs(ctx, taskID, run, outcome)
	if err != nil {
		log.Printf("review passes: the outputs of %s: %v", run.RunID, err)
		return
	}
	c.removeClone(ctx, run)
	if c.workflows == nil {
		return
	}
	if _, err := c.workflows.CompleteWaiting(ctx, run.RunID, run.StepID, run.AttemptID, outputs); err != nil && !errors.Is(err, store.ErrWorkflowStateConflict) {
		log.Printf("review passes: completing %s: %v", run.RunID, err)
	}
}

// outputs are the step's outputs: the outcome, the passes, the findings, the
// reviews posted, a Markdown summary and the linked board task.
func (c *ReviewRunCaller) outputs(ctx context.Context, taskID string, run *reviewRun, outcome string) (map[string]any, error) {
	block := c.engine.ReviewBlock(ctx, taskID)
	passes := 0
	if block != nil {
		passes = block.Pass
	}
	findings, err := c.engine.db.ListHandoffReviewFindings(ctx, taskID)
	if err != nil {
		return nil, err
	}
	posted := c.postedReviews(ctx, taskID, run, passes, outcome == ReviewOutcomeApproved)
	reviews := []map[string]any{}
	withheld := false
	for _, r := range posted {
		review := map[string]any{"pass": r.Pass, "pr": r.PR, "url": r.URL, "event": r.Event, "approved": r.Event == ReviewApprove}
		if r.ApprovalWithheld {
			withheld = true
			review["approval_withheld"], review["withheld_reason"] = true, r.WithheldReason
		}
		reviews = append(reviews, review)
	}
	summary := reviewRunSummary(run, outcome, passes, findings, posted)
	path := ""
	if c.opts.SummaryDir != "" {
		dir := filepath.Join(c.opts.SummaryDir, run.RunID)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		path = filepath.Join(dir, "review-summary.md")
		if err := os.WriteFile(path, []byte(summary), 0o600); err != nil {
			return nil, err
		}
	}
	return map[string]any{"outcome": outcome, "passes": passes, "findings": len(findings), "reviews": reviews,
		"approval_withheld": withheld, "summary_path": path, "linked_task": run.LinkedTask}, nil
}

// WithheldOutsideAuthor is why a clean pass's review of a pull request is
// a COMMENT and not an APPROVE: a person-authored loop's pull request
// whose author is outside the repository (ReviewOutsideAuthor).
const WithheldOutsideAuthor = "outside_author"

// postedReviews are the reviews a run's passes posted, oldest first. When
// the loop ended approved (its last pass clean), a COMMENT that pass
// posted on a person-authored loop is an approval withheld: a clean pass
// comments on such a loop's pull request only when its author is outside
// the repository (person-authored run loops count no checks, so nothing
// else leaves a clean pass's pull request unapproved).
func (c *ReviewRunCaller) postedReviews(ctx context.Context, taskID string, run *reviewRun, passes int, approved bool) []ReviewRunReview {
	var out []ReviewRunReview
	for pass := 1; pass <= passes; pass++ {
		prs, _ := c.engine.db.ListHandoffReviewPRs(ctx, taskID, pass)
		for _, pr := range prs {
			if pr.ReviewURL == "" {
				continue
			}
			review := ReviewRunReview{Pass: pass, PR: pr.Number, URL: pr.ReviewURL, Event: pr.Event}
			if approved && pass == passes && run.AuthorTask == "" && pr.Event == ReviewComment {
				review.ApprovalWithheld, review.WithheldReason = true, WithheldOutsideAuthor
			}
			out = append(out, review)
		}
	}
	return out
}

// reviewRunSummary is the loop in Markdown, for the linked task's note.
func reviewRunSummary(run *reviewRun, outcome string, passes int, findings []store.HandoffReviewFinding, reviews []ReviewRunReview) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Review loop on %s: %s after %d %s.\n", reviewStackName(run.Repo, run.numbers()), outcome, passes, plural(passes, "pass", "passes"))
	for _, r := range reviews {
		fmt.Fprintf(&b, "\n- Pass %d review: %s", r.Pass, r.URL)
		if r.ApprovalWithheld {
			fmt.Fprintf(&b, " (#%d commented, approval withheld: the author is outside the repository)", r.PR)
		}
	}
	blocking, open := 0, 0
	for _, f := range findings {
		if f.Severity == SeverityBlocking {
			blocking++
			if f.Status == "open" {
				open++
			}
		}
	}
	fmt.Fprintf(&b, "\n\n%d %s, %d blocking, %d still open.\n", len(findings), plural(len(findings), "finding", "findings"), blocking, open)
	return b.String()
}

// ReviewPhaseEnded is a loop that ended without a clean pass: closed with
// its pull request, or cancelled. Its reason is the outcome.
const ReviewPhaseEnded = "ended"

// endLoop closes a run's loop with its outcome, releasing its claims (an
// approved one is clean already; any other ends, its reason the outcome).
// Closing a closed loop changes nothing.
func (s *ReviewPassService) endLoop(ctx context.Context, taskID, outcome string) error {
	l, err := s.db.CurrentReviewLoop(ctx, taskID)
	if err != nil || l == nil || l.State != store.ReviewLoopOpenState {
		return err
	}
	_, err = s.Close(ctx, l.ID, outcome)
	return err
}

// ReviewPhaseOpening is a run's review step that waits for the review
// engine to open its loop: started, with no GitHub work done yet.
const ReviewPhaseOpening = "opening"

// reviewOpeningSummary is what a step waiting to open says of itself.
const reviewOpeningSummary = "Waiting for the review engine, which runs in the Legato that serves the broker"

// ReviewPassesStep is the github.pr.review_passes executor every workflow
// service registers. Starting it only writes the step, which waits; the
// review engine's tick in the Legato that serves the broker opens its loop
// (spec LEG-559 D9). So a process without the engine never fails the step:
// it waits for the holder. With the run caller attached (Attach), a start
// on a pull request another loop holds is refused at once.
type ReviewPassesStep struct {
	mu      sync.RWMutex
	caller  *ReviewRunCaller
	enabled func() bool
}

// NewReviewPassesStep is the step with no caller yet.
func NewReviewPassesStep() *ReviewPassesStep { return &ReviewPassesStep{} }

// SetEnabled gives the step review_passes.enabled as this process reads it:
// a start while it is off is refused, since no Legato on the data folder
// runs the engine then. Unset, every start waits.
func (s *ReviewPassesStep) SetEnabled(enabled func() bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enabled = enabled
}

// Attach runs the step on caller.
func (s *ReviewPassesStep) Attach(caller *ReviewRunCaller) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.caller = caller
}

func (s *ReviewPassesStep) current() *ReviewRunCaller {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.caller
}

func (s *ReviewPassesStep) Type() string { return ReviewPassesStepType }

func (s *ReviewPassesStep) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	s.mu.RLock()
	caller, enabled := s.caller, s.enabled
	s.mu.RUnlock()
	if enabled != nil && !enabled() {
		return WorkflowExecutionResult{}, errors.New("review passes are off on this Legato: turn on review_passes, with a reviewer App credential, to run a review loop")
	}
	if caller != nil {
		return caller.Start(ctx, step)
	}
	if _, _, err := reviewStepPR(step.With); err != nil {
		return WorkflowExecutionResult{}, err
	}
	// No engine here: the holder's tick opens it.
	return WorkflowExecutionResult{Status: WorkflowStepWaiting}, nil
}

// FailStep is the run caller's, once it is attached.
func (s *ReviewPassesStep) FailStep(ctx context.Context, attempt store.WorkflowStepAttempt) error {
	if caller := s.current(); caller != nil {
		return caller.FailStep(ctx, attempt)
	}
	return nil
}

func (s *ReviewPassesStep) Cancel(ctx context.Context, attempt store.WorkflowStepAttempt) error {
	if caller := s.current(); caller != nil {
		return caller.Cancel(ctx, attempt)
	}
	return nil
}

// ReviewRunDetails is where a run's review loop stands, as the run page
// shows it: its phase, the pass, a line ("Reviewing · pass 2", "Author
// fixing · 3 blocking", "Waiting for author · 3 blocking", "Approved" (or
// "Clean · approval withheld: …" for an outsider's pull request),
// "Stuck: …"), and every review posted. NeedsYou says the loop waits on the
// operator, as the step's attention does: stuck, or waiting for an author
// that will not move it alone.
type ReviewRunDetails struct {
	Phase        string            `json:"phase"`
	Pass         int               `json:"pass"`
	Summary      string            `json:"summary"`
	BlockingOpen int               `json:"blocking_open"`
	Reason       string            `json:"reason,omitempty"`
	NeedsYou     bool              `json:"needs_you"`
	Reviews      []ReviewRunReview `json:"reviews"`
	// ApprovalWithheld: the loop is clean, and a pull request got the
	// outside-author COMMENT in place of an APPROVE.
	ApprovalWithheld bool `json:"approval_withheld,omitempty"`
	// The loop on its record (LEG-594): its ID and outcome once closed, the
	// reviewer (tool, :tier) and its model, the findings counted, and each
	// layer as the record keeps it.
	LoopID        string               `json:"loop_id,omitempty"`
	Outcome       string               `json:"outcome,omitempty"`
	Reviewer      string               `json:"reviewer,omitempty"`
	ReviewerModel string               `json:"reviewer_model,omitempty"`
	Findings      *ReviewFindingCounts `json:"findings,omitempty"`
	Layers        []ReviewRunLayer     `json:"layers,omitempty"`
	// Steward is the steward's state while it watches, nil otherwise.
	Steward *ReviewStewardView `json:"steward,omitempty"`
	// ApprovalStands is "legato-reviews' approval at <sha> still stands"
	// while the steward is held or stuck at its watch.
	ApprovalStands string `json:"approval_stands,omitempty"`
	// Actions are what the step's loop takes now, by the waiting-step
	// action route: another_pass, message, end, stop_watching,
	// watch_again.
	Actions []string `json:"actions,omitempty"`
	// AuthorTask is the agent author's board task; AuthorLeftRunning says
	// its agent still runs after the loop went stuck and was ended, was
	// ended, cancelled, or its run failed (spec LEG-559: left running, with
	// Stop offered).
	AuthorTask        string `json:"author_task,omitempty"`
	AuthorLeftRunning bool   `json:"author_left_running,omitempty"`
	// AuthorAway is set while the loop waits for an author it could not
	// tell; Fixes are the newest things the reconciler did about the loop,
	// newest first (review_reconcile.go).
	AuthorAway *ReviewAuthorAway     `json:"author_away,omitempty"`
	Fixes      []store.ReviewLoopFix `json:"fixes,omitempty"`
	// Preset and PresetDigest are the review preset the loop froze, and
	// Passes its passes, first first, each with its digest and whether it
	// has a manifest and prompt to open (LEG-1076).
	Preset       string         `json:"preset,omitempty"`
	PresetDigest string         `json:"preset_digest,omitempty"`
	Passes       []ShippingPass `json:"passes,omitempty"`
	// ShadowReviews is how many shadow reviews ride the loop (LEG-1094):
	// the run page reads them beside its passes only when there are some.
	ShadowReviews int `json:"shadow_reviews,omitempty"`
}

// ReviewAuthorAway is since when a loop waits for its author to come back,
// and why it could not be told last.
type ReviewAuthorAway struct {
	Since string `json:"since"`
	Why   string `json:"why,omitempty"`
}

// reviewFixesShown is how many fixes a loop's run page and row carry.
const reviewFixesShown = 3

// ReviewFindingCounts are a loop's findings: all of them, the blocking
// ones, the nits, and the blocking ones still open.
type ReviewFindingCounts struct {
	Total    int `json:"total"`
	Blocking int `json:"blocking"`
	Nits     int `json:"nits"`
	Open     int `json:"open"`
}

// countFindings counts a loop's findings.
func countFindings(findings []store.ReviewLoopFinding) ReviewFindingCounts {
	counts := ReviewFindingCounts{Total: len(findings)}
	for _, f := range findings {
		switch f.Severity {
		case SeverityBlocking:
			counts.Blocking++
			if f.Status == "open" {
				counts.Open++
			}
		case SeverityNit:
			counts.Nits++
		}
	}
	return counts
}

// ReviewRunLayer is one pull request of a loop: its state (open, closed,
// merged), and where it stands as every surface says it (PRStatus).
type ReviewRunLayer struct {
	Number int    `json:"number"`
	URL    string `json:"url,omitempty"`
	Title  string `json:"title,omitempty"`
	State  string `json:"state,omitempty"`
	Draft  bool   `json:"draft"`
	// Status is the one verdict (LEG-725), not read yet before GitHub was.
	Status PRStatusView `json:"status"`
	// ChecksOnBase are the checks failing on this pull request that its
	// base fails too: noted, not the author's to fix (LEG-711).
	ChecksOnBase []string `json:"checks_on_base,omitempty"`
	// DraftedByLegato is when the loop last turned it into a draft for
	// review; DraftProblem why it could not (LEG-712).
	DraftedByLegato string `json:"drafted_by_legato,omitempty"`
	DraftProblem    string `json:"draft_problem,omitempty"`
}

// ReviewStewardView is a watching steward as the run page shows it: held,
// what last woke it and when, re-entries used of those allowed, and the
// idle deadline.
type ReviewStewardView struct {
	Held         bool   `json:"held"`
	LastWake     string `json:"last_wake,omitempty"`
	LastWakeAt   string `json:"last_wake_at,omitempty"`
	Reentries    int    `json:"reentries"`
	MaxReentries int    `json:"max_reentries"`
	IdleDeadline string `json:"idle_deadline,omitempty"`
}

// ReviewRunReview is one review a pass posted: its event as posted
// (APPROVE or COMMENT), and whether it is a clean pass's COMMENT in place
// of an approval, and why (WithheldOutsideAuthor).
type ReviewRunReview struct {
	Pass             int    `json:"pass"`
	PR               int    `json:"pr"`
	URL              string `json:"url"`
	Event            string `json:"event,omitempty"`
	ApprovalWithheld bool   `json:"approval_withheld,omitempty"`
	WithheldReason   string `json:"withheld_reason,omitempty"`
}

// Details is where the run task's loop stands; nil before it has one.
func (c *ReviewRunCaller) Details(ctx context.Context, attempt store.WorkflowStepAttempt) any {
	if attempt.Status == WorkflowStepWaiting && c.opened(ctx, attempt) == nil {
		return ReviewRunDetails{Phase: ReviewPhaseOpening, Summary: reviewOpeningSummary, Reviews: []ReviewRunReview{}}
	}
	return c.details(ctx, attempt.TaskID)
}

// details is where the loop a run task hosts stands; nil when it hosts none.
func (c *ReviewRunCaller) details(ctx context.Context, taskID string) any {
	attempt := store.WorkflowStepAttempt{TaskID: taskID}
	loop, err := c.engine.db.GetHandoffReview(ctx, attempt.TaskID)
	if err != nil || loop == nil {
		return nil
	}
	d := ReviewRunDetails{Phase: loop.Phase, Pass: loop.Pass, Reason: loop.Reason, Reviews: []ReviewRunReview{}}
	if block := c.engine.ReviewBlock(ctx, attempt.TaskID); block != nil {
		d.BlockingOpen = block.BlockingOpen
	}
	approved := confirmed(loop)
	if run, err := c.run(ctx, attempt.TaskID); err == nil {
		d.Reviews = append(d.Reviews, c.postedReviews(ctx, attempt.TaskID, run, loop.Pass, approved)...)
	}
	for _, r := range d.Reviews {
		d.ApprovalWithheld = d.ApprovalWithheld || r.ApprovalWithheld
	}
	switch loop.Phase {
	case ReviewPhaseReady, ReviewPhaseWaitingForReviewer:
		d.Phase, d.Summary = ReviewPhaseReviewing, fmt.Sprintf("Reviewing · pass %d", loop.Pass+1)
	case ReviewPhaseReviewing:
		d.Summary = fmt.Sprintf("Reviewing · pass %d", loop.Pass)
	case ReviewPhaseWaitingForAuthor:
		d.Summary = "Waiting for author"
		if run, err := c.run(ctx, attempt.TaskID); err == nil {
			state := c.authorState(ctx, run, loop)
			d.NeedsYou = c.authorNeedsYou(ctx, attempt.TaskID, run, state)
			switch state {
			case runAuthorFixing:
				d.Summary = "Author fixing"
			case runAuthorAway:
				d.Summary = authorAwaySummary
			}
		}
		if d.BlockingOpen > 0 {
			d.Summary += fmt.Sprintf(" · %d blocking", d.BlockingOpen)
		}
	case ReviewPhaseClean:
		if !approved && loop.Closed {
			// Closed clean before Confirm read GitHub's heads: it ended
			// otherwise (cancelled, closed), never approved.
			d.Phase, d.Summary = ReviewPhaseEnded, "Closed"
			if rec, err := c.engine.db.CurrentReviewLoop(ctx, attempt.TaskID); err == nil && rec != nil && rec.Outcome == ReviewOutcomeCancelled {
				d.Summary = "Cancelled"
			}
			break
		}
		if !approved {
			// Clean, and not approved until GitHub confirms the heads.
			d.Phase, d.Summary = ReviewPhaseReviewing, "Clean · waiting for GitHub to confirm the heads"
			if checks := c.engine.awaitedChecks(ctx, loop); len(checks) > 0 {
				// Held at a COMMENT for its checks: approved on GitHub once
				// they settle (LEG-1115).
				d.Summary = "Clean · waiting for check " + strings.Join(checks, ", ") + " before approving on GitHub"
			}
			break
		}
		d.Summary = "Approved"
		if d.ApprovalWithheld {
			d.Summary = "Clean · approval withheld: the author is outside the repository"
		}
	case ReviewPhaseStuck:
		d.Summary, d.NeedsYou = "Stuck: "+loop.Reason, true
	case ReviewPhaseSkipped:
		d.Phase, d.Summary = ReviewPhaseEnded, "Closed"
	case ReviewPhaseEnded:
		d.Summary = map[string]string{ReviewOutcomeClosed: "Closed", ReviewOutcomeCancelled: "Cancelled", ReviewOutcomeStuck: "Ended while stuck"}[loop.Reason]
	}
	c.recordDetails(ctx, &d, attempt.TaskID, loop)
	return d
}

// Details is the run caller's, once it is attached.
func (s *ReviewPassesStep) Details(ctx context.Context, attempt store.WorkflowStepAttempt) any {
	if caller := s.current(); caller != nil {
		return caller.Details(ctx, attempt)
	}
	return nil
}

// ReviewLoopChangedKind marks the EventWorkflowChanged a run's loop
// publishes; the web server forwards those to open run pages.
const ReviewLoopChangedKind = "review_loop"

// Need is why a run's loop needs the operator (review_steward_attention.go):
// stuck, waiting for an author that will not move it alone, or, while its
// steward watches, held or its approval dismissed.
func (c *ReviewRunCaller) Need(ctx context.Context, attempt store.WorkflowStepAttempt) WorkflowStepNeed {
	if c.opened(ctx, attempt) == nil {
		return WorkflowStepNeed{}
	}
	return c.need(ctx, attempt.TaskID)
}

// Act takes a stuck loop's actions on the step's loop by its ID (the
// engine's ActOnLoop): another_pass reviews again (one pass past the limit,
// or a retry), message tells an agent author, end ends it with outcome
// stuck, so the step completes and the workflow goes on.
func (c *ReviewRunCaller) Act(ctx context.Context, attempt store.WorkflowStepAttempt, action, text string) error {
	id := c.openedLoopID(ctx, attempt)
	if id == "" {
		return errors.New("the review loop has not opened yet: " + reviewOpeningSummary)
	}
	return c.engine.ActOnLoop(ctx, id, action, text)
}

// anotherPass is Run another pass: at once on a loop waiting for its author,
// or past its limit on a stuck one.
func (c *ReviewRunCaller) anotherPass(ctx context.Context, taskID string) error {
	loop, err := c.engine.db.GetHandoffReview(ctx, taskID)
	if err == nil && loop != nil && loop.Phase == ReviewPhaseStuck {
		return c.engine.anotherPass(ctx, taskID)
	}
	return c.engine.NextPass(ctx, taskID)
}

// Need is the run caller's, once it is attached.
func (s *ReviewPassesStep) Need(ctx context.Context, attempt store.WorkflowStepAttempt) WorkflowStepNeed {
	if caller := s.current(); caller != nil {
		return caller.Need(ctx, attempt)
	}
	return WorkflowStepNeed{}
}

// Act is the run caller's, once it is attached.
func (s *ReviewPassesStep) Act(ctx context.Context, attempt store.WorkflowStepAttempt, action, text string) error {
	if caller := s.current(); caller != nil {
		return caller.Act(ctx, attempt, action, text)
	}
	return errors.New("review passes are off on this Legato")
}

// reviewOperatorPrefix opens the operator's words relayed to an agent author.
const reviewOperatorPrefix = ReviewTag + " From the operator: "

// messageAuthor sends an agent author the operator's words, tagged, resumed
// first when it is not running.
func (c *ReviewRunCaller) messageAuthor(ctx context.Context, taskID, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("a message needs text")
	}
	l, ok := c.Loop(ctx, taskID)
	if !ok || l.AuthorTaskID == "" {
		return ErrReviewAuthorNotAgent
	}
	l.caller = c
	if err := c.engine.authorRunning(ctx, l); err != nil {
		return err
	}
	return c.engine.tellAuthor(ctx, l, reviewOperatorPrefix+text)
}

// reviewLoopTask is the task that hosts the loop record an agent of taskID
// answers: its own (a handoff's card), else the newest run loop it authors.
// A handoff's loop with its passes off has nothing to answer.
func reviewLoopTask(ctx context.Context, db *store.Store, taskID string) string {
	if loop, err := db.CurrentReviewLoop(ctx, taskID); err == nil && loop != nil && !loop.PassesOff {
		return taskID
	}
	loops, err := db.ListRunReviewLoopsAuthoredBy(ctx, taskID)
	if err != nil {
		return taskID
	}
	for _, l := range loops {
		if stewarding(&l) {
			return l.HostTask // approved, and its steward watches
		}
		if loop, err := db.GetHandoffReview(ctx, l.HostTask); err == nil && loop != nil && loop.Phase != ReviewPhaseEnded && loop.Phase != ReviewPhaseClean {
			return l.HostTask
		}
	}
	return taskID
}

// authoredLoop is the refusal naming the run whose live loop a task's agent
// authors, nil when there is none.
func (c *ReviewRunCaller) authoredLoop(ctx context.Context, author string) *AuthorLoopActiveError {
	if c.workflows == nil {
		return nil
	}
	attempts, err := c.workflows.WaitingAttempts(ctx, ReviewPassesStepType)
	if err != nil {
		return nil
	}
	for _, attempt := range attempts {
		if run := c.opened(ctx, attempt); run != nil && run.AuthorTask == author {
			refusal := &AuthorLoopActiveError{AuthorTask: author, Name: "run " + run.RunID, Link: "/workflows/runs/" + run.RunID}
			if l, err := c.engine.db.CurrentReviewLoop(ctx, attempt.TaskID); err == nil && l != nil {
				refusal.LoopID = l.ID
			}
			return refusal
		}
	}
	return nil
}

// approved ends a loop the engine's Confirm found clean at GitHub's heads
// with outcome approved. An agent author's loop first handles its counted
// checks: one that fails sends the loop back to the author, and a pull
// request the clean pass left at a COMMENT for a check now settled gets its
// APPROVE. Until that APPROVE is on GitHub the run is not approved: the
// loop is confirmed again, and the APPROVE tried again, on the next tick.
func (c *ReviewRunCaller) approved(ctx context.Context, l ReviewLoop) {
	// A re-entry's approval while the steward watches does not wait on
	// checks: the steward sends the author a failing one, and a layer the
	// clean pass left at a COMMENT for it gets its APPROVE once it settles
	// (watching).
	if l.CountChecks && c.engine.stewardRecord(ctx, l.TaskID) == nil {
		loop, err := c.engine.db.GetHandoffReview(ctx, l.TaskID)
		if err != nil || loop == nil {
			return
		}
		if c.engine.failingChecks(ctx, l.TaskID) {
			// Not approved while a counted check fails: the author handles
			// it first.
			// codeeval-ignore lost-errors/log-and-continue: confirmAgain below has the next tick confirm the loop again, which calls checksReopen again
			if err := c.engine.checksReopen(ctx, l, loop); err != nil {
				log.Printf("review passes: %s: %v", l.TaskID, err)
			}
			c.engine.confirmAgain(ctx, l.TaskID)
			return
		}
		if err := c.engine.approveSettled(ctx, l, loop); err != nil {
			log.Printf("review passes: %s: %v", l.TaskID, err)
			c.engine.confirmAgain(ctx, l.TaskID)
			return
		}
	}
	c.finish(ctx, l.TaskID, ReviewOutcomeApproved)
}

// finishStepLoop is finish for a loop an open step handed to its run, which
// no single step waits on: an approved loop stays open, confirmed, for the
// run's next steps (ready, the steward, close); a loop whose pull requests
// closed, or that the operator ended while stuck, closes with that outcome,
// and the steps waiting on it read it from the record.
func (c *ReviewRunCaller) finishStepLoop(ctx context.Context, taskID, outcome string) {
	if outcome == ReviewOutcomeApproved {
		return
	}
	if err := c.engine.endLoop(ctx, taskID, outcome); err != nil {
		log.Printf("review passes: ending %s: %v", taskID, err)
	}
}
