package main

import (
	"context"
	"log"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
)

// wireAttention builds an AttentionService with all runtime producers
// registered and reconciled, then attaches it to the server.
func wireAttention(ctx context.Context, db *store.Store, bus *events.Bus, srv *server.Server, reviewSvc *service.ReviewService, agentSvc service.AgentService, approvals *approvalRuntime, updates *service.UpdateService, codeeval *service.CodeEvalService, handoffs *mainHandoffs, reviewPrompt *service.ReviewPromptAttentionAdapter, triggerCoordinator ...*service.WorkflowTriggerCoordinator) *service.AttentionService {
	attention := service.NewAttentionService(db, bus)
	registerNativeSecurityAttention(attention, db)
	registerUsageAttention(attention, db)
	registerKnowledgeAttention(attention, db)
	registerReviewAttention(attention, reviewSvc)
	approvals.registerWorkAttention(attention, db)
	if len(triggerCoordinator) > 0 && triggerCoordinator[0] != nil {
		adapter := service.NewWorkflowTriggerAttentionAdapter(triggerCoordinator[0], db)
		mustRegister(attention.RegisterProducerWithEvents(adapter, events.EventWorkflowTriggerChanged))
		mustRegister(attention.RegisterHandler(adapter.Producer(), adapter))
	}

	if updates != nil {
		adapter := service.NewUpdateAttentionAdapter(updates)
		mustRegister(attention.RegisterProducerWithEvents(adapter, events.EventUpdateChanged))
		mustRegister(attention.RegisterHandler(adapter.Producer(), adapter))
	}
	if codeeval != nil {
		adapter := service.NewCodeEvalAttentionAdapter(codeeval)
		mustRegister(attention.RegisterProducerWithEvents(adapter, events.EventUpdateChanged, events.EventSettingsChanged))
		mustRegister(attention.RegisterHandler(adapter.Producer(), adapter))
	}

	registerReviewPrompt(attention, reviewPrompt)

	registerApprovalAttention(attention, approvals)
	// A Burnlite connection that reads only (c8zdjste), looked at again as
	// Legato syncs the board.
	if approvals != nil && approvals.cfg != nil {
		links := burnliteConnections(approvals.cfg, db)
		mustRegister(attention.RegisterProducerWithEvents(service.NewBurnliteAccessAttentionAdapter(links.Status), events.EventCardsRefreshed))
	}
	mustRegister(attention.RegisterProducer(service.NewRestartAttentionAdapter(db)))
	mustRegister(attention.RegisterProducerWithEvents(engramAttention(db), events.EventAgentStarted, events.EventAgentDied, events.EventAgentCompleted))
	mustRegister(attention.RegisterProducerWithEvents(managedHookAttention(approvals.config(), db), service.ManagedHookAttentionEvents...))
	mustRegister(attention.RegisterProducerWithEvents(service.NewCredentialSocketAttentionAdapter(db), credentialSocketAttentionEvents...))
	mustRegister(registerOperatorItemsAttention(attention, db, agentSvc))
	if handoffs != nil {
		handoffs.registerAttention(attention, approvals.config(), approvals.serverURL())
	}

	mustRegister(attention.Retire(ctx))
	attention.StartEventReconciliation(ctx)
	attention.StartSweep(ctx, service.AttentionSweepInterval)

	srv.SetAttentionService(attention)
	srv.StartAttentionEvents()

	if err := attention.ReconcileAll(ctx); err != nil {
		log.Printf("attention: startup reconciliation: %v", err)
	} else if counts, err := attention.CountsBySignal(ctx); err != nil {
		log.Printf("attention: startup signal counts: %v", err)
	} else {
		log.Printf("attention: startup signal counts: %v", counts)
	}
	return attention
}

// registerReviewAttention lists the ready review tours, for information.
func registerReviewAttention(attention *service.AttentionService, reviews *service.ReviewService) {
	if reviews != nil {
		mustRegister(attention.RegisterProducerWithEvents(service.NewReviewAttentionAdapter(reviews), events.EventReviewChanged))
	}
}

