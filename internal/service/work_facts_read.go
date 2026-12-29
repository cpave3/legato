package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// workLoopKept is how long a closed loop is read. It ends an item's day
// (done), and counts as its progress; past the week it does neither, and
// only one that approved a pull request still open is read (ready_to_merge,
// needs_review, landing).
const workLoopKept = 7 * 24 * time.Hour

// ticketReadKey is the instance value that keeps when a provider's tickets
// were last synced.
func ticketReadKey(provider string) string { return "tickets.read_at." + provider }

// workFactsReader reads the facts of some cards at once: each kind of
// thread is one query over all of them, so a sweep costs little more than
// one card.
type workFactsReader struct {
	db  *store.Store
	now time.Time
	// wakes is reeve.watch.wake, for the glance of an agent that waits on
	// the Reeve.
	wakes bool

	facts map[string]*WorkFacts
	// unread are the cards that could not be read, and why.
	unread map[string]error
	// threads are the cards' threads by kind, with the card of each.
	threads map[string]map[string]string
	// loops are those read, owners their cards.
	loops  map[string]*store.ReviewLoop
	owners map[string]string
	layers map[string][]store.ReviewLoopPR
	// sessions are the agents that run or are interrupted.
	sessions workSessions
}

// readWorkFacts reads the facts of the given cards, by ID. A card that is
// archived or gone has none. One with a thread that cannot be read has none
// either, and is among unread with why: it stops no other's.
func readWorkFacts(ctx context.Context, db *store.Store, now time.Time, wakes bool, ids []string) (facts map[string]*WorkFacts, unread map[string]error, err error) {
	r := &workFactsReader{db: db, now: now.UTC(), wakes: wakes, facts: map[string]*WorkFacts{}, unread: map[string]error{}, threads: map[string]map[string]string{}, owners: map[string]string{}, loops: map[string]*store.ReviewLoop{}}
	for _, step := range []func(context.Context, []string) error{
		r.readCards, r.readThreads, r.readSessions, r.readPRs, r.readLoops, r.readLoopAuthors, r.readRuns, r.readAgents, r.readPlans, r.readBriefs, r.readTours, r.readAsks, r.readAway, r.readHandoffs, r.readSwarms, r.readStallActs, r.readParks,
	} {
		if err := step(ctx, ids); err != nil {
			return nil, nil, err
		}
	}
	for id := range r.unread {
		delete(r.facts, id)
	}
	return r.facts, r.unread, nil
}

// skip leaves out a card one of whose threads could not be read, when err
// says so. Once the reading itself is over, nothing can be.
func (r *workFactsReader) skip(ctx context.Context, f *WorkFacts, thread string, err error) error {
	if err != nil && r.unread[f.TaskID] == nil {
		r.unread[f.TaskID] = fmt.Errorf("%s: %w", thread, err)
	}
	return ctx.Err()
}

// of are the IDs of the cards' threads of a kind, sorted.
func (r *workFactsReader) of(kind string) []string {
	return slices.Sorted(maps.Keys(r.threads[kind]))
}

// card is the facts of the card a thread belongs to, nil for another's.
func (r *workFactsReader) card(kind, thread string) *WorkFacts {
	return r.facts[r.threads[kind][thread]]
}

func (r *workFactsReader) readCards(ctx context.Context, ids []string) error {
	cards, err := r.db.ListWorkCards(ctx, ids)
	if err != nil {
		return err
	}
	for _, c := range cards {
		f := &WorkFacts{TaskID: c.ID, ReadAt: r.now, Card: WorkCardFact{Key: c.ID, Title: c.Title, Column: c.Column, Ephemeral: c.Ephemeral,
			Done: strings.EqualFold(c.Column, "Done"), EnteredAt: storeTime(firstNonEmpty(c.EnteredAt, c.CreatedAt)), ReadAt: r.now}}
		if c.RemoteID != "" {
			f.Card.Key = strings.TrimSpace(c.RemoteID)
		}
		if c.Provider != "" {
			f.Ticket = &WorkTicketFact{Provider: c.Provider, Key: f.Card.Key, BlockedBy: splitList(parseRemoteMeta(c.RemoteMeta).BlockedBy)}
		}
		r.facts[c.ID] = f
		if meta := strings.TrimSpace(strValue(c.RemoteMeta)); meta != "" && !json.Valid([]byte(meta)) {
			r.unread[c.ID] = errors.New("its ticket's fields are no JSON")
		}
	}
	return r.readTicketTimes(ctx)
}

