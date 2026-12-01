package main

import (
	"context"
	"fmt"
	"maps"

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
	actors := service.WorkActors{service.WorkActAuthor: rt.nudgeAuthor, service.WorkActStartPass: rt.startDuePass}
	maps.Copy(actors, agentActors(agents))
	if workflows != nil {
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
