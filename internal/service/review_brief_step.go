package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// reviewBriefExecutor is github.pr.review.brief: it waits, and the review
// engine's tick (settleBriefs) collects the signals, runs the briefer and
// completes it with the brief.
type reviewBriefExecutor struct{ steps *ReviewLoopSteps }

func (e reviewBriefExecutor) Type() string { return ReviewBriefStepType }

// Start checks the step's loop is its run's and approved, and waits for the
// holder.
func (e reviewBriefExecutor) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	if db := e.steps.store(); db != nil {
		rec, err := ownedStepLoop(ctx, db, step, true)
		if err != nil {
			return WorkflowExecutionResult{}, err
		}
		if !approvedAtConfirm(rec) {
			return WorkflowExecutionResult{}, notApprovedForBrief(rec)
		}
	}
	return WorkflowExecutionResult{Status: WorkflowStepWaiting}, nil
}

func notApprovedForBrief(rec *store.ReviewLoop) error {
	return reviewRefused(ReviewRefusalNotApproved, "review loop %s is not approved: a brief is written after its clean pass is confirmed at GitHub's heads", rec.ID)
}

// Cancel stops the briefer of the attempt's brief, if one runs.
func (e reviewBriefExecutor) Cancel(ctx context.Context, attempt store.WorkflowStepAttempt) error {
	caller := e.steps.current()
	if caller == nil {
		return nil
	}
	brief, err := caller.engine.db.ReviewBriefForAttempt(ctx, attempt.RunID, attempt.ID)
	if err != nil || brief.State == store.ReviewBriefReady || brief.State == store.ReviewBriefFailed {
		return nil
	}
	_ = caller.engine.opts.Agents.KillAgentInSlot(ctx, caller.engine.brieferTask(ctx, brief), SlotBriefer)
	_, err = caller.engine.db.UpdateReviewBrief(ctx, brief.ID, func(b *store.ReviewBrief) error {
		b.State, b.Reason, b.EndedAt = store.ReviewBriefFailed, "the step was cancelled", caller.engine.now()
		return nil
	})
	return err
}

// ReviewBriefDetails is where a brief step stands, for the run page.
type ReviewBriefDetails struct {
	BriefID string `json:"brief_id,omitempty"`
	State   string `json:"state"`
	Count   int    `json:"count"`
	Reason  string `json:"reason,omitempty"`
}

// Details is the attempt's brief: its state and how many items it holds.
func (e reviewBriefExecutor) Details(ctx context.Context, attempt store.WorkflowStepAttempt) any {
	caller := e.steps.current()
	if caller == nil {
		return nil
	}
	brief, err := caller.engine.db.ReviewBriefForAttempt(ctx, attempt.RunID, attempt.ID)
	if err != nil {
		return ReviewBriefDetails{State: store.ReviewBriefCollecting}
	}
	details := ReviewBriefDetails{BriefID: brief.ID, State: brief.State, Reason: brief.Reason}
	if view, err := reviewBriefView(ctx, caller.engine.db, brief); err == nil {
		details.Count = view.Count
	}
	return details
}

// settleBriefs moves each waiting brief step on: a step with no brief yet
// collects its signals and starts the briefer; a briefing one has its
// briefer watched; a ready one completes with the brief's outputs; a failed
// one fails with brief_failed. Outside the engine's lock: collecting reads
// GitHub.
func (c *ReviewRunCaller) settleBriefs(ctx context.Context) {
	attempts, err := c.workflows.WaitingAttempts(ctx, ReviewBriefStepType)
	if err != nil {
		log.Printf("review passes: the brief steps waiting: %v", err)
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
		if err := c.settleBrief(ctx, step, attempt, rec); err != nil {
			var refused *WorkflowStepError
			if errors.As(err, &refused) {
				c.failWaitingLogged(ctx, attempt, err)
				continue
			}
			log.Printf("review passes: the brief of loop %s (%s), trying again: %v", rec.ID, attempt.RunID, err)
		}
	}
}

// settleBrief moves one brief step on.
func (c *ReviewRunCaller) settleBrief(ctx context.Context, step ResolvedWorkflowStep, attempt store.WorkflowStepAttempt, rec *store.ReviewLoop) error {
	c.engine.briefMu.Lock()
	defer c.engine.briefMu.Unlock()
	brief, err := c.engine.db.ReviewBriefForAttempt(ctx, attempt.RunID, attempt.ID)
	if errors.Is(err, store.ErrNotFound) {
		return c.startBrief(ctx, step, attempt, rec)
	}
	if err != nil {
		return err
	}
	switch brief.State {
	case store.ReviewBriefReady:
		c.autoPostBrief(ctx, brief)
		outputs, err := c.briefOutputs(ctx, brief)
		if err != nil {
			return err
		}
		c.completeWaitingLogged(ctx, attempt, outputs, "brief")
		return nil
	case store.ReviewBriefFailed:
		return briefFailed(brief.Reason)
	case store.ReviewBriefCollecting:
		// Stopped between writing the brief and starting its briefer.
		return c.spawnBriefer(ctx, rec, brief, false)
	}
	return c.watchBriefer(ctx, rec, brief)
}