func (r *workFactsReader) readTicketTimes(ctx context.Context) error {
	read := map[string]time.Time{}
	for _, f := range r.facts {
		if f.Ticket == nil {
			continue
		}
		provider := f.Ticket.Provider
		if _, known := read[provider]; !known {
			at, err := r.db.GetInstanceValue(ctx, ticketReadKey(provider))
			if err != nil {
				return err
			}
			read[provider] = storeTime(at)
		}
		f.Ticket.ReadAt = read[provider]
	}
	return nil
}

func (r *workFactsReader) readThreads(ctx context.Context, _ []string) error {
	links, err := r.db.ListWorkLinksOfTasks(ctx, slices.Sorted(maps.Keys(r.facts)))
	for _, l := range links {
		if r.threads[l.Kind] == nil {
			r.threads[l.Kind] = map[string]string{}
		}
		r.threads[l.Kind][l.ThreadID] = l.TaskID
	}
	return err
}

func (r *workFactsReader) readPRs(ctx context.Context, _ []string) error {
	places, err := r.db.ListWorkPRsByID(ctx, r.of(store.WorkLinkPR))
	if err != nil {
		return err
	}
	prs := workPRPlaces(places)
	numbers := map[string][]int{}
	for _, named := range prs {
		numbers[named[0].Repo] = append(numbers[named[0].Repo], named[0].Number)
	}
	rows, taken := map[string]map[int]store.PRStatusRow{}, map[string]map[string][]int64{}
	for repo, of := range numbers {
		if taken[repo], err = r.db.CheckRunSeconds(ctx, repo); err != nil {
			return err
		}
		if rows[repo], err = r.db.PRStatuses(ctx, repo, of); err != nil {
			return err
		}
	}
	for _, id := range slices.Sorted(maps.Keys(prs)) {
		if f := r.card(store.WorkLinkPR, id); f != nil {
			named := prs[id]
			f.PRs = append(f.PRs, prFact(named, rows[named[0].Repo][named[0].Number], taken[named[0].Repo]))
		}
	}
	return nil
}

// prFact is a pull request as the cache has it, else as the places that
// name it do, not read yet.
func prFact(places []store.WorkPR, row store.PRStatusRow, taken map[string][]int64) WorkPRFact {
	status, read := keptStatus(row)
	if !read {
		status = PRStatus{Repo: places[0].Repo, Number: places[0].Number, Title: workPRTitle(places)}
	}
	if status.State == "" {
		status.State = firstNonEmpty(workPRState(places), "open")
	}
	return WorkPRFact{Repo: status.Repo, Number: status.Number, Title: status.Title, URL: status.URL, State: status.State, Draft: status.Draft,
		Head: status.Head, HeadBranch: status.HeadBranch, BaseBranch: status.BaseBranch, Verdict: status.Verdict(), Stale: status.Stale,
		Failing: status.named(CheckFailing, false), FailingOnBase: status.named(CheckFailingOnBase, false), MergeState: status.MergeState, Running: runningChecks(status, taken),
		RequiredApprovals: status.RequiredApprovals, ApprovedAtHead: status.ApprovedAtHead, AutoMerge: status.AutoMerge, InMergeQueue: status.InMergeQueue, Author: status.Author, ApprovedBy: status.ApprovedBy, ReadAt: status.ReadAt.UTC(), ChangedAt: storeTime(row.ChangedAt)}
}

