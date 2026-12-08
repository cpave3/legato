package main

import (
	"context"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// evalSkillCheckFor is the skill_check scorer kind (LEG-929): a managed
// skill's check script, run from the skills folder in a plugin action's
// sandbox on a trial's kept files.
func evalSkillCheckFor(cfg *config.Config, db *store.Store) *service.EvalSkillCheck {
	return service.NewEvalSkillCheck(db, skillService(cfg, db), pluginSandbox(cfg))
}

// evalAfterTrialFor is what an eval-started trial's end runs before its
// cleanup (LEG-929): its artifacts kept, read with the checkout-changes
// reader, then its skill_check scorers on them. Its scores are told to
// the other processes as every score write is.
func evalAfterTrialFor(cfg *config.Config, db *store.Store) []service.EvalTrialEnded {
	return service.EvalAfterTrial(service.NewEvalArtifacts(db, gitrepo.Runner{}), evalScoringFor(context.Background(), cfg, db, nil, nil))
}
