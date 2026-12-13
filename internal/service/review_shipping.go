package service

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The Shipping page (LEG-706): every review loop Legato looks after, whichever
// caller opened it, with its phase as the run page says it
// (ReviewRunCaller.details), its layers' CI and mergeability, the steward's
// last wake, the author agent and the reviewer, and the actions the loop's
// waiting step takes now. Whether it needs the operator, or is ready, is its
// work item's state (LEG-747), as the state engine keeps it: the page works
// out none. It reads only, so any process with the run caller answers. Served by GET /api/shipping and `legato review-pass list`.

// The phases of a loop on the Shipping page.
const (
	// ShippingAuthoring is a handoff's loop before its author is ready.
	ShippingAuthoring = "authoring"
	// ShippingReviewing is a pass under way, or due (pass n of max).
	ShippingReviewing = "reviewing"
	// ShippingChangesRequested is a loop waiting for its author's fixes.
	ShippingChangesRequested = "changes_requested"
	// ShippingAuthorAway is a loop waiting for an author it could not tell
	// to come back.
	ShippingAuthorAway = "author_away"
	// ShippingApproved is a clean pass confirmed at GitHub's heads, with no
	// steward to watch it.
	ShippingApproved = "approved"
	// ShippingWatching is a steward watching the approved pull requests.
	ShippingWatching = "watching"
	// ShippingHeld is a steward the operator stopped watching.
	ShippingHeld = "held"
	// ShippingStuck is a loop that needs the operator to go on: out of
	// passes, or a steward at its re-entry limit.
	ShippingStuck = "stuck"
	// ShippingWaitingForMerge is a loop closed approved whose caller still
	// runs: it waits for the merge.
	ShippingWaitingForMerge = "waiting_for_merge"
	// ShippingEnded is a loop that ended; its outcome says how.
	ShippingEnded = "ended"
)

// The CI of a loop: its open layers' checks (PRStatusView.Checks).
const (
	ShippingChecksPassing = "passing"
	ShippingChecksFailing = "failing"
	ShippingChecksPending = "pending"
)

// ShippingEndedWindow is how far back the Shipping page lists ended loops.
const ShippingEndedWindow = 7 * 24 * time.Hour

// ShippingView is the Shipping page's list: the open loops, then those
// waiting for a merge, then those that ended in the last ShippingEndedWindow,
// newest first.
type ShippingView struct {
	Loops []ShippingLoop `json:"loops"`
}