// loopIDs are the cards' loops, and those that hold their pull requests:
// open, closed of late, or what approves one that is open.
func (r *workFactsReader) loopIDs(ctx context.Context) ([]string, error) {
	holding, err := r.db.WorkLoopIDsOfPRs(ctx, r.of(store.WorkLinkPR))
	if err != nil {
		return nil, err
	}
	recent, err := r.db.WorkLoopIDsSince(ctx, append(r.of(store.WorkLinkLoop), holding...), r.now.Add(-workLoopKept))
	if err != nil {
		return nil, err
	}
	var open []string
	for _, f := range r.facts {
		for _, pr := range f.openPRs() {
			open = append(open, WorkPRID(pr.Repo, pr.Number))
		}
	}
	approving, err := r.db.ApprovedWorkLoopIDsOfPRs(ctx, open)
	ids := append(recent, approving...)
	slices.Sort(ids)
	return slices.Compact(ids), err
}

// readLoops reads the cards' loops, with their layers and passes.
func (r *workFactsReader) readLoops(ctx context.Context, _ []string) error {
	ids, err := r.loopIDs(ctx)
	if err != nil {
		return err
	}
	links, err := r.db.ListWorkLinksOf(ctx, store.WorkLinkLoop, ids)
	if err != nil {
		return err
	}
	for _, l := range links {
		r.owners[l.ThreadID] = l.TaskID
	}
	loops, err := r.db.ListReviewLoopsByID(ctx, ids)
	if err != nil {
		return err
	}
	layers, err := r.db.ListLayersOfReviewLoops(ctx, ids)
	if err != nil {
		return err
	}
	r.layers = map[string][]store.ReviewLoopPR{}
	for _, layer := range layers {
		r.layers[layer.LoopID] = append(r.layers[layer.LoopID], layer)
	}
	passes, err := r.readPasses(ctx, ids)
	for i := range loops {
		r.loops[loops[i].ID] = &loops[i]
		r.addLoop(&loops[i], passes[loops[i].ID])
	}
	return err
}

// readPasses are the passes of loops, by loop.
func (r *workFactsReader) readPasses(ctx context.Context, loopIDs []string) (map[string][]WorkPassFact, error) {
	rows, err := r.db.ListWorkPassRows(ctx, loopIDs)
	passes := map[string][]WorkPassFact{}
	for _, p := range rows {
		fact := WorkPassFact{Pass: p.Pass, State: p.State, Verdict: p.Verdict, Reason: p.Reason,
			StartedAt: storeTime(p.StartedAt), EndedAt: storeTime(p.EndedAt)}
		for _, pin := range p.Pins {
			fact.Posted = append(fact.Posted, WorkPinFact{PR: pin.Number, Head: pin.HeadSHA, Event: pin.Event})
		}
		passes[p.LoopID] = append(passes[p.LoopID], fact)
	}
	return passes, err
}

// addLoop gives a loop to the card it belongs to and to those whose pull
// requests it holds.
func (r *workFactsReader) addLoop(rec *store.ReviewLoop, passes []WorkPassFact) {
	fact := r.loopFact(rec)
	fact.Passes = passes
	given := map[*WorkFacts]bool{nil: true}
	cards := []*WorkFacts{r.facts[fact.Owner]}
	for _, layer := range r.layers[rec.ID] {
		cards = append(cards, r.card(store.WorkLinkPR, WorkPRID(rec.Repo, layer.Number)))
	}
	for _, f := range cards {
		if given[f] {
			continue
		}
		given[f] = true
		f.Loops = append(f.Loops, fact)
		if fact.Open && fact.Owner == f.TaskID {
			r.addLoopWaits(f, rec)
		}
	}
}