func briefFailed(reason string) error {
	return reviewRefused(ReviewRefusalBriefFailed, "%s", reason)
}

// briefCard is the board task a loop's brief is about: the loop's linked
// task, else its first layer's author's; "" when neither.
func briefCard(rec *store.ReviewLoop, layers []store.ReviewLoopPR) string {
	if rec.LinkedTask != "" {
		return rec.LinkedTask
	}
	for _, l := range layers {
		if l.AuthorTask != "" {
			return l.AuthorTask
		}
	}
	return rec.AuthorTask
}

// previousBrief is the brief a new one is compared with: since, a brief of
// the same loop, else the loop's newest written brief (ready, or stale);
// nil for none.
func (c *ReviewRunCaller) previousBrief(ctx context.Context, rec *store.ReviewLoop, since string) (*store.ReviewBrief, error) {
	if since = strings.TrimSpace(since); since != "" {
		brief, err := c.engine.db.GetReviewBrief(ctx, since)
		if errors.Is(err, store.ErrNotFound) || (err == nil && brief.LoopID != rec.ID) {
			return nil, reviewRefused(ReviewRefusalInvalidSettings, "since: %s is no brief of review loop %s", since, rec.ID)
		}
		return brief, err
	}
	all, err := c.engine.db.ListReviewBriefs(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].State == store.ReviewBriefReady || all[i].State == store.ReviewBriefStale {
			return &all[i], nil
		}
	}
	return nil, nil
}

// startBrief writes a step's brief with its signals and starts its
// briefer. A loop that is not approved, or whose clone is gone, refuses the
// step.
func (c *ReviewRunCaller) startBrief(ctx context.Context, step ResolvedWorkflowStep, attempt store.WorkflowStepAttempt, rec *store.ReviewLoop) error {
	if !approvedAtConfirm(rec) {
		return notApprovedForBrief(rec)
	}
	if rec.CloneDir == "" {
		return briefFailed("the loop's clone is gone")
	}
	since, _ := step.With["since"].(string)
	previous, err := c.previousBrief(ctx, rec, since)
	if err != nil {
		return err
	}
	layers, err := c.engine.db.ListReviewLoopPRs(ctx, rec.ID)
	if err != nil {
		return err
	}
	signals := collectBriefSignals(c.briefInputs(ctx, rec, layers))
	heads := map[string]string{}
	for pr, sha := range signals.Heads {
		heads[strconv.Itoa(pr)] = sha
	}
	headsJSON, _ := json.Marshal(heads)
	signalsJSON, err := json.Marshal(signals)
	if err != nil {
		return err
	}
	basesJSON, _ := json.Marshal(briefLayerBases(ctx, rec.CloneDir, layers, heads))
	brief := store.ReviewBrief{LoopID: rec.ID, RunID: attempt.RunID, AttemptID: attempt.ID, StepPath: attempt.Path, HostTask: rec.HostTask,
		TaskID: briefCard(rec, layers), State: store.ReviewBriefCollecting, Heads: string(headsJSON), Signals: string(signalsJSON), StartedAt: c.engine.now(),
		Bases: string(basesJSON)}
	if previous != nil {
		brief.PreviousID = previous.ID
	}
	written, err := c.engine.db.InsertReviewBrief(ctx, brief)
	if err != nil {
		return err
	}
	return c.spawnBriefer(ctx, rec, written, false)
}

// briefInputs gathers what the collector reads: the loop's findings and
// answers, the task's triage and plan, and each layer's diff at its
// approved head. A source that cannot be read is an error among the
// signals, never a failure.
func (c *ReviewRunCaller) briefInputs(ctx context.Context, rec *store.ReviewLoop, layers []store.ReviewLoopPR) briefInputs {
	db := c.engine.db
	in := briefInputs{Repo: rec.Repo, ApprovalWithheld: c.withheldApproval(ctx, rec)}
	note := func(what string, err error) {
		in.Errors = append(in.Errors, what+": "+err.Error())
	}
	var err error
	if in.Findings, err = db.ListReviewLoopFindings(ctx, rec.ID); err != nil {
		note("the loop's findings", err)
	}
	if in.Items, err = db.ListReviewLoopItems(ctx, rec.ID); err != nil {
		note("the author's answers", err)
	}
	if passes, err := db.ListReviewLoopPasses(ctx, rec.ID); err != nil {
		note("the loop's passes", err)
	} else {
		in.Requirements = briefRequirements(passes)
	}
	if card := briefCard(rec, layers); card != "" {
		if in.Task, err = db.GetTask(ctx, card); err != nil {
			note("the task", err)
		}
		if in.Notes, err = db.ListTaskNotes(ctx, card); err != nil {
			note("the task's notes", err)
		}
		in.Plan = c.approvedPlan(ctx, card, note)
	}
	for i, l := range layers {
		head := l.CleanHead
		if head == "" {
			head = l.PinnedHead
		}
		layer := briefLayer{PR: l.Number, Head: head}
		layer.Stats, layer.StatsErr = c.layerStats(ctx, rec, layers, i, head)
		in.Layers = append(in.Layers, layer)
	}
	return in
}