// ShippingLoop is one loop on the Shipping page.
type ShippingLoop struct {
	LoopID string `json:"loop_id"`
	// Kind is ReviewLoopKindRun, ReviewLoopKindChildRun or
	// ReviewLoopKindHandoff.
	Kind string `json:"kind"`
	// Caller is the workflow whose run opened the loop, at the top of its
	// run's parents (ticket-to-merged-pr, review-loop for the card menu), or
	// "handoff"; CallerTitle that run's title.
	Caller      string `json:"caller"`
	CallerTitle string `json:"caller_title,omitempty"`
	// RunID is the run whose steps move the loop, Step the path of its step
	// that waits on the loop: the actions go to it. Both empty for a
	// handoff's own loop.
	RunID string `json:"run_id,omitempty"`
	Step  string `json:"step,omitempty"`
	// Link is where the web UI shows the loop: its run's page, or the
	// handed-off card.
	Link string `json:"link"`
	// Task is the board task the pull requests belong to.
	Task *ShippingTask `json:"task,omitempty"`
	Repo string        `json:"repo"`
	// Layers are the pull requests, bottom of the stack first.
	Layers  []ShippingLayer `json:"layers"`
	Phase   string          `json:"phase"`
	Summary string          `json:"summary"`
	Reason  string          `json:"reason,omitempty"`
	// Pass is the current pass, MaxPasses those allowed before it goes
	// stuck (0 for this Legato's setting).
	Pass      int `json:"pass"`
	MaxPasses int `json:"max_passes"`
	// Checks is the open layers' checks together, ShippingChecks*; "" before
	// they were read.
	Checks string `json:"checks,omitempty"`
	// Work is the state of the work item the loop belongs to, with the
	// decision that leads it: the item's, whichever thread it is of. Also are
	// its other decisions, the loop's own alone. None for one that ended, and
	// while no state is known.
	Work *CardWork `json:"work,omitempty"`
	// Ready says the item is ready to merge, and NeedsYou that it needs the
	// operator otherwise; as last known where Work says so. Untied says the
	// loop is tied to no work item, which claims neither.
	Ready    bool `json:"ready"`
	NeedsYou bool `json:"needs_you"`
	Untied   bool `json:"untied,omitempty"`
	// ReadAt is when the open layers were last all read (RFC 3339), "" while
	// one was not.
	ReadAt   string               `json:"read_at,omitempty"`
	Findings *ReviewFindingCounts `json:"findings,omitempty"`
	// Steward is the steward while it watches: held, its last wake and
	// when, its re-entries and its idle deadline.
	Steward *ReviewStewardView `json:"steward,omitempty"`
	// AuthorAway and Fixes are as the run page has them
	// (ReviewRunDetails).
	AuthorAway     *ReviewAuthorAway     `json:"author_away,omitempty"`
	Fixes          []store.ReviewLoopFix `json:"fixes,omitempty"`
	ApprovalStands string                `json:"approval_stands,omitempty"`
	Author         *ShippingAuthor       `json:"author,omitempty"`
	Reviewer       string                `json:"reviewer,omitempty"`
	ReviewerModel  string                `json:"reviewer_model,omitempty"`
	// Preset and PresetDigest are the review preset the loop froze when it
	// opened (legato-v1 with no digest for a loop from before review presets;
	// LEG-1076).
	Preset       string `json:"preset"`
	PresetDigest string `json:"preset_digest"`
	// Actions are what the waiting step takes now, by the step action route:
	// another_pass, message, stop_watching, watch_again, end.
	Actions []string `json:"actions,omitempty"`
	// Open says the loop is listed as active: its record is open, or it
	// waits for the merge. False once GitHub says every layer merged or
	// closed (Settling), before the loop itself catches up.
	Open    bool   `json:"open"`
	Outcome string `json:"outcome,omitempty"`
	// Settling says GitHub's last read found every layer merged or closed
	// while the loop had not ended yet: it is listed as ended with that
	// outcome, and its loop and steward catch up on their next tick.
	Settling bool `json:"settling,omitempty"`
	// HeadMoved says an open layer's head is no longer the head its clean
	// pass was confirmed at, or was pushed to since it was read: the
	// approval does not cover it.
	HeadMoved bool `json:"head_moved,omitempty"`
	// Passes are the loop's passes, first first; Brief its newest brief
	// while things of it wait for the operator (LEG-788).
	Passes []ShippingPass `json:"passes,omitempty"`
	Brief  *ShippingBrief `json:"brief,omitempty"`
	// UpdatedAt is when the loop last changed, ClosedAt when it closed.
	UpdatedAt string `json:"updated_at,omitempty"`
	ClosedAt  string `json:"closed_at,omitempty"`
	// Replaced are the ended loops of the same card and repository that
	// this one, opened after them, replaced: a review-loop run again on the
	// card's pull requests keeps a loop of its own (LEG-787). They are
	// listed here, newest first, and not as rows.
	Replaced []ShippingReplaced `json:"replaced,omitempty"`
	// created is when the loop opened.
	created string
}

// ShippingReplaced is an ended loop a newer loop of its card replaced: how
// it ended, and where it is.
type ShippingReplaced struct {
	LoopID   string `json:"loop_id"`
	RunID    string `json:"run_id,omitempty"`
	Link     string `json:"link"`
	Outcome  string `json:"outcome,omitempty"`
	Summary  string `json:"summary"`
	ClosedAt string `json:"closed_at,omitempty"`
	PRs      []int  `json:"prs"`
}

// ShippingTask is a board task by its ID and title.
type ShippingTask struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

// ShippingAuthor is a loop's agent author: its task and what its agent is
// doing (working, background, waiting, idle, error, or reeve while it waits
// on the Reeve's answer, since ReeveSince), or stopped when no agent runs.
// ReeveWait is that wait's state, as the agent lists show it
// (AgentSession.WaitingOnReeve): ReeveWaitOpen, or ReeveWaitUnanswered once
// the Reeve has not answered in time and the operator is asked (LEG-1026).
type ShippingAuthor struct {
	Task       string `json:"task"`
	Title      string `json:"title,omitempty"`
	State      string `json:"state"`
	ReeveSince string `json:"reeve_since,omitempty"`
	ReeveWait  string `json:"reeve_wait,omitempty"`
}

// ShippingAuthorStopped is an author task with no agent running.
const ShippingAuthorStopped = "stopped"

