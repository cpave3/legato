package tui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/agents"
	"github.com/cpave3/legato/internal/tui/attention"
	"github.com/cpave3/legato/internal/tui/overlay"
	"github.com/cpave3/legato/internal/tui/plan"
	"github.com/cpave3/legato/internal/tui/review"
	"github.com/cpave3/legato/internal/tui/statusbar"
)

// What the event bus tells: each handler reloads what shows the change and
// listens for the next one.

// refreshAgentList reads the agents again.
func refreshAgentList(svc service.AgentService) tea.Cmd {
	return func() tea.Msg {
		agentList, _ := svc.ListAgents(context.Background())
		return agents.AgentsRefreshedMsg{Agents: agentList}
	}
}

// handleBusEvent turns the bus's events into status bar messages, and
// listens on the same channel.
func (a App) handleBusEvent(msg EventBusMsg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch msg.Event.Type {
	case events.EventSyncStarted:
		a.statusBar, _ = a.statusBar.Update(statusbar.SyncStartedMsg{})
	case events.EventSyncCompleted:
		a.statusBar, _ = a.statusBar.Update(statusbar.SyncCompletedMsg{})
	case events.EventSyncFailed:
		a.statusBar, _ = a.statusBar.Update(statusbar.SyncFailedMsg{})
	case events.EventSyncError, events.EventAuthFailed, events.EventRateLimited, events.EventTransitionFailed:
		if p, ok := msg.Event.Payload.(events.ErrorPayload); ok {
			a.statusBar, _ = a.statusBar.Update(statusbar.ErrorMsg{Text: p.Message})
		}
	case events.EventAgentStarted, events.EventAgentDied:
		if a.active == viewAgents && a.agentSvc != nil {
			cmds = append(cmds, refreshAgentList(a.agentSvc))
		}
	}
	if msg.ch != nil {
		cmds = append(cmds, a.listenEventBusCh(msg.ch))
	}
	return a, tea.Batch(cmds...)
}

// handleCardUpdate reloads the board when a card or an agent changed, and
// the agent list while it is in front.
func (a App) handleCardUpdate() (tea.Model, tea.Cmd) {
	cmds := []tea.Cmd{a.board.Init()}
	if a.active == viewAgents && a.agentSvc != nil {
		cmds = append(cmds, refreshAgentList(a.agentSvc))
	}
	if a.cardUpdateSub != nil {
		cmds = append(cmds, a.listenCardUpdates())
	}
	if a.cardMoveSub != nil {
		cmds = append(cmds, a.listenCardMoves())
	}
	return a, tea.Batch(cmds...)
}

func (a App) handlePRUpdate() (tea.Model, tea.Cmd) {
	return a, tea.Batch(a.board.Init(), a.listenPRUpdates())
}

// handleSwarmUpdate reloads the board, so badges refresh live, and the agent
// list, so newly dispatched workers show in the agents view in real time.
func (a App) handleSwarmUpdate(msg swarmUpdateMsg) (tea.Model, tea.Cmd) {
	cmds := []tea.Cmd{a.board.Init()}
	if a.agentSvc != nil {
		cmds = append(cmds, refreshAgentList(a.agentSvc))
	}
	if a.planSettledElsewhere(msg.Payload) {
		a = a.closeOverlay()
		cmds = append(cmds, func() tea.Msg {
			return statusbar.InfoMsg{Text: "Plan resolved on another surface"}
		})
	}
	cmds = append(cmds, a.listenSwarmUpdates())
	return a, tea.Batch(cmds...)
}

// planSettledElsewhere reports whether the plan whose approval is open was
// resolved on another surface (the web, another TUI).
func (a App) planSettledElsewhere(change events.SwarmChangedPayload) bool {
	approval, open := a.activeOverlay.(overlay.PlanApprovalOverlay)
	if a.overlayType != overlayPlanApproval || !open || approval.ParentTaskID() != change.ParentTaskID {
		return false
	}
	return change.NewStatus == "plan_applied" || change.NewStatus == "rejected"
}

func (a App) handleReviewUpdate(msg reviewUpdateMsg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	if a.active == viewReview {
		var cmd tea.Cmd
		a.reviewView, cmd = a.reviewView.Update(review.ReviewChangedMsg{TourID: msg.Payload.TourID})
		cmds = append(cmds, cmd)
	}
	cmds = append(cmds, a.loadReviewBadges())
	if a.reviewSub != nil {
		cmds = append(cmds, a.listenReviewUpdates())
	}
	return a, tea.Batch(cmds...)
}

func (a App) handleAttentionUpdate() (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	if a.active == viewAttention {
		var cmd tea.Cmd
		a.attentionView, cmd = a.attentionView.Update(attention.ChangedMsg{})
		cmds = append(cmds, cmd)
	}
	if a.attentionSub != nil {
		cmds = append(cmds, a.listenAttentionUpdates())
	}
	return a, tea.Batch(cmds...)
}

// handleWorkUpdate shows the work as the engine has it now: on the cards, in
// an open detail view, and beside the agents.
func (a App) handleWorkUpdate() (tea.Model, tea.Cmd) {
	a.showWork()
	a.showAgentWork(a.agentView.AgentList())
	if a.workSub == nil {
		return a, nil
	}
	return a, a.listenWorkUpdates()
}

func (a App) handleDurablePlanUpdate(msg durablePlanUpdateMsg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	if a.active == viewPlans {
		var cmd tea.Cmd
		a.planView, cmd = a.planView.Update(plan.ChangedMsg{PlanID: msg.Payload.PlanID})
		cmds = append(cmds, cmd)
	}
	if a.durablePlanSub != nil {
		cmds = append(cmds, a.listenDurablePlanUpdates())
	}
	return a, tea.Batch(cmds...)
}

// handlePlanProposal shows the approval overlay for a plan a conductor
// proposed.
func (a App) handlePlanProposal(msg planProposalMsg) (tea.Model, tea.Cmd) {
	next, cmd := a.openPlanApprovalOverlayWithMode(msg.ParentTaskID, msg.PlanPath, msg.ReplySocket, msg.Mode)
	return next, tea.Batch(cmd, a.listenPlanProposals())
}