// registerWorkAttention shows the work's decisions, as the state engine keeps
// them, and has the other items say which of them are one.
func (rt *approvalRuntime) registerWorkAttention(attention *service.AttentionService, db *store.Store) {
	if rt == nil || rt.work == nil {
		return
	}
	attention.SetWork(rt.work)
	adapter := service.NewWorkAttentionAdapter(rt.work, db)
	adapter.ReeveWakes = rt.config().Reeve.Watch.Wake
	mustRegister(attention.RegisterProducerWithEvents(adapter, service.WorkAttentionEvents...))
}

// attentionTellEvery is how often a process looks for what to tell of, besides
// when Attention or the work changes.
const attentionTellEvery = time.Minute

// tellAttention tells the operator of each decision and alert as it appears,
// by the notifications that are switched on, until ctx is done.
func (rt *approvalRuntime) tellAttention(ctx context.Context, cfg *config.Config, db *store.Store, bus *events.Bus, attention *service.AttentionService) {
	if rt == nil || rt.work == nil || bus == nil {
		return
	}
	opts := service.AttentionTellerOptions{Handoff: cfg.Notifications.HandoffEnabled(), ServerURL: rt.serverURL(),
		Ready: func() bool { return !rt.work.AsOf().IsZero() }}
	if ntfy := cfg.Notifications.Ntfy; ntfy.Topic != "" {
		opts.Ntfy = service.NewNtfyNotifier(ntfy.URL, ntfy.Topic, ntfy.Token)
	}
	if cfg.Notifications.OS.Enabled {
		opts.Desktop = service.NewOSNotifier()
	}
	go service.NewAttentionTeller(db, attention, opts).Run(ctx, bus, attentionTellEvery)
}

func mustRegister(err error) {
	if err != nil {
		log.Printf("attention: %v", err)
	}
}

// Refusal callbacks publish EventApprovalChanged after recording the incident.
// Both runtime Attention services also recover durable incidents at startup.
func registerNativeSecurityAttention(attention *service.AttentionService, db *store.Store) {
	mustRegister(attention.RegisterProducerWithEvents(service.NewNativeSecurityAttentionAdapter(db),
		events.EventApprovalChanged, events.EventAgentDied, events.EventAgentCompleted))
}

// newReviewPrompt is the Attention producer that prompts a review of local
// work; wireIntegrations gives it the review-pass engine once it runs.
func newReviewPrompt(cfg *config.Config, db *store.Store, workflows *service.WorkflowService) *service.ReviewPromptAttentionAdapter {
	var launcher *service.TaskWorkflowLauncher
	if workflows != nil {
		launcher = service.NewTaskWorkflowLauncher(db, workflows, workflowDiscoveryProvider(cfg, db))
	}
	return service.NewReviewPromptAttentionAdapter(db, launcher)
}

// registerReviewPrompt registers the review prompt and its action with an
// Attention service: the web server's and the TUI's each, so Start review
// passes works from both. Local work in Done or the review column with
// open pull requests no loop reviews raises it.
func registerReviewPrompt(attention *service.AttentionService, reviewPrompt *service.ReviewPromptAttentionAdapter) {
	if reviewPrompt == nil {
		return
	}
	mustRegister(attention.RegisterProducerWithEvents(reviewPrompt, events.EventCardMoved, events.EventCardUpdated, events.EventCardsRefreshed,
		events.EventPRStatusUpdated, events.EventWorkflowChanged, events.EventHandoffChanged))
	mustRegister(attention.RegisterHandler(reviewPrompt.Producer(), reviewPrompt))
}

// registerOperatorItemsAttention registers the producer of what agents post
// with for_operator, reconciled when an item changes and when an agent
// starts or ends, and, with the agent service, its Done and answers.
func registerOperatorItemsAttention(attention *service.AttentionService, db *store.Store, agents service.AgentService) error {
	adapter := service.NewOperatorItemsAttentionAdapter(db)
	messenger, acts := agents.(service.OperatorItemMessenger)
	if acts {
		adapter.SetMessenger(messenger)
	}
	if err := attention.RegisterProducerWithEvents(adapter,
		events.EventOperatorItemsChanged, events.EventAgentStarted, events.EventAgentDied, events.EventAgentCompleted); err != nil {
		return err
	}
	if !acts {
		return nil
	}
	return attention.RegisterHandler(adapter.Producer(), adapter)
}
