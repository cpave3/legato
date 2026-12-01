package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// stallMultiplier reads work.stall_multiplier live.
func stallMultiplier(db *store.Store) func(context.Context) float64 {
	return func(ctx context.Context) float64 {
		cfg, err := settingsFor(db).Effective(ctx)
		if err != nil || cfg == nil {
			return 1
		}
		return cfg.Work.Multiplier()
	}
}

// reviewSlots is review_passes.max_concurrent, 0 (none known) while review
// passes are off.
func reviewSlots(cfg *config.Config) int {
	if !cfg.ReviewPasses.Enabled {
		return 0
	}
	return cfg.ReviewPasses.MaxConcurrent
}

// errNoReviewEngine is a pass asked of a Legato that runs no review loops now.
var errNoReviewEngine = fmt.Errorf("%w: the Legato that serves the broker runs the review engine", service.ErrNudgeElsewhere)

// actOnStalls gives the state engine what nudges and heals a stalled item, and
// what parks one: the agents, the workflows, and the review loops once they
// are wired.
func (rt *approvalRuntime) actOnStalls(db *store.Store, bus *events.Bus, agents service.AgentService, workflows *service.WorkflowService) {
	if rt == nil || rt.work == nil {
		return
	}
	actors := service.WorkActors{service.WorkActAuthor: rt.nudgeAuthor, service.WorkActStartPass: rt.startDuePass}
	maps.Copy(actors, agentActors(agents))
	maps.Copy(actors, rt.parkActors(db, bus))
	if workflows != nil {
		actors[service.WorkActCancelRun] = func(ctx context.Context, on service.WorkActOn, reason string) error {
			return cancelLiveRun(ctx, workflows, on.RunID, reason)
		}
		actors[service.WorkActPrompt] = func(ctx context.Context, on service.WorkActOn, _ string) error {
			_, err := workflows.PromptStep(ctx, on.RunID, on.Step)
			return err
		}
		actors[service.WorkActRetry] = func(ctx context.Context, on service.WorkActOn, _ string) error {
			_, err := workflows.Retry(ctx, on.RunID, on.Step, false)
			return err
		}
	}
	rt.work.SetActors(actors)
}

func agentActors(agents service.AgentService) service.WorkActors {
	actors := service.WorkActors{}
	if messenger, ok := agents.(service.AgentMessenger); ok {
		actors[service.WorkActMessage] = func(ctx context.Context, on service.WorkActOn, text string) error {
			return messenger.QueueMessage(service.WithAgentSlot(ctx, on.Slot), on.TaskID, text)
		}
	}
	if slots, ok := agents.(service.ExecutionStopper); ok {
		actors[service.WorkActStopAgent] = func(ctx context.Context, on service.WorkActOn, _ string) error {
			return slots.KillExecutionInSlot(ctx, on.TaskID, nameOrMain(on.Slot), on.ID)
		}
	}
	if interrupted, ok := agents.(service.InterruptedAgents); ok {
		actors[service.WorkActResume] = func(ctx context.Context, on service.WorkActOn, _ string) error {
			return interrupted.ResumeInterruptedAgent(ctx, on.TaskID, false)
		}
	}
	return actors
}

// reviewPassEngine is the review-pass engine, nil until it is wired.
func (rt *approvalRuntime) reviewPassEngine() *service.ReviewPassService {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.reviews
}

func (rt *approvalRuntime) nudgeAuthor(ctx context.Context, on service.WorkActOn, text string) error {
	if engine := rt.reviewPassEngine(); engine != nil {
		return engine.NudgeAuthor(ctx, on.LoopID, text)
	}
	return errNoReviewEngine
}

// startDuePass starts a pass in the process whose engine ticks.
func (rt *approvalRuntime) startDuePass(ctx context.Context, on service.WorkActOn, _ string) error {
	engine := rt.reviewPassEngine()
	if engine == nil || rt.brokerOwner == nil || !rt.brokerOwner() {
		return errNoReviewEngine
	}
	return engine.StartDuePass(ctx, on.LoopID)
}

// parkActors are what parks a work item, but its runs and agents: each by the
// path it has.
func (rt *approvalRuntime) parkActors(db *store.Store, bus *events.Bus) service.WorkActors {
	return service.WorkActors{
		service.WorkActEndLoop: func(ctx context.Context, on service.WorkActOn, _ string) error {
			engine := rt.reviewPassEngine()
			if engine == nil {
				// No engine runs loops here; one that is open is closed all
				// the same, its reviewer by its own listing.
				engine = service.NewReviewPassService(db, service.ReviewPassOptions{Config: reviewPassConfig(rt.cfg), Bus: bus})
			}
			_, err := engine.Close(ctx, on.LoopID, service.ReviewOutcomeCancelled)
			return err
		},
		service.WorkActCloseApproval: func(ctx context.Context, on service.WorkActOn, reason string) error {
			approval, err := rt.approvals.Get(ctx, on.ID)
			if err != nil {
				return err
			}
			return rt.approvals.Withdraw(ctx, approval.Source, approval.SourceKey, reason)
		},
		service.WorkActCloseItem: func(ctx context.Context, on service.WorkActOn, _ string) error {
			return closeParkedItem(ctx, db, on.ID)
		},
		service.WorkActRejectPlan: func(ctx context.Context, on service.WorkActOn, _ string) error {
			return rejectParkedPlan(ctx, db, bus, on.ID)
		},
		service.WorkActCloseBrief: func(ctx context.Context, on service.WorkActOn, _ string) error {
			_, err := db.MarkReviewBriefsQueueDone(ctx, []string{on.LoopID}, "")
			return err
		},
	}
}

// cancelLiveRun cancels a run, unless it ended meanwhile: with its parent, say.
func cancelLiveRun(ctx context.Context, workflows *service.WorkflowService, runID, reason string) error {
	if _, err := workflows.Cancel(ctx, runID, reason); err != nil && !errors.Is(err, store.ErrWorkflowStateConflict) {
		return err
	}
	return nil
}

// closeParkedItem closes an operator item that is open: its agent's end may
// have closed it.
func closeParkedItem(ctx context.Context, db *store.Store, id string) error {
	item, err := db.GetOperatorItem(ctx, id)
	if err != nil || item.Status != store.OperatorItemOpen {
		return err
	}
	if err := db.CloseOperatorItem(ctx, item.ID, item.ExecutionID, store.OperatorItemParked); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	service.NotifyOperatorItemsChanged(item.TaskID)
	return nil
}

// rejectParkedPlan rejects a plan that waits for a verdict; a swarm's pending
// one goes.
func rejectParkedPlan(ctx context.Context, db *store.Store, bus *events.Bus, id string) error {
	if task, swarm := strings.CutPrefix(id, "swarm:"); swarm {
		return db.DeletePendingPlan(ctx, task)
	}
	return service.NewPlanService(db, nil, bus).Reject(ctx, id)
}

func nameOrMain(slot string) string {
	if slot == "" {
		return store.SlotMain
	}
	return slot
}
