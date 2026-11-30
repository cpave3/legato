package main

import (
	"context"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/version"
	"github.com/cpave3/legato/internal/service"
)

// brokerOwnerPoll is how soon a process that has just taken the broker's
// socket starts what it owes.
const brokerOwnerPoll = time.Second

// workRuntime is the state engine of one process, and the log of where other
// surfaces disagree with it.
type workRuntime struct {
	engine        *service.WorkEngine
	disagreements *service.WorkDisagreements
	stop          func()
}

// startWork keeps the links of every thread to its work item, and the state
// of every work item, while this process serves the broker: all of them at
// start and every WorkLinkSweepEvery, and what an event names as it happens.
// The engine serves what is kept in any process.
func startWork(ctx context.Context, cfg *config.Config, db *store.Store, bus *events.Bus, owner func() bool, send func(context.Context, ipc.Message)) *workRuntime {
	ctx, cancel := context.WithCancel(ctx)
	links := service.NewWorkLinks(db, cfg.GitHub.AppLogins)
	disagreements := service.NewWorkDisagreements(db, nil)
	// Shipping's list only reads, so any process has it; the runs come with
	// the workflow service (compareRuns).
	reviews := service.NewReviewPassService(db, service.ReviewPassOptions{Config: reviewPassConfig(cfg)})
	disagreements.UseShipping(service.NewReviewRunCaller(reviews, service.ReviewRunOptions{}))
	go disagreements.Run(ctx)
	contains := service.NewCommitContainment(config.ResolveDataDir(cfg), gitrepo.Runner{}).Contains
	engine := service.NewWorkEngine(db, service.WorkEngineOptions{Bus: bus, Tell: workItemsTeller(ctx, db, send), ReeveWakes: cfg.Reeve.Watch.Wake, Budgets: workBudgets(cfg),
		Declared: tellConditions(ctx, db, send), Commit: version.Commit(), Contains: contains,
		Untied: links.Untied, Load: service.NewAgentLoadService(service.AgentLoadOptions{Store: db}).Load, Compare: disagreements.Compare})
	links.After = engine.Linked
	if bus != nil {
		engine.Watch(ctx, bus)
	}
	links.Watch(ctx, bus, owner)
	go func() {
		started, begun := context.WithCancel(ctx)
		whileBrokerOwner(started, owner, brokerOwnerPoll, func(ctx context.Context) {
			links.SweepNow(ctx)
			begun()
		})
		begun()
		whileBrokerOwner(ctx, owner, service.WorkLinkSweepEvery, links.SweepNow)
	}()
	return &workRuntime{engine: engine, disagreements: disagreements, stop: cancel}
}

// newWorkConditions is the state engine as what declares and clears
// conditions uses it, which computes nothing: the process that computes hears
// of each on bus, or, in another, by declared.
func newWorkConditions(cfg *config.Config, db *store.Store, bus *events.Bus, declared func(taskIDs []string)) *service.WorkEngine {
	return service.NewWorkEngine(db, service.WorkEngineOptions{Bus: bus, Declared: declared, Budgets: workBudgets(cfg),
		Commit: version.Commit(), Contains: service.NewCommitContainment(config.ResolveDataDir(cfg), gitrepo.Runner{}).Contains})
}

// tellConditions is workConditionsTeller for a process that goes on: it keeps
// nobody waiting.
func tellConditions(ctx context.Context, db *store.Store, send func(context.Context, ipc.Message)) func(taskIDs []string) {
	tell := workConditionsTeller(ctx, db, send)
	if tell == nil {
		return nil
	}
	return func(taskIDs []string) { go tell(taskIDs) }
}

// workBudgets are the budgets of the sources this configuration's schedules
// read.
func workBudgets(cfg *config.Config) service.WorkBudgets {
	return service.NewWorkBudgets(time.Duration(cfg.GitHub.ResolvedPollIntervalSeconds)*time.Second, map[string]time.Duration{
		"jira":                      time.Duration(cfg.Jira.SyncIntervalSeconds) * time.Second,
		service.BurnliteIntegration: time.Duration(cfg.Burnlite.SyncIntervalSeconds) * time.Second,
	})
}

// carryWork has the rows a worker sends its mains carry its cards' states.
func (rt *approvalRuntime) carryWork(handoffs *service.HandoffWorkerService) {
	if rt != nil && rt.work != nil {
		handoffs.SetWork(rt.work)
	}
}

// compareRuns holds the work items against what their runs say as well.
func (rt *approvalRuntime) compareRuns(workflows *service.WorkflowService) {
	if rt.disagreements != nil && workflows != nil {
		rt.disagreements.UseRuns(workflows)
	}
}