// ShippingLayer is one pull request of a loop: as the run page shows it,
// with the counted checks that fail on it.
type ShippingLayer struct {
	ReviewRunLayer
	FailingChecks []string `json:"failing_checks,omitempty"`
}

// reviewWaitingSteps are the step types that wait on a loop and take its
// actions: the review loop steps, and the old inline step.
var reviewWaitingSteps = map[string]bool{
	ReviewPassStepType: true, ReviewWaitStepType: true, ReviewConfirmStepType: true, ReviewPassesStepType: true,
}

// Shipping lists every open loop, those closed approved whose caller still
// waits for the merge, and those closed in the last ShippingEndedWindow.
func (c *ReviewRunCaller) Shipping(ctx context.Context) (ShippingView, error) {
	db := c.engine.db
	open, err := db.ListOpenReviewLoops(ctx)
	if err != nil {
		return ShippingView{}, err
	}
	since := c.engine.opts.Now().Add(-ShippingEndedWindow).UTC().Format(time.RFC3339)
	closed, err := db.ListReviewLoopsClosedAfter(ctx, since)
	if err != nil {
		return ShippingView{}, err
	}
	// A merge waited for longer than the window is still waited for.
	waits, err := db.ListApprovedLoopsAwaitingCallers(ctx, since)
	if err != nil {
		return ShippingView{}, err
	}
	closed = append(closed, waits...)
	view := ShippingView{Loops: []ShippingLoop{}}
	var waiting, settling, ended []ShippingLoop
	for i := range open {
		loop := c.shippingLoop(ctx, &open[i])
		if loop.Settling {
			settling = append(settling, loop)
			continue
		}
		view.Loops = append(view.Loops, loop)
	}
	for i := range closed {
		loop := c.shippingLoop(ctx, &closed[i])
		switch {
		case loop.Settling:
			settling = append(settling, loop)
		case loop.Phase == ShippingWaitingForMerge:
			waiting = append(waiting, loop)
		case loop.ClosedAt >= since:
			ended = append(ended, loop)
		}
	}
	sort.SliceStable(ended, func(i, j int) bool { return ended[i].ClosedAt > ended[j].ClosedAt })
	// The loops GitHub just said merged or closed head the ended ones.
	ended = append(settling, ended...)
	view.Loops = foldReplaced(append(append(view.Loops, waiting...), ended...))
	return view, c.showWork(ctx, view.Loops)
}

// foldReplaced lists each ended loop that a newer loop of the same card and
// repository replaced under the card's newest loop, in place of a row of
// its own. Open loops, and those waiting for a merge, are always rows; a
// loop tied to no card is never folded.
func foldReplaced(loops []ShippingLoop) []ShippingLoop {
	group := func(l *ShippingLoop) string {
		if l.Task == nil {
			return ""
		}
		return l.Task.ID + " " + strings.ToLower(l.Repo)
	}
	newest := map[string]int{}
	for i := range loops {
		key := group(&loops[i])
		if j, seen := newest[key]; key != "" && (!seen || loops[i].created > loops[j].created) {
			newest[key] = i
		}
	}
	out := make([]ShippingLoop, 0, len(loops))
	replaced := map[string][]ShippingReplaced{}
	for i := range loops {
		loop := &loops[i]
		j, ok := newest[group(loop)]
		if !ok || j == i || loop.active() || loops[j].created <= loop.created {
			out = append(out, *loop)
			continue
		}
		prs := make([]int, 0, len(loop.Layers))
		for _, layer := range loop.Layers {
			prs = append(prs, layer.Number)
		}
		replaced[loops[j].LoopID] = append(replaced[loops[j].LoopID], ShippingReplaced{LoopID: loop.LoopID, RunID: loop.RunID,
			Link: loop.Link, Outcome: loop.Outcome, Summary: loop.Summary, ClosedAt: loop.ClosedAt, PRs: prs})
	}
	for k := range out {
		earlier := replaced[out[k].LoopID]
		sort.SliceStable(earlier, func(a, b int) bool { return earlier[a].ClosedAt > earlier[b].ClosedAt })
		out[k].Replaced = earlier
	}
	return out
}

