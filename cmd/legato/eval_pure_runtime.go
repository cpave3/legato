package main

import (
	"context"
	"log"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

// evalWorkflowsFor are the workflow definitions an eval may name: this
// Legato's folders (repositories' included) and the built-ins.
func evalWorkflowsFor(cfg *config.Config, db *store.Store) func(context.Context) []*workflowengine.Definition {
	repositories := workflowRepositoriesFor(cfg, db)
	return func(context.Context) []*workflowengine.Definition {
		return workflowengine.WithBuiltIns(workflowengine.DiscoverFolders(workflowFolders(repositories())), service.BuiltInWorkflows()...).Definitions
	}
}

// evalWorldsFor makes pure trials' worlds (LEG-926): fixtures cloned
// through the repository cache (nil refuses repo fixtures clone_failed) or
// committed once in scratch, each trial with its own knowledge root.
func evalWorldsFor(cfg *config.Config, db *store.Store, repos *service.RepositoryService) *service.EvalWorlds {
	opts := service.EvalWorldOptions{Store: db, DataDir: config.ResolveDataDir(cfg), Knowledge: knowledgeFor(cfg, db), Git: gitrepo.Runner{}}
	if repos != nil {
		opts.Repos = repos
	}
	return service.NewEvalWorlds(opts)
}

// evalPureFor is this process's pure evals (LEG-927): Run makes cells in
// any process; only the one that serves the broker starts them. wake is
// told when cells are made or a place frees.
func evalPureFor(cfg *config.Config, db *store.Store, workflows *service.WorkflowService, repos *service.RepositoryService, wake func()) *service.EvalPure {
	references := evalReferencesFor(cfg, db)
	return service.NewEvalPure(db, workflows, service.EvalPureOptions{
		Evals:     evalServiceFor(cfg, db).List,
		Workflows: evalWorkflowsFor(cfg, db),
		// The sandbox this process spawns in is built when it starts.
		SandboxOn: func(context.Context) bool { return cfg.Agents.Sandbox.Enabled },
		MaxConcurrent: func(ctx context.Context) int {
			effective, err := settingsFor(db).Effective(ctx)
			if err != nil {
				return cfg.Evals.MaxConcurrentTrials()
			}
			return effective.Evals.MaxConcurrentTrials()
		},
		// The budget and the meter ceiling (LEG-920), then the availability
		// preflight (LEG-925), which runs the doctor.
		Budget:    evalBudgetsFor(cfg, db).Check,
		Available: evalAvailabilityFor(cfg, db).Variant,
		Worlds:    evalWorldsFor(cfg, db, repos),
		// A trial's engram boots in a copy (LEG-922).
		Engrams: evalEngramCopiesFor(cfg, db),
		References: func(ctx context.Context, loaded workflowengine.LoadedEval, run store.WorkflowRun) {
			references.Snapshot(ctx, loaded, run)
		},
		// A trial's artifacts are kept and its skill_check scorers run,
		// before its world is torn down (LEG-929).
		Ended:  evalAfterTrialFor(cfg, db),
		Queued: wake,
	})
}

// startPureEvals starts pure evals' cells in the process that serves the
// broker, off the schedule tick, and makes scheduled pure evals' cells at
// their due times (every EvalShadowStartEvery, well inside a schedule's
// five-minute window): woken when cells are made here or a trial
// ends, and every EvalShadowStartEvery for cells another process (legato
// eval run) made. It returns this process's EvalPure, for the run route,
// and what stops it.
func (rt *approvalRuntime) startPureEvals(cfg *config.Config, db *store.Store, workflows *service.WorkflowService, repos *service.RepositoryService) (*service.EvalPure, func()) {
	if db == nil || workflows == nil {
		return nil, func() {}
	}
	wake := make(chan struct{}, 1)
	pure := evalPureFor(cfg, db, workflows, repos, func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	workflows.OnRunEnded(pure)
	if rt == nil || rt.brokerOwner == nil {
		return pure, func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		ticker := time.NewTicker(service.EvalShadowStartEvery)
		defer ticker.Stop()
		for {
			if rt.brokerOwner() {
				// Schedules' due times first (LEG-930): a due time's cells
				// are made once, whichever process ticks.
				if _, err := pure.TickSchedules(ctx); err != nil {
					log.Printf("evals: schedules: %v", err)
				}
				pure.Sweep(ctx)
				// A staged run's next stage, once the one before it ended
				// and its gate decided.
				pure.AdvanceStages(ctx)
				pure.StartPending(ctx)
			}
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-ticker.C:
			}
		}
	}()
	return pure, cancel
}
