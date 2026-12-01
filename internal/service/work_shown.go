package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// What the surfaces beside Mission Control show of the work (LEG-746): the
// board's cards, the agent lists, a run's page and the counts. Each reads
// what the engine keeps, in any process, in one batch for a whole answer,
// and works out no state of its own.

// CardWork is a work item's state as another surface shows it, its fields
// named as the item's. There is none for a parked card.
type CardWork struct {
	TaskID         string    `json:"task_id"`
	Key            string    `json:"key"`
	State          string    `json:"state"`
	Lane           string    `json:"lane,omitempty"`
	Reason         string    `json:"reason,omitempty"`
	Pass           int       `json:"pass,omitempty"`
	LastProgressAt time.Time `json:"last_progress_at,omitzero"`
	// Decision is the one thing the operator decides, of an item in Needs
	// you.
	Decision *CardDecision `json:"decision,omitempty"`
	// Also are its other decisions. A review loop has those of its own alone.
	Also []CardDecision `json:"also,omitempty"`
	// Behind are the sources it rests on past their budgets.
	Behind []string `json:"behind"`
	// Worker is the worker whose state this is, of a card away on one.
	Worker *WorkItemWorker `json:"worker,omitempty"`
	AsOf   time.Time       `json:"as_of"`
}

// CardDecision is a decision as its button needs it.
type CardDecision struct {
	ID        string           `json:"id"`
	Kind      string           `json:"kind"`
	Verb      string           `json:"verb"`
	Target    string           `json:"target"`
	Reason    string           `json:"reason,omitempty"`
	Since     time.Time        `json:"since,omitzero"`
	Choices   []WorkAction     `json:"choices,omitempty"`
	Run       *WorkDecisionRun `json:"run,omitempty"`
	LastKnown bool             `json:"last_known,omitempty"`
	// On is what its choices, or its one act, are taken on, and Waiting what
	// was pressed of it that the truth has not caught up with.
	On      WorkActOn    `json:"on,omitzero"`
	Waiting *WorkWaiting `json:"waiting,omitempty"`
}

// RunWork is what a run's page shows of the work: the item it is tied to, and
// those of its decisions that are this run's, the one that leads first.
type RunWork struct {
	Item      *CardWork      `json:"item,omitempty"`
	Decisions []CardDecision `json:"decisions"`
}

// NeedsYou says whether a decision of its item is the run's, and why: one
// that is sure before one that is last known, which lastKnown says it is.
func (w *RunWork) NeedsYou() (needs bool, reason string, lastKnown bool) {
	if w == nil || len(w.Decisions) == 0 {
		return false, "", false
	}
	lead := w.Decisions[0]
	if i := slices.IndexFunc(w.Decisions, func(d CardDecision) bool { return !d.LastKnown }); i >= 0 {
		lead = w.Decisions[i]
	}
	return true, lead.Reason, lead.LastKnown
}

// ShowRun has a run say whether it needs the operator by its decisions: what
// its own steps wait for says nothing of that. Nil is a run of none.
func (w *RunWork) ShowRun(run *store.WorkflowRun) {
	run.NeedsAttention, run.AttentionReason, run.AttentionLastKnown = w.NeedsYou()
}

// ShowView is ShowRun of a run with its attempts: the newest of each step a
// sure decision is of asks. An attempt keeps why its agent stopped.
func (w *RunWork) ShowView(view *store.WorkflowRunView) {
	if view == nil {
		return
	}
	w.ShowRun(&view.Run)
	steps := w.askedSteps()
	for i := len(view.Attempts) - 1; i >= 0; i-- {
		attempt := &view.Attempts[i]
		attempt.NeedsAttention = steps[attempt.Path]
		delete(steps, attempt.Path)
	}
}

