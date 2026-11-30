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
	tasks := func(ids ...string) {
		for _, id := range ids {
			if id, _ = SplitAgentID(id); id != "" {
				scope.Tasks = append(scope.Tasks, id)
			}
		}
	}
	switch p := ev.Payload.(type) {
	case string:
		tasks(p)
	case map[string]string:
		tasks(p["id"])
	case events.AgentDiedPayload:
		tasks(p.TaskID, p.ParentTaskID)
	case events.AgentActivityChangedPayload:
		tasks(p.TaskID)
	case events.AgentStageChangedPayload:
		tasks(p.TaskID)
	case events.PRStatusUpdatedPayload:
		tasks(p.TaskIDs...)
		for _, pr := range p.PRs {
			scope.PRs = append(scope.PRs, WorkPRID(pr.Repo, pr.Number))
		}
	case events.WorkflowChangedPayload:
		if p.RunID != "" {
			scope.Runs = append(scope.Runs, p.RunID)
		}
	case events.PlanChangedPayload:
		tasks(p.TaskID)
	case events.ReviewChangedPayload:
		tasks(p.TaskID)
	case events.ApprovalChangedPayload:
		tasks(p.TaskID)
	case events.OperatorItemsChangedPayload:
		tasks(p.TaskID)
	default:
		return WorkScope{}, true
	}
	return scope, false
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
			for {
				select {
				case <-ctx.Done():
					return
				case ev := <-ch:
					select {
					case merged <- ev:
					case <-ctx.Done():
						return
					}
				}
			}
		}()
	}
	go func() {
		var (
			scope               WorkScope
			swept               time.Time
			relinkDue, sweepDue <-chan time.Time
		)
		for {
			var err error
			select {
			case <-ctx.Done():
				return
			case ev := <-merged:
				named, all := workScopeOf(ev)
				scope.add(named)
				switch {
				case all && sweepDue == nil:
					sweepDue = time.After(max(workLinkCoalesce, workLinkSweepGap-time.Since(swept)))
				case !all && relinkDue == nil:
					relinkDue = time.After(workLinkCoalesce)
				}
			case <-relinkDue:
				relinkDue = nil
				if owner() {
					_, err = w.Relink(ctx, scope)
				}
				scope = WorkScope{}
			case <-sweepDue:
				sweepDue, swept = nil, time.Now()
				if owner() {
					_, err = w.Sweep(ctx)
				}
			}
			if err != nil && ctx.Err() == nil {
				log.Printf("links: %v", err)
			}
		}
	}()
	return cancel
}

// SweepNow links every thread, logging what went wrong.
func (w *WorkLinks) SweepNow(ctx context.Context) {
	if _, err := w.Sweep(ctx); err != nil && ctx.Err() == nil {
		log.Printf("links: %v", err)
	}
}
