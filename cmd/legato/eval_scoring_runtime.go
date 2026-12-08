package main

import (
	"context"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// scoreEvals scores live evals' runs in the process that serves the broker
// (LEG-912): told of each run this process ends, and sweeping for the rest
// (runs another process ended, or that ended while none scored), threshold
// scores after a token-capture pass and a timeout retried once. It returns
// what stops it.
func (rt *approvalRuntime) scoreEvals(cfg *config.Config, db *store.Store, bus *events.Bus, workflows *service.WorkflowService) (stop func()) {
	if rt == nil || rt.brokerOwner == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	scoring := evalScoringFor(ctx, cfg, db, bus, rt.brokerOwner)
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

// evalScoringFor is a process's EvalScoring: what it writes is told on bus
// and to the other processes (IPC eval_scores_changed, LEG-934), so a
// writer of scores outside the sweep (a human score, a judge, a re-score)
// builds its EvalScoring here too and writes through Write. owner says
// whether this process scores; nil scores always.
func evalScoringFor(ctx context.Context, cfg *config.Config, db *store.Store, bus *events.Bus, owner func() bool) *service.EvalScoring {
	return service.NewEvalScoring(db, service.EvalScoringOptions{Evals: evalServiceFor(cfg, db).List, Owner: owner,
		Bus: bus, Tell: evalScoresTeller(ctx, db, broadcastWorkItems)})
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