// ShippingOf are the given loops as Shipping lists them, oldest first.
func (c *ReviewRunCaller) ShippingOf(ctx context.Context, loopIDs []string) ([]ShippingLoop, error) {
	recs, err := c.engine.db.ListReviewLoopsByID(ctx, loopIDs)
	if err != nil {
		return nil, err
	}
	loops := make([]ShippingLoop, 0, len(recs))
	for i := range recs {
		loops = append(loops, c.shippingLoop(ctx, &recs[i]))
	}
	return loops, c.showWork(ctx, loops)
}

// approved says its phase is after the approval, and before its end.
func (l *ShippingLoop) approved() bool {
	return l.Phase == ShippingApproved || l.Phase == ShippingWatching || l.Phase == ShippingWaitingForMerge
}

// active says the page lists the loop as open, or waiting for the merge.
func (l *ShippingLoop) active() bool { return l.Open || l.Phase == ShippingWaitingForMerge }

// SetWork gives the page the work items' states. Without it no loop claims
// one.
func (c *ReviewRunCaller) SetWork(work WorkReader) {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	c.work = work
}

func (c *ReviewRunCaller) workReader() WorkReader {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	return c.work
}

// showWork gives the active loops their items' states, in one read.
func (c *ReviewRunCaller) showWork(ctx context.Context, loops []ShippingLoop) error {
	var cards []string
	tied := map[string][]*ShippingLoop{}
	for i := range loops {
		loop := &loops[i]
		if !loop.active() {
			continue
		}
		if loop.Untied = loop.Task == nil; !loop.Untied {
			cards = append(cards, loop.Task.ID)
			tied[loop.Task.ID] = append(tied[loop.Task.ID], loop)
		}
	}
	reader := c.workReader()
	if reader == nil || len(cards) == 0 {
		return nil
	}
	work, err := reader.CardWork(ctx, cards)
	for card, shown := range work {
		for _, loop := range tied[card] {
			loop.show(*shown)
		}
	}
	return err
}

// show gives a loop its item's state, and of the item's other decisions the
// loop's own.
func (l *ShippingLoop) show(work CardWork) {
	work.Also = slices.DeleteFunc(slices.Clone(work.Also), func(d CardDecision) bool { return !l.owns(&d) })
	l.Work, l.Ready = &work, work.State == WorkReadyToMerge
	l.NeedsYou = work.Lane == WorkLaneNeedsYou && !l.Ready
}

// owns says a decision is of the loop, its run, or one of its pull requests.
func (l *ShippingLoop) owns(d *CardDecision) bool {
	if d.On.LoopID == l.LoopID || (d.Run != nil && d.Run.ID == l.RunID) || d.ID == d.Kind+":"+l.LoopID {
		return true
	}
	return slices.ContainsFunc(l.Layers, func(layer ShippingLayer) bool {
		return d.ID == d.Kind+":"+WorkPRID(l.Repo, layer.Number)
	})
}

