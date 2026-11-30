package service

import (
	"context"
	"log"
	"slices"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
)

// WorkLinkSweepEvery is how often the process that serves the broker links
// every thread, for what no event said.
const WorkLinkSweepEvery = time.Minute

const (
	// workLinkCoalesce is how long events gather before the relink they
	// ask for, and workLinkSweepGap the least time between the sweeps that
	// events naming nothing ask for.
	workLinkCoalesce = 250 * time.Millisecond
	workLinkSweepGap = 5 * time.Second
	// workLinkTries is how often a relink that fails is tried, workLinkRetry
	// apart, before a sweep stands in for it.
	workLinkTries = 3
	workLinkRetry = time.Second
)

// workLinkEvents are the events that may move a thread to another work item.
var workLinkEvents = []events.EventType{
	events.EventCardMoved, events.EventCardUpdated, events.EventCardsRefreshed,
	events.EventAgentStarted, events.EventAgentCompleted, events.EventAgentDied, events.EventAgentActivityChanged, events.EventAgentStageChanged,
	events.EventPRStatusUpdated, events.EventWorkflowChanged, events.EventPlanChanged, events.EventReviewChanged,
	events.EventApprovalChanged, events.EventOperatorItemsChanged, events.EventHandoffChanged, events.EventDelegationChanged,
}

// workScopeOf is what an event says to link again; all says the event names
// nothing, so everything is.
func workScopeOf(ev events.Event) (scope WorkScope, all bool) {
	switch p := ev.Payload.(type) {
	case events.PRStatusUpdatedPayload:
		scope.addTasks(p.TaskIDs...)
		for _, pr := range p.PRs {
			scope.PRs = append(scope.PRs, WorkPRID(pr.Repo, pr.Number))
		}
		return scope, false
	case events.WorkflowChangedPayload:
		if p.RunID != "" {
			scope.Runs = append(scope.Runs, p.RunID)
		}
		return scope, false
	}
	for _, named := range []func(any) ([]string, bool){cardEventTasks, agentEventTasks, itemEventTasks} {
		if tasks, ok := named(ev.Payload); ok {
			scope.addTasks(tasks...)
			return scope, false
		}
	}
	return WorkScope{}, true
}

// cardEventTasks is the card or agent an event without a payload type of its
// own names.
func cardEventTasks(payload any) ([]string, bool) {
	switch p := payload.(type) {
	case string:
		return []string{p}, true
	case map[string]string:
		return []string{p["id"]}, true
	}
	return nil, false
}

// agentEventTasks are the tasks of the agent an event is about.
func agentEventTasks(payload any) ([]string, bool) {
	switch p := payload.(type) {
	case events.AgentDiedPayload:
		return []string{p.TaskID, p.ParentTaskID}, true
	case events.AgentActivityChangedPayload:
		return []string{p.TaskID}, true
	case events.AgentStageChangedPayload:
		return []string{p.TaskID}, true
	}
	return nil, false
}

// itemEventTasks is the task of the plan, review, approval or operator items
// an event is about.
func itemEventTasks(payload any) ([]string, bool) {
	switch p := payload.(type) {
	case events.PlanChangedPayload:
		return []string{p.TaskID}, true
	case events.ReviewChangedPayload:
		return []string{p.TaskID}, true
	case events.ApprovalChangedPayload:
		return []string{p.TaskID}, true
	case events.OperatorItemsChangedPayload:
		return []string{p.TaskID}, true
	}
	return nil, false
}

// addTasks adds the tasks of agent IDs.
func (s *WorkScope) addTasks(agentIDs ...string) {
	for _, id := range agentIDs {
		if id, _ = SplitAgentID(id); id != "" {
			s.Tasks = append(s.Tasks, id)
		}
	}
}

func (s *WorkScope) add(other WorkScope) {
	merge := func(into *[]string, from []string) {
		for _, id := range from {
			if !slices.Contains(*into, id) {
				*into = append(*into, id)
			}
		}
	}
	merge(&s.Tasks, other.Tasks)
	merge(&s.Runs, other.Runs)
	merge(&s.PRs, other.PRs)
}

// Watch links again what bus's events name, gathered for a moment, until ctx
// ends or the returned function is called. Only while owner says this
// process serves the broker: one process keeps the links.
func (w *WorkLinks) Watch(ctx context.Context, bus *events.Bus, owner func() bool) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	if bus == nil {
		return cancel
	}
	merged := make(chan events.Event)
	for _, t := range workLinkEvents {
		ch := bus.Subscribe(t)
		go func() {
			defer bus.Unsubscribe(ch)
			forwardEvents(ctx, ch, merged)
		}()
	}
	go (&workWatch{links: w, owner: owner}).run(ctx, merged)
	return cancel
}

// forwardEvents passes on what from gets until ctx ends.
func forwardEvents(ctx context.Context, from <-chan events.Event, to chan<- events.Event) {
	for {
		var ev events.Event
		select {
		case <-ctx.Done():
			return
		case ev = <-from:
		}
		select {
		case <-ctx.Done():
			return
		case to <- ev:
		}
	}
}

// workWatch is what a watch has gathered, and when it links that.
type workWatch struct {
	links *WorkLinks
	owner func() bool

	scope WorkScope
	// tries counts the relinks of scope that failed.
	tries               int
	swept               time.Time
	relinkDue, sweepDue <-chan time.Time
}

func (w *workWatch) run(ctx context.Context, evs <-chan events.Event) {
	for {
		var err error
		select {
		case <-ctx.Done():
			return
		case ev := <-evs:
			w.take(ev)
		case <-w.relinkDue:
			err = w.relink(ctx)
		case <-w.sweepDue:
			err = w.sweep(ctx)
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("links: %v", err)
		}
	}
}

// take gathers what an event names.
func (w *workWatch) take(ev events.Event) {
	named, all := workScopeOf(ev)
	if all {
		w.planSweep()
		return
	}
	w.scope.add(named)
	if w.relinkDue == nil {
		w.relinkDue = time.After(workLinkCoalesce)
	}
}

func (w *workWatch) planSweep() {
	if w.sweepDue == nil {
		w.sweepDue = time.After(max(workLinkCoalesce, workLinkSweepGap-time.Since(w.swept)))
	}
}

// relink links what was gathered. One that fails keeps it for the next try,
// and after a few leaves it to a sweep.
func (w *workWatch) relink(ctx context.Context) error {
	w.relinkDue = nil
	var err error
	if w.owner() {
		_, err = w.links.Relink(ctx, w.scope)
	}
	if err == nil {
		w.scope, w.tries = WorkScope{}, 0
		return nil
	}
	if w.tries++; w.tries < workLinkTries {
		w.relinkDue = time.After(workLinkRetry)
		return err
	}
	w.scope, w.tries = WorkScope{}, 0
	w.planSweep()
	return err
}

func (w *workWatch) sweep(ctx context.Context) error {
	w.sweepDue, w.swept = nil, time.Now()
	if !w.owner() {
		return nil
	}
	_, err := w.links.Sweep(ctx)
	return err
}

// SweepNow links every thread, logging what went wrong.
func (w *WorkLinks) SweepNow(ctx context.Context) {
	if _, err := w.Sweep(ctx); err != nil && ctx.Err() == nil {
		log.Printf("links: %v", err)
	}
}
