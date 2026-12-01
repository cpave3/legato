package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// What the work item API serves (LEG-739), in any process: the kept items
// of every lane, and one item with its facts and its changes of state.

// workHistoryShown is how many changes of state one item is shown with.
const workHistoryShown = 200

// workStartedColumns are the columns, by name as the board's Done is, of work
// that began.
var workStartedColumns = []string{"Doing", "Review"}

// startedColumn is 1 for a column of work that began, 0 for another.
func startedColumn(column string) int {
	if slices.ContainsFunc(workStartedColumns, func(name string) bool { return strings.EqualFold(name, column) }) {
		return 1
	}
	return 0
}

// WorkView is every work item of a lane. AsOf is when the facts of every
// item were last read, Revision of the last write.
type WorkView struct {
	AsOf     time.Time    `json:"as_of,omitzero"`
	Revision int64        `json:"revision"`
	Sources  []WorkSource `json:"sources"`
	// Lanes counts the items of each lane, 0 for none: they add up to
	// Items.
	Lanes map[string]int `json:"lanes"`
	// NeedsYou are the rows of Needs you, ranked.
	NeedsYou WorkNeedsYouRows `json:"needs_you"`
	Items    []WorkItem       `json:"items"`
	// Blocked are the Blocked lane's items by what clears them, what frees
	// most first.
	Blocked []WorkBlockGroup `json:"blocked"`
	// Untied are the live threads of no work item.
	Untied []UntiedThread `json:"untied"`
	// Parked counts the items that are neither done nor have anything live.
	Parked int `json:"parked"`
	// ParkedStarted are those of them whose card is in Doing or Review.
	ParkedStarted int        `json:"parked_started"`
	Load          *AgentLoad `json:"load,omitempty"`
}

// WorkItemView is one work item: its state as it is kept, at its as_of, its
// changes of state, newest first, and its facts as they are now, read at
// FactsReadAt: a fact that changed since as_of is not in the state yet.
// Sources are the agents and runs as the state has them, and each other
// source as it was last read.
type WorkItemView struct {
	WorkItem
	Facts       *WorkFacts              `json:"facts,omitempty"`
	FactsReadAt *time.Time              `json:"facts_read_at,omitempty"`
	Sources     []WorkSource            `json:"sources"`
	History     []store.WorkStateChange `json:"history"`
	// StateSince is when it came into its state, zero when the log no longer
	// says.
	StateSince time.Time `json:"state_since,omitzero"`
	// Repos are the repositories of its pull requests and reviews.
	Repos []string `json:"repos"`
	// Because are the facts its decision rests on, Why those of its state and
	// the rule that matched; Lifecycle its stages.
	Because   []WorkLine  `json:"because,omitempty"`
	Why       WorkWhy     `json:"why"`
	Lifecycle []WorkStage `json:"lifecycle,omitempty"`
	WorkItemThreads
}

// View is what is kept of every work item in a lane, with what else the
// engine was given to say (Untied, Load).
func (e *WorkEngine) View(ctx context.Context) (WorkView, error) {
	items, err := e.List(ctx)
	if err != nil {
		return WorkView{}, err
	}
	view := WorkView{AsOf: items.AsOf, Revision: items.Revision, Blocked: newWorkWaiting(items.Items).groups(), Items: []WorkItem{}, Untied: []UntiedThread{},
		Lanes: map[string]int{WorkLaneNeedsYou: 0, WorkLaneStalled: 0, WorkLaneBlocked: 0, WorkLaneMoving: 0, WorkLaneDone: 0}}
	for _, item := range items.Items {
		switch {
		case item.Lane != "":
			view.Lanes[item.Lane]++
			view.Items = append(view.Items, item)
		case item.State == WorkParked:
			view.Parked++
			view.ParkedStarted += startedColumn(item.Column)
		}
	}
	if view.Sources, err = e.Sources(ctx); err != nil {
		return WorkView{}, err
	}
	view.NeedsYou = needsYouOf(view.Items, view.Sources)
	return view, e.addSurroundings(ctx, &view)
}

// NeedsYou are the rows of Needs you alone, as View has them.
func (e *WorkEngine) NeedsYou(ctx context.Context) (WorkNeedsYouRows, error) {
	items, err := e.List(ctx)
	if err != nil {
		return WorkNeedsYouRows{}, err
	}
	sources, err := e.Sources(ctx)
	if err != nil {
		return WorkNeedsYouRows{}, err
	}
	return needsYouOf(items.Items, sources), nil
}

func needsYouOf(items []WorkItem, sources []WorkSource) WorkNeedsYouRows {
	rows := needsYou(items)
	rows.Certain = len(behindSources(sources)) == 0 && len(rows.MayNeedYou) == 0
	return rows
}

// addSurroundings adds what is not of a work item: the threads tied to
// none, and the load.
func (e *WorkEngine) addSurroundings(ctx context.Context, view *WorkView) error {
	if e.opts.Untied != nil {
		untied, err := e.opts.Untied(ctx)
		if err != nil {
			return err
		}
		view.Untied = untied
	}
	if e.opts.Load == nil {
		return nil
	}
	load, err := e.opts.Load(ctx)
	view.Load = &load
	return err
}

// Show is one work item with its facts and its changes of state;
// store.ErrNotFound for none.
func (e *WorkEngine) Show(ctx context.Context, taskID string) (*WorkItemView, error) {
	item, err := e.Get(ctx, taskID)
	if err != nil {
		return nil, err
	}
	view := &WorkItemView{WorkItem: *item, Sources: workSweptSources(item.AsOf, slices.Contains(item.Behind, WorkSourceAgents))}
	view.Facts, err = e.Facts(ctx, taskID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if view.Facts != nil {
		view.FactsReadAt = &view.Facts.ReadAt
		view.Sources = append(view.Sources, view.Facts.outside(e.opts.Now(), e.opts.Budgets)...)
	}
	if view.History, err = e.History(ctx, taskID, workHistoryShown); err != nil {
		return nil, err
	}
	view.StateSince = stateSince(view.State, view.History)
	facts := view.Facts
	if facts == nil {
		facts = &WorkFacts{TaskID: taskID, Card: WorkCardFact{Column: item.Column}}
	}
	if view.WorkItemThreads, err = readWorkItemThreads(ctx, e.db, facts); err != nil {
		return nil, err
	}
	view.explain(facts)
	return view, nil
}

// explain says what the facts say in words: where it has been, why it is
// in its state, what its decision rests on.
func (v *WorkItemView) explain(f *WorkFacts) {
	v.Repos = f.repos()
	v.Because, v.Why, v.Lifecycle = workBecause(f, &v.WorkState), workWhy(f, &v.WorkState), workLifecycle(f, &v.WorkState, v.History)
}

// stateSince is when an item came into a state, as its changes, newest
// first, have it: a line of the same state, such as a nudge's, is none.
func stateSince(state string, history []store.WorkStateChange) time.Time {
	for _, change := range history {
		if change.FromState != change.ToState {
			if change.ToState == state {
				return storeTime(change.At)
			}
			return time.Time{}
		}
	}
	return time.Time{}
}

// repos are the repositories of an item's pull requests and reviews, as they
// are written.
func (f *WorkFacts) repos() []string {
	out := []string{}
	add := func(repo string) {
		if repo != "" && !slices.ContainsFunc(out, func(had string) bool { return strings.EqualFold(had, repo) }) {
			out = append(out, repo)
		}
	}
	for _, pr := range f.PRs {
		add(pr.Repo)
	}
	for _, loop := range f.reviewLoops() {
		add(loop.Repo)
	}
	return out
}