// shippingLoop is one loop record as the Shipping page shows it.
func (c *ReviewRunCaller) shippingLoop(ctx context.Context, rec *store.ReviewLoop) ShippingLoop {
	db := c.engine.db
	_, link := reviewLoopName(rec)
	loop := ShippingLoop{LoopID: rec.ID, Repo: rec.Repo, Link: link, Open: rec.State == store.ReviewLoopOpenState,
		Pass: rec.Pass, MaxPasses: rec.MaxPasses, UpdatedAt: rec.UpdatedAt, ClosedAt: rec.ClosedAt, Layers: []ShippingLayer{}, created: rec.CreatedAt}
	if !loop.Open {
		loop.Outcome = rec.Outcome
	}
	chain := c.runChain(ctx, rec.RunID)
	loop.Kind, loop.Caller = ReviewLoopKindRun, workflowengine.ReviewLoopWorkflowName
	if len(chain) > 0 {
		top := chain[len(chain)-1]
		loop.Caller, loop.CallerTitle = top.WorkflowName, top.WorkflowTitle
		if len(chain) > 1 {
			loop.Kind = ReviewLoopKindChildRun
		}
	}
	if rec.OwnerKind == store.ReviewLoopOwnerHandoff || rec.HandoffID != "" {
		loop.Kind, loop.Caller = ReviewLoopKindHandoff, ReviewLoopKindHandoff
	}
	if rec.OwnerKind == store.ReviewLoopOwnerRun {
		loop.RunID = rec.RunID
	}

	d, _ := c.details(ctx, rec.HostTask).(ReviewRunDetails)
	if d.LoopID != "" && d.LoopID != rec.ID {
		// The host task's current loop is another: this one's facts are its
		// record's alone.
		d = ReviewRunDetails{Phase: ReviewPhaseEnded}
	}
	loop.Summary, loop.Reason, loop.Findings, loop.Steward = d.Summary, d.Reason, d.Findings, d.Steward
	loop.ApprovalStands, loop.Actions = d.ApprovalStands, d.Actions
	loop.AuthorAway, loop.Fixes = d.AuthorAway, d.Fixes
	loop.Reviewer, loop.ReviewerModel = rec.Reviewer, rec.ReviewerModel
	if rec.ReviewerTier != "" {
		loop.Reviewer += ":" + rec.ReviewerTier
	}
	loop.Preset, loop.PresetDigest = loopPreset(rec)
	if loop.Open {
		// The step its run waits at, whether or not the loop has actions
		// now: an approved loop at its brief gate has none (LEG-787).
		var onLoop bool
		loop.Step, onLoop = waitingRunStep(ctx, db, rec.RunID)
		if !onLoop {
			loop.Actions = nil
		}
	}

	moved := c.shippingLayers(ctx, rec, &loop)

	loop.Task = c.shippingTask(ctx, rec)
	if rec.AgentAuthor && rec.AuthorTask != "" {
		loop.Author = c.shippingAuthor(ctx, rec.AuthorTask)
	}
	if loop.Open && (rec.Phase == ReviewPhaseReady || rec.Phase == ReviewPhaseWaitingForReviewer) {
		// The record keeps the last pass until the next one starts; the run
		// page names the pass to come.
		loop.Pass = rec.Pass + 1
	}
	loop.Phase = shippingPhase(rec, d, chain)
	if outcome := layersEnded(loop.Layers); outcome != "" && loop.active() {
		// GitHub has the whole stack merged or closed: the page lists it
		// as ended now, though its loop has not caught up.
		loop.Phase, loop.Open, loop.Settling, loop.Step, loop.Outcome = ShippingEnded, false, true, "", outcome
	}
	if !loop.Open {
		loop.Summary, loop.Actions, loop.Steward = closedSummary(loop.Phase, loop.Outcome, loop.Layers), nil, nil
	}
	loop.HeadMoved = moved && loop.approved()
	loop.Passes, loop.Brief = shippingProgress(ctx, db, rec.ID, loop.active())
	return loop
}

// shippingLayers adds a loop's pull requests as the one cache has them
// (prStatuses), with its record's word for what was never read, and says
// whether an open one moved past the head the review approved.
func (c *ReviewRunCaller) shippingLayers(ctx context.Context, rec *store.ReviewLoop, loop *ShippingLoop) bool {
	layers, _ := c.engine.db.ListReviewLoopPRs(ctx, rec.ID)
	moved, states := false, []string{}
	statuses := layerStatusViews(ctx, c.engine.db, rec.Repo, layers)
	for _, layer := range layers {
		row := ShippingLayer{ReviewRunLayer: runLayer(rec.Repo, layer, statuses[layer.Number])}
		row.FailingChecks = row.Status.Failing
		loop.Layers = append(loop.Layers, row)
		if row.State != "" && row.State != "open" {
			continue
		}
		states = append(states, row.Status.Checks)
		if layer.CleanHead != "" && row.Status.ReadAt != "" && row.Status.Head != layer.CleanHead {
			moved = true
		}
		if len(states) == 1 || row.Status.ReadAt < loop.ReadAt {
			loop.ReadAt = row.Status.ReadAt
		}
	}
	for _, state := range []string{ShippingChecksFailing, ShippingChecksPending, CheckCancelled, "", ShippingChecksPassing} {
		if slices.Contains(states, state) {
			loop.Checks = state
			break
		}
	}
	if loop.Checks == CheckCancelled {
		loop.Checks = ShippingChecksPending // it waits for a re-run
	}
	return moved
}

// runLayer is a loop's pull request as its record keeps it, and where it
// stands as the one cache has it.
func runLayer(repo string, layer store.ReviewLoopPR, status *PRStatus) ReviewRunLayer {
	url := layer.URL
	if url == "" {
		url = "https://github.com/" + repo + "/pull/" + strconv.Itoa(layer.Number)
	}
	out := ReviewRunLayer{Number: layer.Number, URL: url, Title: layer.Title, State: layer.State, Draft: layer.Draft,
		DraftedByLegato: layer.LegatoDraftedAt, DraftProblem: layer.DraftProblem}
	if status == nil {
		status = &PRStatus{Number: layer.Number, State: firstNonEmpty(layer.State, "open"), Draft: layer.Draft}
	} else {
		out.State, out.Draft = status.State, status.Draft
	}
	out.Status = status.View()
	out.ChecksOnBase = out.Status.OnBase
	return out
}

