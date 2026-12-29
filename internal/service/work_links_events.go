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
	events.EventAgentStarted, events.EventAgentCompleted, events.EventAgentDied, events.EventAgentActivityChanged, events.EventAgentStageChanged, events.EventAgentChimeraDiscovered,
	events.EventPRStatusUpdated, events.EventWorkflowChanged, events.EventPlanChanged, events.EventDesignChanged, events.EventReviewChanged,
	events.EventApprovalChanged, events.EventOperatorItemsChanged, events.EventHandoffChanged, events.EventDelegationChanged, events.EventWorkConditionsChanged,
}

// workEventNames are those events as the log of states names a cause.
var workEventNames = map[events.EventType]string{
	events.EventCardMoved: "card moved", events.EventCardUpdated: "card updated", events.EventCardsRefreshed: "cards refreshed",
	events.EventAgentStarted: "agent started", events.EventAgentCompleted: "agent completed", events.EventAgentDied: "agent ended",
	events.EventAgentActivityChanged: "agent activity", events.EventAgentStageChanged: "agent stage",
	events.EventAgentChimeraDiscovered: "agent connection",
	events.EventPRStatusUpdated: "pull request", events.EventWorkflowChanged: "workflow", events.EventPlanChanged: "plan", events.EventDesignChanged: "design",
	events.EventReviewChanged: "review", events.EventApprovalChanged: "approval", events.EventOperatorItemsChanged: "operator items",
	events.EventHandoffChanged: "handoff", events.EventDelegationChanged: "delegation",
	events.EventWorkConditionsChanged: "conditions",
}

// workScopeOf is what an event says to link again; all says the event names
// nothing, so everything is.
func workScopeOf(ev events.Event) (scope WorkScope, all bool) {
	switch p := ev.Payload.(type) {
	case events.ReviewChangedPayload:
		return reviewEventScope(p)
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

// reviewEventScope is the task of a review, or its tour's; a brief's item alone
// names neither.
func reviewEventScope(p events.ReviewChangedPayload) (scope WorkScope, all bool) {
	scope.addTasks(p.TaskID)
	if p.TourID != "" {
		scope.Tours = []string{p.TourID}
	}
	return scope, p.TaskID == "" && p.TourID == ""
}

// cardEventTasks is the card or agent an event without a payload type of its
// own names.
func cardEventTasks(payload any) ([]string, bool) {
	switch p := payload.(type) {
	case string:
		return []string{p}, true
	case map[string]string:
		return []string{p["id"]}, true
	case events.CardsPayload:
		return p.TaskIDs, p.TaskIDs != nil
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
	case events.AgentChimeraDiscoveredPayload:
		return []string{p.TaskID}, true
	}
	return nil, false
}

// itemEventTasks is the task of the plan, approval or operator items an
// event is about.
func itemEventTasks(payload any) ([]string, bool) {
	switch p := payload.(type) {
	case events.PlanChangedPayload:
		return []string{p.TaskID}, true
	case events.DesignChangedPayload:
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
	merge(&s.Tours, other.Tours)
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
	// causes are what the events gathered were, swept those that asked for
	// a sweep.
	causes, sweepCauses []string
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
		w.sweepCauses = addCause(w.sweepCauses, workEventNames[ev.Type])
		w.planSweep()
		return
	}
	w.scope.add(named)
	w.causes = addCause(w.causes, workEventNames[ev.Type])
	if w.relinkDue == nil {
		w.relinkDue = time.After(workLinkCoalesce)
	}
}

func addCause(causes []string, cause string) []string {
	if slices.Contains(causes, cause) {
		return causes
	}
	return append(causes, cause)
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
		var linked WorkLinked
		if linked, _, err = w.links.relink(ctx, w.scope); err == nil {
			linked.Causes = w.causes
			w.links.linked(ctx, linked)
		}
	}
	if err == nil {
		w.scope, w.causes, w.tries = WorkScope{}, nil, 0
		return nil
	}
	if w.tries++; w.tries < workLinkTries {
		w.relinkDue = time.After(workLinkRetry)
		return err
	}
	for _, cause := range w.causes {
		w.sweepCauses = addCause(w.sweepCauses, cause)
	}
	w.scope, w.causes, w.tries = WorkScope{}, nil, 0
	w.planSweep()
	return err
}

func (w *workWatch) sweep(ctx context.Context) error {
	causes := w.sweepCauses
	w.sweepDue, w.swept, w.sweepCauses = nil, time.Now(), nil
	if !w.owner() {
		return nil
	}
	return w.links.sweepFor(ctx, causes)
}

// workCauseSweep is the cause of what a sweep found that no event said.
const workCauseSweep = "sweep"

// SweepNow links every thread, logging what went wrong.
func (w *WorkLinks) SweepNow(ctx context.Context) {
	if err := w.sweepFor(ctx, []string{workCauseSweep}); err != nil && ctx.Err() == nil {
		log.Printf("links: %v", err)
	}
}

func (w *WorkLinks) sweepFor(ctx context.Context, causes []string) error {
	_, err := w.Sweep(ctx)
	if err == nil {
		w.linked(ctx, WorkLinked{All: true, Causes: causes})
	}
	return err
}

// linked tells what comes after the links that they are right.
func (w *WorkLinks) linked(ctx context.Context, l WorkLinked) {
	if w.After != nil {
		w.After(ctx, l)
	}
}