// layerStats are what a layer changes at its approved head: against the
// layer below's approved head when it is stacked on it, else against its
// base's tip in the clone, else GitHub's diff of the pull request.
func (c *ReviewRunCaller) layerStats(ctx context.Context, rec *store.ReviewLoop, layers []store.ReviewLoopPR, i int, head string) ([]FileStat, string) {
	l := layers[i]
	base := ""
	if i > 0 && layers[i-1].Branch == l.Base && layers[i-1].CleanHead != "" {
		base = layers[i-1].CleanHead
	} else if tip, err := c.engine.opts.Checkout.Tip(ctx, rec.CloneDir, l.Base); err == nil && tip != "" {
		base = tip
	}
	var failure string
	if base != "" {
		stats, err := c.engine.opts.Checkout.Numstat(ctx, rec.CloneDir, base, head)
		if err == nil {
			return stats, ""
		}
		failure = err.Error()
	}
	gh := c.engine.github(ctx, rec.Repo)
	if gh == nil {
		if failure == "" {
			failure = "no base to diff against"
		}
		return nil, failure
	}
	diff, err := gh.PullDiff(ctx, rec.Repo, l.Number)
	if err != nil || diff == nil {
		if err == nil {
			err = errors.New("GitHub gave no diff")
		}
		return nil, err.Error()
	}
	var stats []FileStat
	for path, ranges := range diff {
		added := 0
		for _, r := range ranges {
			added += r[1] - r[0] + 1
		}
		stats = append(stats, FileStat{Path: path, Added: added})
	}
	return stats, ""
}

// approvedPlan is a task's newest approved plan with its latest revision's
// text, a completed one included (it was approved before it was completed,
// and its scope is what the brief checks the change against); nil when it
// has none.
func (c *ReviewRunCaller) approvedPlan(ctx context.Context, card string, note func(string, error)) *briefPlan {
	plans, err := c.engine.db.ListPlansByTask(ctx, card)
	if err != nil {
		note("the task's plans", err)
		return nil
	}
	for _, p := range plans {
		if p.Status != "approved" && p.Status != "completed" {
			continue
		}
		plan := &briefPlan{ID: p.ID, Title: p.Title, Summary: p.Summary}
		if revision, err := c.engine.db.GetPlanRevision(ctx, p.ID, p.LatestRevision); err == nil {
			plan.Body = revision.Markdown
		}
		return plan
	}
	return nil
}

// spawnBriefer starts a fresh briefer for a brief in the briefer slot of
// the card the loop runs its agents on (ReviewerTask), on the reviewer's settings, read-only on the loop's clone,
// and marks the brief briefing. again is a briefer started once more after
// one died: it keeps the settings the first had.
func (c *ReviewRunCaller) spawnBriefer(ctx context.Context, rec *store.ReviewLoop, brief *store.ReviewBrief, again bool) error {
	agents := c.engine.opts.Agents
	settings, err := c.brieferSettings(ctx, rec, brief, again)
	if err != nil {
		return c.failBrief(ctx, brief, "Legato could not choose the briefer: "+err.Error())
	}
	prompt, err := c.briefPrompt(ctx, rec, brief)
	if err != nil {
		return c.failBrief(ctx, brief, "Legato could not write the briefer's assignment: "+err.Error())
	}
	_ = agents.KillAgentInSlot(ctx, rec.ReviewerTask(), SlotBriefer) // never two
	opts := AgentSpawnOptions{Start: StartBrief, AgentKind: settings.Agent, Model: settings.Model, Tier: settings.Tier, Account: settings.Account, AccountIdentity: settings.accountIdentity,
		Slot: SlotBriefer, WorkingDir: rec.CloneDir, Assignment: prompt, Unattended: true, ReadOnlyCheckout: true, ThrowawayCheckout: true,
		ExecutionKind: store.ExecutionInteractive}
	usage := reviewUsage(ctx, c.engine.db, rec, rec.Pass, store.UsageRoleBriefer, ReviewBriefStepType)
	opts.Usage = &usage
	if err := agents.SpawnAgent(ctx, rec.ReviewerTask(), 0, 0, opts); err != nil {
		return c.failBrief(ctx, brief, "the briefer could not start: "+err.Error())
	}
	execution := ""
	if session, err := agents.GetAgentSessionInSlot(ctx, rec.ReviewerTask(), SlotBriefer); err == nil && session != nil {
		execution = session.ExecutionID
	}
	encoded, _ := encodePassSettings(settings)
	_, err = c.engine.db.UpdateReviewBrief(ctx, brief.ID, func(b *store.ReviewBrief) error {
		b.State, b.ExecutionID, b.BrieferSettings, b.StartedAt = store.ReviewBriefBriefing, execution, encoded, c.engine.now()
		return nil
	})
	c.engine.changed(rec.HostTask)
	return err
}

