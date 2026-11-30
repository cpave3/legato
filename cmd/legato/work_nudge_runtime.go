package main

import (
	"context"
	"fmt"

	"github.com/cpave3/legato/config"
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

// actOnStalls gives the state engine what nudges and heals a stalled item:
// the agents, the workflows, and the review loops once they are wired.
func (rt *approvalRuntime) actOnStalls(agents service.AgentService, workflows *service.WorkflowService) {
	if rt == nil || rt.work == nil {
		return
	}
	reviews := func() *service.ReviewPassService {
		rt.mu.Lock()
		defer rt.mu.Unlock()
		return rt.reviews
	}
	actors := service.WorkActors{
		MessageAuthor: func(ctx context.Context, loopID, text string) error {
			if engine := reviews(); engine != nil {
				return engine.NudgeAuthor(ctx, loopID, text)
			}
			return errNoReviewEngine
		},
		StartPass: func(ctx context.Context, loopID string) error {
			engine := reviews()
			if engine == nil || rt.brokerOwner == nil || !rt.brokerOwner() {
				return errNoReviewEngine
			}
			return engine.StartDuePass(ctx, loopID)
		},
	}
	if messenger, ok := agents.(service.AgentMessenger); ok {
		actors.Message = func(ctx context.Context, taskID, slot, text string) error {
			return messenger.QueueMessage(service.WithAgentSlot(ctx, slot), taskID, text)
		}
	}
	if interrupted, ok := agents.(service.InterruptedAgents); ok {
		actors.Resume = func(ctx context.Context, taskID string) error {
			return interrupted.ResumeInterruptedAgent(ctx, taskID, false)
		}
	}
	if workflows != nil {
		actors.Prompt = func(ctx context.Context, runID, step string) error {
			_, err := workflows.PromptStep(ctx, runID, step)
			return err
		}
		actors.Retry = func(ctx context.Context, runID, step string) error {
			_, err := workflows.Retry(ctx, runID, step, false)
			return err
		}
	}
	rt.work.SetActors(actors)
}