// layerStatusViews are the kept statuses of a loop's layers, by number.
func layerStatusViews(ctx context.Context, db *store.Store, repo string, layers []store.ReviewLoopPR) map[int]*PRStatus {
	numbers := make([]int, 0, len(layers))
	for _, layer := range layers {
		numbers = append(numbers, layer.Number)
	}
	out := map[int]*PRStatus{}
	for number, status := range prStatuses(ctx, db, repo, numbers) {
		out[number] = &status
	}
	return out
}

// layersEnded is the outcome of a stack GitHub has every layer of merged
// or closed: merged when every layer merged, else closed; "" while one is
// open or before any was read.
func layersEnded(layers []ShippingLayer) string {
	if len(layers) == 0 {
		return ""
	}
	outcome := ReviewOutcomeMerged
	for _, layer := range layers {
		switch layer.State {
		case "merged":
		case "closed":
			outcome = ReviewOutcomeClosed
		default:
			return ""
		}
	}
	return outcome
}

// shippingPhase is where a loop stands, from its record and the run page's
// details of it.
func shippingPhase(rec *store.ReviewLoop, d ReviewRunDetails, chain []store.WorkflowRun) string {
	if rec.State != store.ReviewLoopOpenState {
		if rec.Outcome == ReviewOutcomeApproved {
			// Any run up the chain of calls that still runs waits on it.
			for _, run := range chain {
				if runLive(run.Status) {
					return ShippingWaitingForMerge
				}
			}
		}
		return ShippingEnded
	}
	switch {
	case d.Phase == ReviewPhaseStuck || rec.Phase == ReviewPhaseStuck:
		return ShippingStuck
	case stewarding(rec) && rec.Held:
		return ShippingHeld
	case d.AuthorAway != nil:
		return ShippingAuthorAway
	case d.Phase == ReviewPhaseReviewing:
		return ShippingReviewing
	case d.Phase == ReviewPhaseWaitingForAuthor:
		return ShippingChangesRequested
	case d.Phase == ReviewPhaseClean && stewarding(rec):
		return ShippingWatching
	case d.Phase == ReviewPhaseClean:
		return ShippingApproved
	case d.Phase == ReviewPhaseAuthor && rec.Pass == 0 && rec.HandoffID != "":
		return ShippingAuthoring
	}
	return ShippingReviewing
}

// closedSummary is what a closed loop's row says. A loop that ended because
// its pull requests merged or closed says what each became, as GitHub last
// said (LEG-787), and its outcome's word while one was never read ended.
func closedSummary(phase, outcome string, layers []ShippingLayer) string {
	if phase == ShippingWaitingForMerge {
		return "Approved · waiting for the merge"
	}
	if outcome == ReviewOutcomeMerged || outcome == ReviewOutcomeClosed {
		if said := layersSummary(layers); said != "" {
			return said
		}
	}
	words := map[string]string{
		ReviewOutcomeApproved: "Approved", ReviewOutcomeMerged: "Merged", ReviewOutcomeClosed: "Closed, not merged",
		ReviewOutcomeEnded: "Ended", ReviewOutcomeStuck: "Ended while stuck", ReviewOutcomeCancelled: "Cancelled", StewardWokeIdle: "Ended idle",
	}
	if w, ok := words[outcome]; ok {
		return w
	}
	return "Ended"
}

// layersSummary says what became of a loop's pull requests: Merged, Closed,
// not merged, or each by number when some merged and some closed; "" while
// one is not known to have ended.
func layersSummary(layers []ShippingLayer) string {
	counts, each := map[string]int{}, make([]string, 0, len(layers))
	for _, layer := range layers {
		words := map[string]string{"merged": "merged", "closed": "closed, not merged"}[layer.State]
		if words == "" {
			return ""
		}
		counts[layer.State]++
		each = append(each, fmt.Sprintf("#%d %s", layer.Number, words))
	}
	switch {
	case len(layers) == 0:
		return ""
	case counts["merged"] == len(layers):
		return "Merged"
	case counts["closed"] == len(layers):
		return "Closed, not merged"
	}
	return strings.Join(each, " · ")
}