func (r *workFactsReader) loopFact(rec *store.ReviewLoop) WorkLoopFact {
	// As confirmed has it: at its clean pass, confirmed at GitHub's heads, and
	// not sent back to review since.
	stands := (rec.Phase == ReviewPhaseClean || rec.Phase == ReviewPhaseStuck) && !rec.ConfirmClean && approvedAtConfirm(rec)
	fact := WorkLoopFact{ID: rec.ID, Owner: r.owners[rec.ID], Repo: rec.Repo, Open: rec.State == store.ReviewLoopOpenState, Phase: rec.Phase,
		Outcome: rec.Outcome, Reason: rec.Reason, Approved: stands && rec.Phase == ReviewPhaseClean, ApprovalStands: stands, AgentAuthor: rec.AgentAuthor, AuthorTask: rec.AuthorTask, HostTask: rec.HostTask, ReviewerTask: reviewerTaskFact(rec),
		RunID: rec.RunID, HandoffID: rec.HandoffID, Pass: rec.Pass, MaxPasses: rec.MaxPasses, Stewarding: stewarding(rec), Held: rec.Held,
		LastWake: rec.LastWake, HumanGate: humanGate(rec), AuthorAway: rec.AwayWhy, LastWakeAt: storeTime(rec.LastWakeAt),
		CreatedAt: storeTime(rec.CreatedAt), ConfirmedAt: storeTime(rec.ConfirmedAt), ClosedAt: storeTime(rec.ClosedAt), ReadAt: r.now}
	fact.WaitingOn, fact.WaitingSince, fact.AwaySince, fact.DeliveredPass = rec.WaitingOn, storeTime(rec.WaitingSince), storeTime(rec.AwaySince), rec.DeliveredPass
	if rec.Phase == ReviewPhaseWaitingForReviewer {
		fact.WaitingOn, fact.WaitingSince = ReviewWaitingOnReviewerSlot, storeTime(rec.QueuedAt)
	}
	if rec.AwaySince != "" && fact.AuthorAway == "" {
		fact.AuthorAway = "it could not be told"
	}
	for _, layer := range r.layers[rec.ID] {
		fact.Layers = append(fact.Layers, WorkLayerFact{Number: layer.Number, State: layer.State, CleanHead: layer.CleanHead,
			PinnedHead: layer.PinnedHead, AuthorTask: layer.AuthorTask})
	}
	return fact
}

func (r *workFactsReader) addLoopWaits(f *WorkFacts, rec *store.ReviewLoop) {
	if rec.Phase == ReviewPhaseWaitingForReviewer {
		r.wait(f, WorkWaitReviewerSlot, rec.ID, "", rec.QueuedAt)
	}
	if rec.AwaySince != "" {
		r.wait(f, WorkWaitAuthor, rec.ID, rec.AwayWhy, rec.AwaySince)
	}
}

func (r *workFactsReader) wait(f *WorkFacts, reason, thread, detail, since string) {
	f.Waits = append(f.Waits, WorkWaitFact{Reason: reason, Thread: thread, Detail: detail, Since: storeTime(since), ReadAt: r.now})
}

func (r *workFactsReader) readRuns(ctx context.Context, _ []string) error {
	runs, err := r.db.ListWorkRunRows(ctx, r.of(store.WorkLinkRun))
	if err != nil {
		return err
	}
	holds, err := r.db.ListWorkflowStepHolds(ctx)
	if err != nil {
		return err
	}
	for _, run := range runs {
		f := r.card(store.WorkLinkRun, run.ID)
		if f == nil {
			continue
		}
		fact := WorkRunFact{ID: run.ID, Workflow: run.Workflow, Title: run.Title, Status: run.Status, Live: runLive(run.Status),
			CurrentStep: run.CurrentStep, ParentRunID: run.ParentRunID, Error: run.Error, CreatedAt: storeTime(run.CreatedAt),
			CompletedAt: storeTime(run.CompletedAt), ProgressAt: storeTime(run.ProgressAt), ReadAt: r.now}
		if fact.Live {
			fact.Steps, err = r.liveSteps(ctx, run.ID)
			if err := r.skip(ctx, f, "run "+run.ID, err); err != nil {
				return err
			}
			r.addStepWaits(f, &fact, holds)
		}
		f.Runs = append(f.Runs, fact)
	}
	return nil
}