// askedSteps are the paths of the steps a sure decision is of.
func (w *RunWork) askedSteps() map[string]bool {
	steps := map[string]bool{}
	if w == nil {
		return steps
	}
	for _, d := range w.Decisions {
		if d.Run != nil && d.Run.Step != "" && !d.LastKnown {
			steps[d.Run.Step] = true
		}
	}
	return steps
}

// WorkCounts is how many items each lane has, 0 for none, and the rows of
// Needs you as Mission Control counts them.
type WorkCounts struct {
	Lanes    map[string]int
	NeedsYou WorkNeedsYouCount
	// Runs is how many live runs a decision is of.
	Runs int
}

// WorkNeedsYouCount is how many items need the operator for sure, and all
// with those last known.
type WorkNeedsYouCount struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// WorkReader is how a surface reads the work (WorkEngine).
type WorkReader interface {
	CardWork(ctx context.Context, taskIDs []string) (map[string]*CardWork, error)
	AgentWork(ctx context.Context, executionIDs []string) (map[string]*CardWork, error)
	RunWork(ctx context.Context, runIDs []string) (map[string]*RunWork, error)
	WorkCounts(ctx context.Context) (WorkCounts, error)
}

// CardWork is the work of some cards, by card: none for one that is parked,
// or is no work item.
func (e *WorkEngine) CardWork(ctx context.Context, taskIDs []string) (map[string]*CardWork, error) {
	items, err := e.itemsOf(ctx, taskIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*CardWork, len(items))
	for id, item := range items {
		if work := item.shown(); work != nil {
			out[id] = work
		}
	}
	return out, nil
}

// AgentWork is the work of the item each agent is tied to, by execution.
func (e *WorkEngine) AgentWork(ctx context.Context, executionIDs []string) (map[string]*CardWork, error) {
	links, items, err := e.linkedItems(ctx, store.WorkLinkAgent, executionIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*CardWork, len(links))
	for _, link := range links {
		if item := items[link.TaskID]; item != nil {
			if work := item.shown(); work != nil {
				out[link.ThreadID] = work
			}
		}
	}
	return out, nil
}

// RunWork is what some runs show of the work, by run: none for a run tied to
// no work item.
func (e *WorkEngine) RunWork(ctx context.Context, runIDs []string) (map[string]*RunWork, error) {
	links, items, err := e.linkedItems(ctx, store.WorkLinkRun, runIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*RunWork, len(links))
	for _, link := range links {
		item := items[link.TaskID]
		if item == nil {
			continue
		}
		run := &RunWork{Item: item.shown(), Decisions: []CardDecision{}}
		for _, d := range item.decisions() {
			if d.Run != nil && d.Run.ID == link.ThreadID {
				run.Decisions = append(run.Decisions, shownDecision(&d))
			}
		}
		out[link.ThreadID] = run
	}
	return out, nil
}

// WorkCounts is how many items each lane has.
func (e *WorkEngine) WorkCounts(ctx context.Context) (WorkCounts, error) {
	items, err := e.List(ctx)
	if err != nil {
		return WorkCounts{}, err
	}
	rows := needsYou(items.Items)
	runs := map[string]bool{}
	for _, item := range items.Items {
		for _, d := range item.decisions() {
			if d.Run != nil {
				runs[d.Run.ID] = true
			}
		}
	}
	return WorkCounts{Lanes: laneCounts(items.Items), NeedsYou: WorkNeedsYouCount{Min: rows.Min, Max: rows.Max}, Runs: len(runs)}, nil
}

func laneCounts(items []WorkItem) map[string]int {
	lanes := map[string]int{WorkLaneNeedsYou: 0, WorkLaneStalled: 0, WorkLaneBlocked: 0, WorkLaneMoving: 0, WorkLaneDone: 0}
	for _, item := range items {
		if item.Lane != "" {
			lanes[item.Lane]++
		}
	}
	return lanes
}

