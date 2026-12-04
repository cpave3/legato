package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// Who reads how much of the work items (LEG-748). The operator and the Reeve
// read all of it, as the API serves it; an agent its own item in full, and
// of every other only its key, title and state. Who an agent is comes from
// its execution, which its broker token names, and never from what it says.

// ErrWorkLane is a lane the engine does not have.
var ErrWorkLane = errors.New("no such lane")

// workLaneNames are the lanes in the order they are read, by the name a
// command gives them.
var workLaneNames = []struct{ name, lane string }{
	{"needs", WorkLaneNeedsYou}, {"stalled", WorkLaneStalled}, {"blocked", WorkLaneBlocked}, {"moving", WorkLaneMoving}, {"done", WorkLaneDone},
}

// WorkLaneNames are the lanes by the names a command takes, in order.
func WorkLaneNames() []string {
	var names []string
	for _, l := range workLaneNames {
		names = append(names, l.name)
	}
	return names
}

// ParseWorkLane is the lane a name names, "" for "".
func ParseWorkLane(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return "", nil
	}
	for _, l := range workLaneNames {
		if name == l.name || name == l.lane {
			return l.lane, nil
		}
	}
	return "", fmt.Errorf("%w %q: one of %s", ErrWorkLane, plainText(name), strings.Join(WorkLaneNames(), ", "))
}

// InLane is the view with the items of one lane alone ("" for all); the
// counts, and what else it says, are of every lane still.
func (v WorkView) InLane(name string) (WorkView, error) {
	lane, err := ParseWorkLane(name)
	if err != nil || lane == "" {
		return v, err
	}
	v.Items = slices.DeleteFunc(slices.Clone(v.Items), func(item WorkItem) bool { return item.Lane != lane })
	return v, nil
}

// WorkBrief is all an agent reads of work that is not its own.
type WorkBrief struct {
	Key   string `json:"key"`
	Title string `json:"title,omitempty"`
	State string `json:"state"`
}

func (item WorkItem) brief() WorkBrief {
	return WorkBrief{Key: item.Key, Title: item.Title, State: item.State}
}

// WorkAgentView is the work items as an agent reads them.
type WorkAgentView struct {
	AsOf     time.Time `json:"as_of,omitzero"`
	Revision int64     `json:"revision"`
	// Own is the agent's own item, nil for none, or one of another lane.
	Own *WorkItem `json:"own,omitempty"`
	// Others are the other items of a lane.
	Others []WorkBrief `json:"others"`
}

// readsAll says a caller reads every item in full.
func (by WorkCaller) readsAll() bool {
	return by.Kind == WorkFromOperator || by.Kind == WorkFromReeve
}

// ReadingAgent is the agent of a running execution as it reads: any slot's,
// one that only looks at its card too, and one of no card.
func (e *WorkEngine) ReadingAgent(ctx context.Context, executionID string) (WorkCaller, error) {
	if _, err := e.runningSlot(ctx, executionID); err != nil {
		return WorkCaller{}, err
	}
	owners := newWorkOwners(e.db)
	owner := owners.agentByID(ctx, executionID)
	return WorkCaller{Kind: WorkFromAgent, Name: executionID, TaskID: owner.Task}, owners.err
}

// ReeveCaller is the Reeve, when a running execution is of its session. The
// execution must come from a broker token: it is who asks, not what is asked.
func (e *WorkEngine) ReeveCaller(ctx context.Context, executionID string) (WorkCaller, bool) {
	session, err := e.runningSession(ctx, executionID)
	if err != nil || !IsReeveTask(ctx, e.db, session.TaskID) {
		return WorkCaller{}, false
	}
	return WorkCaller{Kind: WorkFromReeve, Name: session.TaskID}, true
}

func (e *WorkEngine) viewLane(ctx context.Context, lane string) (any, error) {
	view, err := e.View(ctx)
	if err != nil {
		return nil, err
	}
	return view.InLane(lane)
}

// Read is the work items of a lane ("" for every lane) as a caller may read
// them: a WorkView, or a WorkAgentView.
func (e *WorkEngine) Read(ctx context.Context, by WorkCaller, lane string) (any, error) {
	if by.readsAll() {
		return e.viewLane(ctx, lane)
	}
	lane, err := ParseWorkLane(lane)
	if err != nil {
		return nil, err
	}
	items, err := e.List(ctx)
	return items.asAgent(by, lane), err
}

// asAgent is the items as an agent reads them.
func (items WorkItems) asAgent(by WorkCaller, lane string) WorkAgentView {
	view := WorkAgentView{AsOf: items.AsOf, Revision: items.Revision, Others: []WorkBrief{}}
	for _, item := range items.Items {
		switch {
		case lane != "" && item.Lane != lane:
		case item.TaskID == by.TaskID:
			view.Own = &item
		case item.Lane != "":
			view.Others = append(view.Others, item.brief())
		}
	}
	return view
}

// ReadItem is one work item, by its card's ID or ticket's key, as a caller
// may read it: a *WorkItemView, or a *WorkBrief. An agent that names none
// reads its own.
func (e *WorkEngine) ReadItem(ctx context.Context, by WorkCaller, name string) (any, error) {
	card, err := e.conditionCard(ctx, nameOr(name, by.TaskID))
	if err != nil {
		return nil, err
	}
	if by.readsAll() || card.ID == by.TaskID {
		return e.Show(ctx, card.ID)
	}
	item, err := e.Get(ctx, card.ID)
	if err != nil {
		return nil, err
	}
	brief := item.brief()
	return &brief, nil
}

// WorkItemID is the card a work item's name names: its ID, or its ticket's
// key.
func (e *WorkEngine) WorkItemID(ctx context.Context, name string) (string, error) {
	card, err := e.conditionCard(ctx, name)
	if card == nil {
		return "", err
	}
	return card.ID, err
}

// runningSession is the session of a running execution.
func (e *WorkEngine) runningSession(ctx context.Context, executionID string) (*store.AgentSession, error) {
	execution, err := e.db.GetExecution(ctx, executionID)
	notRunning := err == nil && (execution.Status != store.ExecutionRunning || execution.AgentSessionID == nil)
	if errors.Is(err, store.ErrNotFound) || notRunning {
		return nil, fmt.Errorf("%w: no running agent has the execution %q", ErrConditionNotAllowed, executionID)
	}
	if err != nil {
		return nil, err
	}
	return e.db.GetAgentSessionByID(ctx, *execution.AgentSessionID)
}
