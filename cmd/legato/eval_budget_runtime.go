package main

import (
	"context"
	"log"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// evalBudgetsFor is this Legato's eval budgets (LEG-920): the caps counted
// from db and the shared quota (usageQuotaFor). work are the kinds of
// waiting work its expiry sweep ends.
func evalBudgetsFor(cfg *config.Config, db *store.Store, work ...service.EvalBudgetWork) *service.EvalBudgets {
	return service.NewEvalBudgets(db, service.EvalBudgetOptions{Quota: usageQuotaFor(cfg, db), Work: work})
}

// expireEvalBudgetWaits runs the expiry sweep of work waiting on its budget
// (pure cells, model scores) in the process that serves the broker, until
// ctx ends.
func expireEvalBudgetWaits(ctx context.Context, owner func() bool, budgets *service.EvalBudgets) {
	whileBrokerOwner(ctx, owner, service.EvalBudgetSweepEvery, func(ctx context.Context) {
		if err := budgets.ExpireWaits(ctx); err != nil {
			log.Printf("evals: expiring work that waited on its budget: %v", err)
		}
	})
}