// linkedItems are the links of some threads that are tied to a card, with
// those cards' items.
func (e *WorkEngine) linkedItems(ctx context.Context, kind string, threadIDs []string) ([]store.WorkLink, map[string]*WorkItem, error) {
	threadIDs = slices.DeleteFunc(slices.Clone(threadIDs), func(id string) bool { return id == "" })
	if len(threadIDs) == 0 {
		return nil, nil, nil
	}
	links, err := e.db.ListWorkLinksOf(ctx, kind, threadIDs)
	if err != nil {
		return nil, nil, err
	}
	links = slices.DeleteFunc(links, func(link store.WorkLink) bool { return link.TaskID == "" })
	cards := make([]string, 0, len(links))
	for _, link := range links {
		cards = append(cards, link.TaskID)
	}
	items, err := e.itemsOf(ctx, cards)
	return links, items, err
}

// itemsOf are some cards' items as they are kept, with what is known only as
// they are served, but for what they unblock.
func (e *WorkEngine) itemsOf(ctx context.Context, taskIDs []string) (map[string]*WorkItem, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	rows, err := e.db.ListWorkItems(ctx, taskIDs)
	if err != nil {
		return nil, err
	}
	workers, err := e.workersOf(ctx)
	if err != nil {
		return nil, err
	}
	swept, err := e.lastSweep(ctx)
	if err != nil {
		return nil, err
	}
	acts, err := e.acts(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*WorkItem, len(rows))
	for _, row := range rows {
		item := e.served(swept, row)
		item.Worker = workers[row.TaskID]
		item.decided(acts)
		out[row.TaskID] = &item
	}
	return out, nil
}

// shown is the item as another surface shows it, nil for a parked one.
func (item *WorkItem) shown() *CardWork {
	if item.State == WorkParked {
		return nil
	}
	work := &CardWork{TaskID: item.TaskID, Key: item.Key, State: item.State, Lane: item.Lane, Reason: item.Reason, Pass: item.Pass,
		LastProgressAt: item.LastProgressAt, Behind: item.Behind, Worker: item.Worker, AsOf: item.AsOf}
	if item.Decision != nil {
		d := shownDecision(item.Decision)
		work.Decision = &d
		for i := range item.Also {
			work.Also = append(work.Also, shownDecision(&item.Also[i]))
		}
	}
	return work
}

// decisions are the item's, the one that leads first.
func (item *WorkItem) decisions() []WorkDecision {
	if item.Decision == nil {
		return nil
	}
	return append([]WorkDecision{*item.Decision}, item.Also...)
}

func shownDecision(d *WorkDecision) CardDecision {
	return CardDecision{ID: d.ID, Kind: d.Kind, Verb: d.Verb, Target: d.Target, Reason: d.Reason, Since: d.Since, Choices: d.Choices, Run: d.Run, LastKnown: d.LastKnown, On: d.On, Waiting: d.Waiting}
}

// workStateWords are a state's words on every surface.
var workStateWords = map[string]string{
	WorkNeedsDecision: "Needs you", WorkReadyToMerge: "Ready to merge", WorkNeedsReview: "Needs your review", WorkBlocked: "Blocked",
	WorkStalledNudge: "Needs a nudge", WorkStalledHealing: "Healing itself", WorkInReview: "In review", WorkLanding: "Landing", WorkBuilding: "Building", WorkDone: "Done",
}

// StateWords is the work's state in words, as Mission Control says it
// (stateText, web/src/lib/mission.ts).
func (w *CardWork) StateWords() string {
	if w.State == WorkInReview && w.Pass > 0 {
		return fmt.Sprintf("Review pass %d", w.Pass)
	}
	if words, known := workStateWords[w.State]; known {
		return words
	}
	return strings.ReplaceAll(w.State, "_", " ")
}

// LastKnown says it rests on a source past its budget (itemLastKnown,
// web/src/lib/mission.ts).
func (w *CardWork) LastKnown() bool {
	if w.Decision != nil {
		return w.Decision.LastKnown
	}
	return len(w.Behind) > 0
}