// brieferSettings are a brief's briefer's settings: those a first briefer
// was started with, for one started again, else the reviewer's as a new
// pass would choose them.
func (c *ReviewRunCaller) brieferSettings(ctx context.Context, rec *store.ReviewLoop, brief *store.ReviewBrief, again bool) (ReviewPassSettings, error) {
	if again && brief.BrieferSettings != "" {
		return passSettings(store.HandoffReviewPass{ReviewerSettings: brief.BrieferSettings}, ReviewPassSettings{})
	}
	loop, err := c.engine.db.GetHandoffReview(ctx, rec.HostTask)
	if err != nil {
		return ReviewPassSettings{}, err
	}
	if loop == nil {
		loop = &store.HandoffReview{TaskID: rec.HostTask}
	}
	return c.engine.briefSettings(ctx, loop, rec.Repo)
}

// failBrief marks a brief failed with reason, stops its briefer, and
// refuses the step (brief_failed).
func (c *ReviewRunCaller) failBrief(ctx context.Context, brief *store.ReviewBrief, reason string) error {
	_ = c.engine.opts.Agents.KillAgentInSlot(ctx, c.engine.brieferTask(ctx, brief), SlotBriefer)
	if _, err := c.engine.db.UpdateReviewBrief(ctx, brief.ID, func(b *store.ReviewBrief) error {
		b.State, b.Reason, b.EndedAt = store.ReviewBriefFailed, reason, c.engine.now()
		return nil
	}); err != nil {
		return err
	}
	c.engine.changed(brief.HostTask)
	return briefFailed(reason)
}

// watchBriefer fails a brief whose briefer ran past the pass time limit,
// and starts a briefer that ended without submitting once more; a second
// death fails the brief.
func (c *ReviewRunCaller) watchBriefer(ctx context.Context, rec *store.ReviewLoop, brief *store.ReviewBrief) error {
	started, _ := time.Parse(time.RFC3339, brief.StartedAt)
	if limit := c.engine.config().PassTimeout; limit > 0 && !started.IsZero() && c.engine.opts.Now().Sub(started) > limit {
		return c.failBrief(ctx, brief, fmt.Sprintf("the briefer ran past %s", limit))
	}
	if session, err := c.engine.opts.Agents.GetAgentSessionInSlot(ctx, c.engine.brieferTask(ctx, brief), SlotBriefer); err == nil && session != nil {
		return nil
	}
	if brief.Deaths > 0 {
		return c.failBrief(ctx, brief, "the briefer exited twice without submitting")
	}
	updated, err := c.engine.db.UpdateReviewBrief(ctx, brief.ID, func(b *store.ReviewBrief) error {
		b.Deaths++
		return nil
	})
	if err != nil {
		return err
	}
	log.Printf("review passes: the briefer of %s exited without submitting; starting it once more", brief.ID)
	return c.spawnBriefer(ctx, rec, updated, true)
}

// briefOutputs are a ready brief's step outputs.
func (c *ReviewRunCaller) briefOutputs(ctx context.Context, brief *store.ReviewBrief) (map[string]any, error) {
	view, err := reviewBriefView(ctx, c.engine.db, brief)
	if err != nil {
		return nil, err
	}
	items := []map[string]any{}
	for _, item := range view.Items {
		anchors := []map[string]any{}
		for _, a := range item.Anchors {
			anchors = append(anchors, map[string]any{"pr": a.PR, "path": a.Path, "start_line": a.StartLine, "end_line": a.EndLine, "side": a.Side, "head_sha": a.HeadSHA})
		}
		items = append(items, map[string]any{"id": item.ID, "kind": item.Kind, "severity": item.Severity, "title": item.Title, "why_human": item.WhyHuman,
			"recommendation": item.Recommendation, "check": item.Check, "source": item.Source, "anchors": anchors, "change": item.Change})
	}
	return map[string]any{"brief_id": brief.ID, "count": view.Count, "items": items, "nothing_needed": view.Count == 0, "loop_id": brief.LoopID}, nil
}
