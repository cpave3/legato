package main

import (
	"context"
	"log"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// startShadows makes shadow trials of the runs this process starts, and in
// the process that serves the broker starts their shadow runs off the
// schedule tick (LEG-919), each shadow's engram copied first (LEG-922).
// Were service.ShadowStartEnabled off it would do nothing at all: no trial
// made and no shadow started, whatever evals are loaded. It returns what
// stops it.
func (rt *approvalRuntime) startShadows(cfg *config.Config, db *store.Store, workflows *service.WorkflowService) (stop func()) {
	if !service.ShadowStartEnabled || rt == nil || rt.brokerOwner == nil || workflows == nil || db == nil {
		return func() {}
	}
	evals := evalServiceFor(cfg, db)
	copies := evalEngramCopiesFor(cfg, db)
	wake := make(chan struct{}, 1)
	shadows := service.NewEvalShadows(db, workflows, service.EvalShadowOptions{
		Evals:   evals.List,
		Enabled: func() bool { return service.ShadowStartEnabled },
		// The sandbox this process spawns in is built when it starts.
		SandboxOn:     func(context.Context) bool { return cfg.Agents.Sandbox.Enabled },
		MaxConcurrent: evalsMaxConcurrent(cfg, db),
		// The budget and the meter ceiling (LEG-920): a shadow over either
		// is skipped at once. Then the availability preflight (LEG-925),
		// which runs the doctor, so it goes after the cheap checks.
		PreStart: []service.EvalTrialCheck{evalBudgetsFor(cfg, db).ShadowCheck(), evalAvailabilityFor(cfg, db).Check()},
		// The engram copy (LEG-922), taken after every check passed.
		Engrams: copies,
		// Its artifacts are kept and its skill_check scorers run before its
		// engram copy goes (LEG-929).
		Ended: evalAfterTrialFor(cfg, db),
		Queued: func() {
			select {
			case wake <- struct{}{}:
			default:
			}
		},
	})
	workflows.OnRunCreated(shadows)
	workflows.OnRunEnded(shadows)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		ticker := time.NewTicker(service.EvalShadowStartEvery)
		defer ticker.Stop()
		for {
			if rt.brokerOwner() {
				// Copies no live trial holds (a restart, a run that ended
				// in another process) go first.
				copies.Sweep(ctx)
				shadows.StartPending(ctx)
			}
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-ticker.C:
			}
		}
	}()
	return cancel
}

// evalsMaxConcurrent reads evals.max_concurrent from the effective
// configuration on each call, the file's when that cannot be read.
func evalsMaxConcurrent(cfg *config.Config, db *store.Store) func(ctx context.Context) int {
	return func(ctx context.Context) int {
		effective, err := settingsFor(db).Effective(ctx)
		if err != nil {
			return cfg.Evals.MaxConcurrentTrials()
		}
		return effective.Evals.MaxConcurrentTrials()
	}
}

// reviewShadowsFor is the shadow reviews that ride along with each real
// review pass (LEG-1091), in the process whose engine starts passes; none
// while service.ShadowStartEnabled is off. A shadow pass is skipped as a
// shadow run is: the sandbox, evals.max_concurrent, the budget and the
// meter ceiling, then the availability preflight. Each shadow pass's
// reviewer starts through agents (LEG-1092): in its variant's slot on the
// loop's card, marked shadow, read-only. Once a real loop closes, its
// shadow reviews are scored (LEG-1093), and bus is told of each.
func reviewShadowsFor(cfg *config.Config, db *store.Store, bus *events.Bus, agents service.ShadowReviewerAgents) service.ReviewPassShadows {
	if !service.ShadowStartEnabled || db == nil {
		return nil
	}
	var reviewer service.ShadowReviewer
	if agents != nil {
		reviewer = service.NewShadowReviewer(agents)
	}
	return service.NewReviewShadows(db, service.ReviewShadowOptions{
		Reviewer:      reviewer,
		Evals:         evalServiceFor(cfg, db).List,
		SandboxOn:     func(context.Context) bool { return cfg.Agents.Sandbox.Enabled },
		MaxConcurrent: evalsMaxConcurrent(cfg, db),
		PreStart:      []service.EvalTrialCheck{evalBudgetsFor(cfg, db).ShadowCheck(), evalAvailabilityFor(cfg, db).Check()},
		// The real pass never waits for its shadows, nor a close for their
		// scoring.
		Run: func(f func()) { go f() },
		Bus: bus,
	})
}

// sweepReviewShadows fails the shadow passes an earlier holder of the review
// engine left starting or reviewing with no reviewer (LEG-1091). It runs once,
// when this process first holds the engine and before it starts a pass, so
// none of the passes it fails is this process's own.
func sweepReviewShadows(ctx context.Context, shadows service.ReviewPassShadows) {
	sweeper, ok := shadows.(interface{ Sweep(context.Context) error })
	if !ok {
		return
	}
	if err := sweeper.Sweep(ctx); err != nil {
		log.Printf("evals: sweeping interrupted shadow passes: %v", err)
	}
}

// watchReviewShadows fails the shadow passes whose reviewer exited without
// submitting (LEG-1092), on each tick of the review engine's holder.
func watchReviewShadows(ctx context.Context, shadows service.ReviewPassShadows) {
	watcher, ok := shadows.(interface{ Watch(context.Context) error })
	if !ok {
		return
	}
	if err := watcher.Watch(ctx); err != nil {
		log.Printf("evals: watching shadow reviewers: %v", err)
	}
}