// settledSteps are the statuses of a step that is not under way nor stopped.
var settledSteps = []string{"pending", "succeeded", "skipped", "cancelled"}

// liveSteps are the steps of a live run that are under way or stopped.
func (r *workFactsReader) liveSteps(ctx context.Context, runID string) ([]WorkStepFact, error) {
	view, err := r.db.GetWorkflowRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	workflows := &WorkflowService{store: r.db}
	workflows.markMoot(ctx, view)
	var out []WorkStepFact
	for _, step := range view.Steps {
		if slices.Contains(settledSteps, step.Status) {
			continue
		}
		fact := WorkStepFact{Path: step.Path, Title: step.Title, Type: step.ExecutorType, Status: step.Status, Mode: reviewWaitMode(step), Error: step.Error, Moot: step.Moot,
			WaitsForAgent: step.Status == "waiting_manual" && waitsForAgentToEnd(view.Run) && workflows.taskHasRunningAgent(ctx, view.Run.TaskID),
			StartedAt:     storeTime(strValue(step.StartedAt)), EndedAt: storeTime(strValue(step.CompletedAt)),
			ErrorCode: step.ErrorCode, EndsOnEnd: endsOnEnd(step), OnLoop: step.Status == WorkflowStepWaiting && reviewWaitingSteps[step.ExecutorType]}
		fact.PR = waitedMerge(view, step)
		if (step.Status == "waiting_agent" || step.Status == "suspended") && workflowAgentStep(step.ExecutorType) {
			r.stepAgent(view, &fact)
		}
		out = append(out, fact)
	}
	return out, nil
}

// waitedMerge is the pull request a step waits to merge, "" for another step.
func waitedMerge(view *store.WorkflowRunView, step store.WorkflowStep) string {
	if step.ExecutorType != PRWaitStepType || step.Status != WorkflowStepWaiting {
		return ""
	}
	with, _ := stepWith(view, step.Path)
	target, err := prWaitTarget(with)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s#%d", target.repo, target.number)
}

// addStepWaits adds what a run's steps wait for: their service (not the
// operator, nor a child run or a review loop, which are threads themselves),
// or the managed hooks of an agent that signalled.
func (r *workFactsReader) addStepWaits(f *WorkFacts, run *WorkRunFact, holds []store.WorkflowStepHold) {
	for _, step := range run.Steps {
		thread := step.Type == workflowengine.GateStepType || step.Type == workflowengine.WorkflowRunStepType || reviewWaitingSteps[step.Type]
		if step.Status == WorkflowStepWaiting && !thread {
			f.Waits = append(f.Waits, WorkWaitFact{Reason: WorkWaitStep, Thread: run.ID + ":" + step.Path, Detail: step.Type, Since: step.StartedAt, ReadAt: r.now})
		}
	}
	for _, hold := range holds {
		if hold.RunID == run.ID {
			r.wait(f, WorkWaitHookGate, run.ID+":"+hold.Path, hold.Signal, hold.HeldAt)
		}
	}
}

