package service

import (
	"context"
	"log"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
)

func (c *WorkflowTriggerCoordinator) StartEventLoop(ctx context.Context, bus *events.Bus) func() {
	ctx, cancel := context.WithCancel(ctx)
	caughtUp := c.catchUp(ctx)
	go c.scheduleLoop(ctx, caughtUp)
	if bus == nil {
		return cancel
	}
	ch := bus.Subscribe(events.EventCardMoved)
	reviews := bus.Subscribe(events.EventPRChangesRequested)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case event := <-reviews:
				if payload, ok := event.Payload.(events.PRChangesRequestedPayload); ok {
					if err := c.ChangesRequested(ctx, payload); err != nil {
						log.Printf("workflow triggers: changes requested: %v", err)
					}
				}
			case event := <-ch:
				transitionID := ""
				if payload, ok := event.Payload.(map[string]string); ok {
					transitionID = payload["transition_id"]
				}
				if transitionID != "" {
					if err := c.CaptureTransition(ctx, transitionID); err != nil {
						log.Printf("workflow triggers: capture: %v", err)
					}
				}
			}
		}
	}()
	return cancel
}

// catchUp finishes the requests a start left under way and records the
// schedules' due times missed while no Legato ran. It says whether both
// succeeded: the schedule loop tries again on each tick until they do, as
// nothing else runs them (both are safe to run twice).
func (c *WorkflowTriggerCoordinator) catchUp(ctx context.Context) bool {
	ok := true
	if err := c.Reconcile(ctx); err != nil {
		log.Printf("workflow triggers: startup reconciliation, trying again in a minute: %v", err)
		ok = false
	}
	if err := c.CatchUpSchedules(ctx); err != nil {
		log.Printf("workflow triggers: missed schedules, trying again in a minute: %v", err)
		ok = false
	}
	return ok
}

// scheduleLoop ticks the schedules each minute, just after the minute,
// first catching up again while the start's catch-up has not succeeded.
func (c *WorkflowTriggerCoordinator) scheduleLoop(ctx context.Context, caughtUp bool) {
	for {
		if !caughtUp {
			caughtUp = c.catchUp(ctx)
		}
		// codeeval-ignore lost-errors/log-and-continue: the next tick, a minute on, fires a due time again while it is within scheduleTickWindow
		if err := c.TickSchedules(ctx); err != nil {
			log.Printf("workflow triggers: schedules: %v", err)
		}
		now := time.Now()
		wait := now.Truncate(time.Minute).Add(time.Minute + time.Second).Sub(now)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
