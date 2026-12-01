package service

import (
	"context"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// StoredAgents are the agents as they are recorded, with what their glance is
// worked out from and no more: for a process that can ask no tmux. reeveWakes
// is reeve.watch.wake.
func StoredAgents(ctx context.Context, db *store.Store, reeveWakes bool) ([]AgentSession, error) {
	sessions, err := db.ListAgentSessions(ctx)
	if err != nil {
		return nil, err
	}
	reachable := sync.OnceValue(func() bool { return reeveReachableIn(ctx, db, reeveWakes) })
	now := time.Now()
	out := make([]AgentSession, 0, len(sessions))
	for _, s := range sessions {
		agent := AgentSession{TaskID: s.TaskID, ExecutionID: s.ExecutionID, Slot: s.Slot, Status: s.Status, Activity: s.Activity,
			OpenItems: s.OpenItems, OpenDoneItems: s.OpenDoneItems, PlanPending: s.PlanPending, Stage: s.WorkStage, Reeve: IsReeveTask(ctx, db, s.TaskID)}
		agent.ReeveWaitSince, agent.ReeveWait = sessionReeveWait(s, reachable, now)
		out = append(out, agent)
	}
	return out, nil
}

// StoredAgents are the agents as they are recorded, asking no tmux.
func (a *agentService) StoredAgents(ctx context.Context) ([]AgentSession, error) {
	return StoredAgents(ctx, a.store, a.reeveWakes)
}