func (r *workFactsReader) readAgents(ctx context.Context, _ []string) error {
	reachable := sync.OnceValue(func() bool { return reeveReachableIn(ctx, r.db, r.wakes) })
	for _, s := range r.sessions.all {
		f := r.card(store.WorkLinkAgent, s.ExecutionID)
		if f == nil {
			continue
		}
		since, wait := sessionReeveWait(s, reachable, r.now)
		fact := WorkAgentFact{ExecutionID: s.ExecutionID, TaskID: s.TaskID, Slot: s.Slot, Kind: s.AgentKind, Status: s.Status, Activity: s.Activity,
			Stage: s.WorkStage, StageReason: s.WorkStageReason, StageSince: storeTime(s.WorkStageSince), StartKind: s.StartKind,
			RunID: s.WorkflowRunID, StartedAt: storeTime(s.StartedAt), ReadAt: r.now,
			ActivityAt: storeTime(s.ActivityAt), Held: s.HeldMessages, WorkToolFact: toolFact(s),
			Glance: Glance(GlanceInput{Status: s.Status, Activity: s.Activity, NeedsItems: s.OpenItems - s.OpenDoneItems,
				PlanPending: s.PlanPending, Stage: s.WorkStage, ReeveWait: wait})}
		f.Agents = append(f.Agents, fact)
		if since != nil && s.Status == "running" {
			f.Waits = append(f.Waits, WorkWaitFact{Reason: WorkWaitReeve, Thread: s.ExecutionID, Detail: wait, Since: since.UTC(), ReadAt: r.now})
		}
	}
	return nil
}

func (r *workFactsReader) readPlans(ctx context.Context, ids []string) error {
	plans, err := r.db.ListWorkPlanRows(ctx, r.of(store.WorkLinkPlan))
	if err != nil {
		return err
	}
	// A design belongs to its card for good, so it is read by the card.
	designs, err := r.db.ListWorkDesignRows(ctx, ids)
	if err != nil {
		return err
	}
	gated, err := gatedSubjects(ctx, r.db)
	if err != nil {
		return err
	}
	for _, d := range designs {
		if f := r.facts[d.TaskID]; f != nil {
			fact := WorkPlanFact{ID: WorkDesignPrefix + d.ID, Title: d.Title, Status: d.Status, Revision: d.Revision, Design: true, Gated: gated["design:"+d.ID], UpdatedAt: storeTime(d.UpdatedAt), ReadAt: r.now}
			if author := firstNonEmpty(d.AuthorTaskID, d.TaskID); d.AuthorSlot == "" || d.AuthorSlot == store.SlotMain {
				fact.ExecutionID = r.sessions.main[author].ExecutionID
			}
			f.Plans = append(f.Plans, fact)
		}
	}
	for _, p := range plans {
		if f := r.card(store.WorkLinkPlan, p.ID); f != nil {
			f.Plans = append(f.Plans, WorkPlanFact{ID: p.ID, ExecutionID: r.sessions.main[p.TaskID].ExecutionID, Title: p.Title, Status: p.Status, Revision: p.Revision, Gated: gated["plan:"+p.ID], UpdatedAt: storeTime(p.UpdatedAt), ReadAt: r.now})
		}
	}
	pending, err := r.db.ListAllPendingPlans(ctx)
	for _, p := range pending {
		if f := r.facts[p.ParentTaskID]; f != nil {
			f.Plans = append(f.Plans, WorkPlanFact{ID: "swarm:" + p.ParentTaskID, ExecutionID: r.sessions.main[p.ParentTaskID].ExecutionID, Title: f.Card.Title, Status: "proposed", Swarm: true,
				UpdatedAt: storeTime(p.CreatedAt), ReadAt: r.now})
		}
	}
	return err
}

// readBriefs reads the cards' briefs, and queues each loop's newest ready
// one until the operator is done with it.
func (r *workFactsReader) readBriefs(ctx context.Context, _ []string) error {
	briefs, err := r.db.ListWorkBriefRows(ctx, r.of(store.WorkLinkBrief))
	if err != nil {
		return err
	}
	for _, b := range briefs {
		f := r.card(store.WorkLinkBrief, b.ID)
		if f == nil {
			continue
		}
		fact := WorkBriefFact{ID: b.ID, LoopID: b.LoopID, Revision: b.Revision, State: b.State, Dismissed: b.QueueDone, EndedAt: storeTime(b.EndedAt), ReadAt: r.now}
		if b.Newest && b.State == BriefReady {
			if err := r.skip(ctx, f, "brief "+b.ID, r.readBriefItems(ctx, f, &fact)); err != nil {
				return err
			}
			if !b.QueueDone || fact.HoldsGate {
				f.Queue = append(f.Queue, WorkQueueFact{Kind: ReviewQueueBrief, ID: b.ID, Pending: fact.Pending, ReadyAt: fact.EndedAt, ReadAt: r.now})
			}
		}
		f.Briefs = append(f.Briefs, fact)
	}
	return nil
}

