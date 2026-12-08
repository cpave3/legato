package main

import (
	"context"
	"time"

	"github.com/cpave3/legato/config"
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
		SandboxOn: func(context.Context) bool { return cfg.Agents.Sandbox.Enabled },
		MaxConcurrent: func(ctx context.Context) int {
			effective, err := settingsFor(db).Effective(ctx)
			if err != nil {
				return cfg.Evals.MaxConcurrentTrials()
			}
			return effective.Evals.MaxConcurrentTrials()
		},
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
