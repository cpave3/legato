package main

import (
	"context"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
)

// handoffReconcileEvery is how often a worker brings its handoffs' states in
// line with their cards, besides when a card moves in this process: a card
// moved by another process (legato task update) may tell this one nothing.
const handoffReconcileEvery = 30 * time.Second

// sandboxAvailable says whether this Legato's agents can run in its sandbox:
// the configuration and bwrap on PATH, not the whole sandbox plan.
func sandboxAvailable(cfg *config.Config) bool {
	return cfg.Agents.Sandbox.Enabled && (sandbox.Bwrap{}).Available() == nil
}

// newHandoffWorker is the worker side of handoffs: the service that makes a
// main's cards and starts their agents, sandboxed and unattended, in clones
// of their repositories. One per process: the review engine builds it
// (startReviewEngine), so its handoff caller is registered whether or not
// this process serves the web UI, and wireTaskHandoffs serves it. Nil
// without agents or a database.
func newHandoffWorker(deps integrationDeps) *service.HandoffWorkerService {
	agents, ok := deps.agents.(service.HandoffAgents)
	if !ok || deps.db == nil {
		return nil
	}
	opts := service.HandoffWorkerOptions{
		Agents:  agents,
		Sandbox: func() bool { return sandboxAvailable(deps.cfg) },
		Bus:     deps.bus,
		// Step 1 of a return gives back the stack an agent built.
		Stacks: service.NewTaskStackService(deps.db, nil),
		// The brief says how the repository opens pull requests.
		PullRequests: pullRequestModes(deps.cfg, deps.db),
	}
	if deps.repos != nil {
		opts.Repositories = deps.repos
	}
	// A make-a-change handoff's session may push its branches and open
	// draft pull requests without asking.
	if deps.approvals != nil && deps.approvals.credentials != nil {
		opts.Grants = deps.approvals.credentials
	}
	handoffs := service.NewHandoffWorkerService(deps.db, opts)
	if deps.approvals != nil && deps.approvals.work != nil {
		handoffs.SetWork(deps.approvals.work)
	}
	var credentials *service.CredentialBroker
	if deps.approvals != nil {
		credentials = deps.approvals.credentials
	}
	sources := handoffAdvertSources(deps.cfg, deps.db, credentials)
	sources.ReviewPasses = reviewPassesAdvert(deps.cfg, deps.db)
	handoffs.SetAdvertSources(sources)
	// Handoff workflows (LEG-722): the worker's workflows with a handoff
	// trigger, which a handoff may run in place of the built-in process.
	if deps.workflows != nil {
		deps.workflows.SetHandoffWorker(handoffs)
		handoffs.SetWorkflows(buildWorkflowTriggerCoordinator(deps.db, deps.workflows, deps.cfg, deps.bus))
	}
	return handoffs
}

// wireTaskHandoffs lets the main instances paired with this Legato hand it
// tasks (POST /api/integrations/handoff/tasks) through the review engine's
// handoff worker, or one of its own without the engine (newHandoffWorker).
// While this process serves the broker, so one Legato does it, it starts
// the agents of handoffs accepted and never started. See
// docs/ai/integrations.md § Handing off a task.
func wireTaskHandoffs(srv *server.Server, deps integrationDeps) (stop func()) {
	var handoffs *service.HandoffWorkerService
	if deps.engine != nil {
		handoffs = deps.engine.handoffs
	}
	if handoffs == nil {
		handoffs = newHandoffWorker(deps)
	}
	if handoffs == nil {
		return func() {}
	}
	srv.SetTaskHandoffs(handoffs)
	addInterruptedResumeRoute(deps.agents, handoffs.ResumeInterrupted)
	// A handed-off card's agent restarts through the handoff: unattended,
	// in the sandbox, its branches granted again.
	if setter, ok := deps.agents.(interface{ SetHandedOffAgents(service.HandedOffAgents) }); ok {
		setter.SetHandedOffAgents(handoffs)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopLoop := handoffs.StartEventLoop(ctx, handoffReconcileEvery)
	if deps.approvals != nil && deps.approvals.brokerOwner != nil {
		owner := deps.approvals.brokerOwner
		go func() {
			if owner() {
				handoffs.ResumePending(ctx)
			}
			whileBrokerOwner(ctx, owner, time.Minute, handoffs.ResumePending)
		}()
	}
	return func() {
		stopLoop()
		cancel()
	}
}