// readBriefItems says how much of a ready brief waits, and whether its
// loop's gate does.
func (r *workFactsReader) readBriefItems(ctx context.Context, f *WorkFacts, fact *WorkBriefFact) error {
	loop := r.loops[fact.LoopID]
	items, err := r.db.ListReviewBriefItems(ctx, fact.ID)
	fact.Pending = briefPending(items)
	fact.HoldsGate = loop != nil && fact.Pending > 0 && (briefHoldsGate(loop, fact.Pending) || f.waitsOnBrief(loop))
	return err
}

// waitsOnBrief says a step of a loop's run waits for the loop's brief.
func (f *WorkFacts) waitsOnBrief(loop *store.ReviewLoop) bool {
	for _, run := range f.Runs {
		for _, step := range run.Steps {
			if run.ID == loop.RunID && step.Mode == ReviewWaitModeBrief && step.Status == WorkflowStepWaiting {
				return true
			}
		}
	}
	return false
}

// reviewWaitMode is what a review wait step waits for, "" for another step.
func reviewWaitMode(step store.WorkflowStep) string {
	if step.ExecutorType != ReviewWaitStepType {
		return ""
	}
	var with map[string]any
	if json.Unmarshal([]byte(step.ResolvedInputsJSON), &with) != nil {
		return ""
	}
	return waitMode(ResolvedWorkflowStep{With: with})
}

func (r *workFactsReader) readTours(ctx context.Context, _ []string) error {
	tours, err := r.db.ListReadyReviewTours(ctx, slices.Sorted(maps.Keys(r.facts)))
	if err != nil {
		return err
	}
	for _, tour := range tours {
		f := r.facts[tour.TaskID]
		pending, err := unreviewedTourCount(ctx, r.db, tour.ID)
		if err := r.skip(ctx, f, "tour "+tour.ID, err); err != nil {
			return err
		}
		if pending > 0 {
			f.Queue = append(f.Queue, WorkQueueFact{Kind: ReviewQueueTour, ID: tour.ID, Pending: pending, ReadyAt: storeTime(strValue(tour.ReadyAt)), ReadAt: r.now})
		}
	}
	return nil
}

func (r *workFactsReader) readAsks(ctx context.Context, _ []string) error {
	approvals, err := r.db.ListApprovals(ctx, store.ApprovalFilter{Status: store.ApprovalPending})
	if err != nil {
		return err
	}
	for _, a := range approvals {
		if f := r.card(store.WorkLinkApproval, a.ID); f != nil {
			f.Asks = append(f.Asks, WorkAskFact{Kind: WorkAskApproval, ID: a.ID, Source: a.Source, Title: a.Title, ExecutionID: a.ExecutionID,
				CreatedAt: storeTime(a.CreatedAt), ReadAt: r.now})
		}
	}
	items, err := r.db.ListOpenOperatorItems(ctx)
	for _, item := range items {
		if f := r.card(store.WorkLinkOperatorItem, item.ID); f != nil {
			f.Asks = append(f.Asks, WorkAskFact{Kind: WorkAskOperatorItem, ID: item.ID, Source: item.Kind, Title: item.Title, ExecutionID: item.ExecutionID,
				CreatedAt: storeTime(item.CreatedAt), ReadAt: r.now})
		}
	}
	return err
}

