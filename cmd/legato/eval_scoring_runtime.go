package main

import (
	"context"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// scoreEvals scores live evals' runs in the process that serves the broker
// (LEG-912): told of each run this process ends, and sweeping for the rest
// (runs another process ended, or that ended while none scored), threshold
// scores after a token-capture pass and a timeout retried once. It returns
// what stops it.
func (rt *approvalRuntime) scoreEvals(cfg *config.Config, db *store.Store, workflows *service.WorkflowService) (stop func()) {
	if rt == nil || rt.brokerOwner == nil {
		return func() {}
	}
	evals := evalServiceFor(cfg, db)
	scoring := service.NewEvalScoring(db, service.EvalScoringOptions{Evals: evals.List, Owner: rt.brokerOwner})
	ctx, cancel := context.WithCancel(context.Background())
	if workflows != nil {
		workflows.OnRunEnded(scoreInBackground{ctx: ctx, scoring: scoring})
	}
	go func() {
		if rt.brokerOwner() {
			scoring.Sweep(ctx)
		}
		whileBrokerOwner(ctx, rt.brokerOwner, service.EvalScoreSweepEvery, scoring.Sweep)
	}()
	return cancel
}

// scoreInBackground scores an ended run beside the advance loop that ended
// it, which it never holds up.
type scoreInBackground struct {
	ctx     context.Context
	scoring *service.EvalScoring
}

func (b scoreInBackground) RunEnded(_ context.Context, end service.WorkflowRunEnd) {
	go b.scoring.RunEnded(b.ctx, end)
}

func (b scoreInBackground) RunsHeld(ctx context.Context) ([]string, error) {
	return b.scoring.RunsHeld(ctx)
}
