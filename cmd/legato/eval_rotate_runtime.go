package main

import (
	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// evalAvailabilityFor is the availability preflight (LEG-925): each
// variant's tool against the effective configuration, the agent tools
// Legato has adapters for, and this process's doctor.
func evalAvailabilityFor(cfg *config.Config, db *store.Store) *service.EvalAvailability {
	return service.NewEvalAvailability(service.EvalAvailabilityOptions{
		Config:         evalVariantConfig(cfg, db),
		Tools:          evalAgentTools,
		SessionCapable: func(name string) bool { return service.SupportsEvalSession(bareAdapters()[name]) },
		Doctor:         processDoctor(cfg),
	})
}

// startRotate picks a rotate eval's variant for each real run this
// process's workflow service starts (LEG-925), by hand or by trigger, in
// every process that starts runs: the pick is one store transaction, so
// processes on one database never take the same slot.
func startRotate(cfg *config.Config, db *store.Store, workflows *service.WorkflowService) {
	if db == nil || workflows == nil {
		return
	}
	availability := evalAvailabilityFor(cfg, db)
	workflows.OnRunCreated(service.NewEvalRotate(db, service.EvalRotateOptions{
		Evals:     evalServiceFor(cfg, db).List,
		Available: availability.Variant,
		Hold:      evalBudgetsFor(cfg, db).RotateCheck(),
	}))
}