// readAway reads the cards away on workers, and when those were heard.
func (r *workFactsReader) readAway(ctx context.Context, ids []string) error {
	away, err := r.db.ListOpenAwayTasksOf(ctx, ids)
	if err != nil || len(away) == 0 {
		return err
	}
	workers, err := r.db.ListAllWorkers(ctx)
	heard := map[string]time.Time{}
	for _, w := range workers {
		heard[w.InstanceID] = storeTime(strValue(w.LastPullAt))
	}
	for _, a := range away {
		if f := r.facts[a.TaskID]; f != nil {
			view := awayTaskFromRow(a)
			f.Away = &WorkAwayFact{HandoffID: a.HandoffID, Worker: firstNonEmpty(a.WorkerName, a.WorkerInstanceID), WorkerID: a.WorkerInstanceID,
				State: a.State, View: view.View, Ended: awayEnded(view), Why: awayWhy(view), Work: view.Work, ReadAt: heard[a.WorkerInstanceID]}
		}
	}
	return err
}

// awayEnded is how a worker ended a handoff, "" while it has it.
func awayEnded(a AwayTask) string {
	switch {
	case a.LostAt != "":
		return AwayViewLost
	case a.State == store.HandoffFailed:
		return AwayViewFailed
	case a.State == store.HandoffDone:
		return AwayViewDone
	}
	return ""
}

// awayWhy is why a worker failed a handoff, or how it was lost.
func awayWhy(a AwayTask) string {
	switch awayEnded(a) {
	case AwayViewLost:
		return cutBytes(plainText(a.Lost), keptWorkText)
	case AwayViewFailed:
		return cutBytes(plainText(a.Failure), keptWorkText)
	}
	return ""
}

// readHandoffs reads the cards a main handed to this worker.
func (r *workFactsReader) readHandoffs(ctx context.Context, _ []string) error {
	open, err := r.db.ListOpenHandoffs(ctx)
	for _, h := range open {
		f := r.facts[h.TaskID]
		if f == nil {
			continue
		}
		f.Handoff = &WorkHandFact{HandoffID: h.HandoffID, Main: h.MainName, State: h.State, Failure: h.Failure, CreatedAt: storeTime(h.CreatedAt), ReadAt: r.now}
		if h.State == store.HandoffPending {
			r.wait(f, WorkWaitHandoffStart, h.HandoffID, h.Failure, h.CreatedAt)
		}
	}
	return err
}

// readSwarms reads the swarm workers whose dispatch was deferred.
func (r *workFactsReader) readSwarms(ctx context.Context, _ []string) error {
	deferred, err := r.db.ListWorkDeferredDispatches(ctx, slices.Sorted(maps.Keys(r.facts)))
	for _, d := range deferred {
		reason := WorkWaitSwarmSlot
		if d.Kind == "step_deferred" {
			reason = WorkWaitSwarmStep
		}
		r.wait(r.facts[d.ParentTaskID], reason, d.SubtaskID, d.Title, d.Since)
	}
	return err
}

// readParks reads the cards the operator parked.
func (r *workFactsReader) readParks(ctx context.Context, _ []string) error {
	parks, err := r.db.ListWorkParks(ctx, slices.Sorted(maps.Keys(r.facts)))
	for _, park := range parks {
		if park.Complete {
			r.facts[park.TaskID].Park = &WorkParkFact{Reason: park.Reason, At: storeTime(park.ParkedAt), PRs: splitList(park.PRs)}
		}
	}
	return err
}

// storeTime is a time as the store keeps one, UTC, zero for none.
func storeTime(value string) time.Time {
	at, _ := parseStoreTime(value)
	return at.UTC()
}

// reviewerTaskFact is a loop's ReviewerTask as a fact: "" when its reviewer
// runs on its host task, as every loop's did before LEG-774.
func reviewerTaskFact(rec *store.ReviewLoop) string {
	if task := rec.ReviewerTask(); task != rec.HostTask {
		return task
	}
	return ""
}
