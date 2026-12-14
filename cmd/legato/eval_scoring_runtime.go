package main

import (
	"context"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/server"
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
	// Pure cells (eval trials) and model scores that waited on their budget
	// for 7 days are skipped (LEG-920).
	go expireEvalBudgetWaits(ctx, rt.brokerOwner, evalBudgetsFor(cfg, db, service.EvalTrialWaits(db), scoring))
	return cancel
}

// evalScoringFor is a process's EvalScoring: what it writes is told on bus
// and to the other processes (IPC eval_scores_changed, LEG-934), so a
// writer of scores outside the sweep (a human score, a judge, a re-score)
// builds its EvalScoring here too and writes through Write. owner says
// whether this process scores; nil scores always.
// Each score is asked of the eval's budget first (LEG-920): a model
// judgement over it waits pending.
func evalScoringFor(ctx context.Context, cfg *config.Config, db *store.Store, bus *events.Bus, owner func() bool) *service.EvalScoring {
	scoring := service.NewEvalScoring(db, service.EvalScoringOptions{Evals: evalServiceFor(cfg, db).List, Owner: owner,
		References: evalReferencesFor(cfg, db), Bus: bus, Tell: evalScoresTeller(ctx, db, broadcastWorkItems),
		Budget: evalBudgetsFor(cfg, db).ScoreBudget})
	// skill_check reads a trial's kept files (LEG-929), so a re-score
	// scores as the first score did.
	scoring.SetKind(workflowengine.ScorerKindSkillCheck, evalSkillCheckFor(cfg, db).Score)
	return scoring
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

// evalReferencesFor takes and reads the reference snapshots of this
// Legato's evals: copies under the data folder, engram's memories through
// the engram service (off when engram is), command references run on this
// host (LEG-913).
func evalReferencesFor(cfg *config.Config, db *store.Store) *service.EvalReferences {
	evals := evalServiceFor(cfg, db)
	return service.NewEvalReferences(db, service.EvalReferenceOptions{
		Evals:   evals.List,
		DataDir: config.ResolveDataDir(cfg),
		Memories: func(ctx context.Context) (service.EvalMemories, error) {
			client, err := engramsFor(db).In(ctx, "")
			if err != nil {
				return nil, err
			}
			return client, nil
		},
	})
}

// evalRescorerFor re-scores this Legato's live evals over history, for
// legato eval score and the web routes. It scores in the calling process,
// whether or not it serves the broker: a kind only the broker's scorer
// has (a model judgement) is written pending, and the broker's sweep
// takes it from there.
// What it writes is told as every score write is (bus may be nil, as in
// the CLI).
func evalRescorerFor(cfg *config.Config, db *store.Store, bus *events.Bus) *service.EvalScoring {
	return evalScoringFor(context.Background(), cfg, db, bus, nil)
}

// wireEvalScores gives a web server a run's scores, with the choices each
// human scorer declares now, the operator's human score (LEG-915) and marks
// of captured review findings (LEG-1090), which
// any process may write: it is told on bus and to the other processes.
func wireEvalScores(srv *server.Server, cfg *config.Config, db *store.Store, bus *events.Bus) {
	evals := evalServiceFor(cfg, db).List
	srv.SetEvalScoreReader(service.NewEvalScoreReader(db).WithEvals(evals))
	scoring := evalScoringFor(context.Background(), cfg, db, bus, nil)
	srv.SetHumanScorer(scoring)
	srv.SetFindingMarker(scoring)
}