// runLive says a run's status is not an end.
func runLive(status string) bool {
	return status != "" && !slices.Contains(endedRunStatuses, status)
}

// endedRunStatuses are the statuses of a run that has ended.
var endedRunStatuses = []string{"succeeded", "failed", "cancelled", WorkflowRunStopped}

// runChain is a run and its parents, the run first; empty when the run is
// not found.
func (c *ReviewRunCaller) runChain(ctx context.Context, runID string) []store.WorkflowRun {
	var chain []store.WorkflowRun
	for id := runID; id != "" && len(chain) < 8; {
		view, err := c.engine.db.GetWorkflowRun(ctx, id)
		if err != nil {
			break
		}
		chain = append(chain, view.Run)
		id = view.Run.ParentRunID
	}
	return chain
}

// waitingRunStep is the path of the step a run waits at, and whether it
// waits on its review loop (so the loop's actions go to it): the run's
// current step while an attempt of it waits, else its newest waiting
// review step; "" when none waits.
func waitingRunStep(ctx context.Context, db *store.Store, runID string) (string, bool) {
	if runID == "" {
		return "", false
	}
	view, err := db.GetWorkflowRun(ctx, runID)
	if err != nil {
		return "", false
	}
	path := ""
	for i := len(view.Attempts) - 1; i >= 0; i-- {
		attempt := view.Attempts[i]
		if attempt.Status != WorkflowStepWaiting {
			continue
		}
		if attempt.Path == view.Run.CurrentStepID {
			return attempt.Path, reviewWaitingSteps[attempt.ExecutorType]
		}
		if path == "" && reviewWaitingSteps[attempt.ExecutorType] {
			path = attempt.Path
		}
	}
	return path, path != ""
}

// waitingLoopStep is the path of a run's newest waiting step that waits on
// its loop, "" when none does.
func waitingLoopStep(ctx context.Context, db *store.Store, runID string) string {
	if runID == "" {
		return ""
	}
	view, err := db.GetWorkflowRun(ctx, runID)
	if err != nil {
		return ""
	}
	for i := len(view.Attempts) - 1; i >= 0; i-- {
		attempt := view.Attempts[i]
		if attempt.Status == WorkflowStepWaiting && reviewWaitingSteps[attempt.ExecutorType] {
			return attempt.Path
		}
	}
	return ""
}

// checkName is a check item's check: its ID is k-<pr>-<name>.
func checkName(item store.ReviewLoopItem) string {
	prefix := "k-" + strconv.Itoa(item.PR) + "-"
	if name, ok := strings.CutPrefix(item.ID, prefix); ok && name != "" {
		return name
	}
	return item.Title
}

// shippingTask is the board task a loop's pull requests belong to: the
// loop's owner (workOwners), none for a loop tied to no work.
func (c *ReviewRunCaller) shippingTask(ctx context.Context, rec *store.ReviewLoop) *ShippingTask {
	owner := newWorkOwners(c.engine.db).reviewLoop(ctx, rec)
	if owner.Task == "" {
		return nil
	}
	task, err := c.engine.db.GetTask(ctx, owner.Task)
	if err != nil {
		return &ShippingTask{ID: owner.Task}
	}
	return &ShippingTask{ID: owner.Task, Title: task.Title}
}

// shippingAuthor is an author task and what its agent is doing.
func (c *ReviewRunCaller) shippingAuthor(ctx context.Context, taskID string) *ShippingAuthor {
	author := &ShippingAuthor{Task: taskID, State: ShippingAuthorStopped}
	if task, err := c.engine.db.GetTask(ctx, taskID); err == nil && task != nil {
		author.Title = task.Title
	}
	if session, err := c.authorSession(ctx, taskID); err == nil && session != nil && session.Status == "running" {
		author.State = session.Activity
		if author.State == "" {
			author.State = "idle"
		}
		// The wait on the Reeve is shown as the agent lists show it: not
		// when the agent is finished, works, or waits on the operator.
		agent := storedAgent(ctx, c.engine.db, *session, func() bool {
			return reeveReachableIn(ctx, c.engine.db, c.opts.ReeveWakes)
		}, c.engine.opts.Now())
		if wait := agent.WaitingOnReeve(); wait != "" {
			author.State, author.ReeveSince, author.ReeveWait = ShippingAuthorReeve, session.ReeveWaitSince, wait
		}
	}
	return author
}
