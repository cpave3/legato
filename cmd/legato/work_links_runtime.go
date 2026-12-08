package main

import (
	"context"
	"sync"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/version"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui"
)

// brokerOwnerPoll is how soon a process that has just taken the broker's
// socket starts what it owes.
const brokerOwnerPoll = time.Second

// workRuntime is the state engine of one process.
type workRuntime struct {
	links    *service.WorkLinks
	engine   *service.WorkEngine
	contains *service.CommitContainment
	ctx      context.Context
	stop     func()
}

// startWork keeps the links of every thread to its work item, and the state
// of every work item, while this process serves the broker: all of them at
// start and every WorkLinkSweepEvery, and what an event names as it happens.
// The engine serves what is kept in any process.
func startWork(ctx context.Context, cfg *config.Config, db *store.Store, bus *events.Bus, owner func() bool, send func(context.Context, ipc.Message)) *workRuntime {
	rt := newWorkRuntime(ctx, cfg, db, bus, send)
	rt.start(bus, owner)
	return rt
}

// newWorkRuntime is the engine as the broker's tools and the API read it,
// which computes nothing until it is started.
func newWorkRuntime(ctx context.Context, cfg *config.Config, db *store.Store, bus *events.Bus, send func(context.Context, ipc.Message)) *workRuntime {
	ctx, cancel := context.WithCancel(ctx)
	links := service.NewWorkLinks(db, cfg.GitHub.AppLogins)
	disagreements := service.NewWorkDisagreements(db, nil)
	// Shipping's list only reads, so any process has it.
	reviews := service.NewReviewPassService(db, service.ReviewPassOptions{Config: reviewPassConfig(cfg)})
	shipping := service.NewReviewRunCaller(reviews, service.ReviewRunOptions{ReeveWakes: cfg.Reeve.Watch.Wake})
	disagreements.UseShipping(shipping)
	go disagreements.Run(ctx)
	contains := commitContainment(cfg)
	opts := workOptions(cfg, db, bus)
	opts.Contains, opts.Contained = contains.Contains, contains.Contained
	opts.Tell, opts.Declared, opts.ReeveWakes = workItemsTeller(ctx, db, send), tellConditions(ctx, db, send), cfg.Reeve.Watch.Wake
	opts.Untied, opts.Load, opts.Compare = links.Untied, service.NewAgentLoadService(service.AgentLoadOptions{Store: db}).Load, disagreements.Compare
	engine := service.NewWorkEngine(db, opts)
	shipping.SetWork(engine)
	links.After = func(ctx context.Context, l service.WorkLinked) {
		engine.Linked(ctx, l)
		if l.All {
			// Beside the sweep: a resume takes its time.
			go engine.Heal(ctx)
		}
	}
	if bus != nil {
		engine.Watch(ctx, bus)
	}
	return &workRuntime{links: links, engine: engine, contains: contains, ctx: ctx, stop: cancel}
}

// start computes while this process serves the broker.
func (rt *workRuntime) start(bus *events.Bus, owner func() bool) {
	ctx, links := rt.ctx, rt.links
	rt.engine.ComputeWhile(owner)
	links.Watch(ctx, bus, owner)
	go whileBrokerOwner(ctx, owner, service.WorkActReadTick, rt.engine.ReadWaiting)
	go func() {
		started, begun := context.WithCancel(ctx)
		whileBrokerOwner(started, owner, brokerOwnerPoll, func(ctx context.Context) {
			links.SweepNow(ctx)
			begun()
		})
		begun()
		whileBrokerOwner(ctx, owner, service.WorkLinkSweepEvery, links.SweepNow)
	}()
}

// newWorkConditions is the state engine as what declares and clears
// conditions uses it, which computes nothing: the process that computes hears
// of each on bus, or, in another, by declared.
func newWorkConditions(cfg *config.Config, db *store.Store, bus *events.Bus, declared func(taskIDs []string)) *service.WorkEngine {
	opts := workOptions(cfg, db, bus)
	opts.Declared, opts.Contains = declared, commitContainment(cfg).Contains
	return service.NewWorkEngine(db, opts)
}

// workOptions are what every state engine of a configuration is made with.
func workOptions(cfg *config.Config, db *store.Store, bus *events.Bus) service.WorkEngineOptions {
	opts := service.WorkEngineOptions{Bus: bus, AppLogins: cfg.GitHub.AppLogins, Budgets: workBudgets(cfg), Commit: version.Commit(), OwnRepo: releaseRepo, ReadPR: pullRequestReader(cfg, db, bus),
		StallMultiplier: stallMultiplier(db), PassTimeout: cfg.ReviewPasses.PassTimeoutDuration(), ReviewSlots: reviewSlots(cfg)}
	for _, r := range cfg.Repositories {
		if r.Repo != "" {
			opts.Repositories = append(opts.Repositories, r.Repo)
		}
	}
	return opts
}

func commitContainment(cfg *config.Config) *service.CommitContainment {
	return service.NewCommitContainment(service.CommitContainmentOptions{DataDir: config.ResolveDataDir(cfg), Git: gitrepo.Runner{},
		OwnRepo: releaseRepo, MaxAge: cfg.RepositoryCache.MaxAgeDuration()})
}

// workGitHub makes the client that what is declared is read with.
var workGitHub = func(cfg *config.Config) (service.GitHubClient, error) {
	client, _, err := buildGitHubClient(cfg, nil)
	return client, err
}

// pullRequestReader reads where a pull request stands, and keeps it, with a
// client that is made when it is first asked.
func pullRequestReader(cfg *config.Config, db *store.Store, bus *events.Bus) func(ctx context.Context, repo string, number int) error {
	github := sync.OnceValues(func() (service.GitHubClient, error) { return workGitHub(cfg) })
	return func(ctx context.Context, repo string, number int) error {
		client, err := github()
		if err != nil {
			return err
		}
		_, err = service.NewPRTrackingService(db, bus, client, 0, 0).(service.PRStatusReader).ReadPRStatus(ctx, repo, number)
		return err
	}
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

// showWork has the TUI show the work as the state engine has it.
func (rt *approvalRuntime) showWork(app *tui.App) {
	if rt != nil && rt.work != nil {
		app.SetWork(rt.work)
	}
}
