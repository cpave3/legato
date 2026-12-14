package tui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/agents"
	"github.com/cpave3/legato/internal/tui/board"
	"github.com/cpave3/legato/internal/tui/statusbar"
)

// handleBoardLoaded gives the board its cards, then what Legato knows of
// each beyond the card: its agents, pull requests, swarm and review.
func (a App) handleBoardLoaded(msg board.DataLoadedMsg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	var cmd tea.Cmd
	a.board, cmd = a.board.Update(msg)
	cmds = append(cmds, cmd)
	if a.starterTask != "" {
		a.board.NavigateTo(a.starterTask)
		a.starterTask = ""
		cmds = append(cmds, func() tea.Msg {
			return statusbar.InfoMsg{Text: "Your first task: press a to start an agent on it"}
		})
	}
	a.showWork()
	// An open detail view follows its task away and back.
	if a.active == viewDetail {
		a.detail.SetAway(a.board.AwayTask(a.detail.TaskID()))
	}
	if a.agentSvc != nil {
		a.showAgents()
		a.showCardDurations()
	}
	a.showCardPullRequests()
	if a.swarmSvc != nil {
		a.showCardSwarms()
	}
	cmds = append(cmds, a.loadReviewBadges())
	a.followPendingNav()
	return a, tea.Batch(cmds...)
}

// showAgents puts the agents on their cards, and keeps the agents view's
// list, and its record of what changed, current while the board is in front.
func (a *App) showAgents() {
	agentList, err := a.agentSvc.ListAgents(context.Background())
	if err != nil {
		return
	}
	active := make(map[string]bool, len(agentList))
	states := make(map[string]string, len(agentList))
	slots := make(map[string][]service.SlotAgentSummary)
	engrams := make(map[string]string)
	for taskID, summary := range service.SummarizeRelatedAgents(agentList) {
		active[taskID] = summary.Active
		// The main agent's own state: a slot's is on its chip.
		states[taskID] = summary.MainState
		slots[taskID] = summary.Slots
		engrams[taskID] = summary.Engram
	}
	a.board.SetActiveAgents(active)
	a.board.SetAgentStates(states)
	a.board.SetSlotAgents(slots)
	a.board.SetAgentEngrams(engrams)

	if svc := a.interruptedAgents(); svc != nil {
		if list, err := svc.ListInterruptedAgents(context.Background()); err == nil {
			a.agentView, _ = a.agentView.Update(agents.InterruptedRefreshedMsg{Agents: list})
		}
	}
	a.agentView, _ = a.agentView.Update(agents.AgentsRefreshedMsg{Agents: agentList})
	a.showAgentDurations(agentList)
	a.showAgentWork(agentList)
}

// showWork puts the state of the work on the cards, and in an open detail
// view: one read for all.
func (a *App) showWork() {
	if a.work == nil {
		return
	}
	ids := a.board.TaskIDs()
	if a.active == viewDetail {
		ids = append(ids, a.detail.TaskID())
	}
	work, err := a.work.CardWork(context.Background(), ids)
	if err != nil {
		return
	}
	a.board.SetWork(work)
	if a.active == viewDetail {
		a.detail.SetWork(work[a.detail.TaskID()])
	}
}

// showAgentWork puts the state of each agent's work item beside it.
func (a *App) showAgentWork(agentList []service.AgentSession) {
	if a.work == nil {
		return
	}
	ids := make([]string, 0, len(agentList))
	for _, agent := range agentList {
		ids = append(ids, agent.ExecutionID)
	}
	if work, err := a.work.AgentWork(context.Background(), ids); err == nil {
		a.agentView.SetWork(work)
	}
}

// taskDurations reads how long the tasks' agents worked and waited, nil when
// there is nothing to show.
func (a *App) taskDurations(taskIDs []string) map[string]service.DurationData {
	if len(taskIDs) == 0 {
		return nil
	}
	durations, err := a.agentSvc.GetTaskDurations(context.Background(), taskIDs)
	if err != nil || len(durations) == 0 {
		return nil
	}
	return durations
}

func (a *App) showAgentDurations(agentList []service.AgentSession) {
	taskIDs := make([]string, 0, len(agentList))
	for _, ag := range agentList {
		taskIDs = append(taskIDs, ag.TaskID)
	}
	if len(taskIDs) == 0 {
		return
	}
	// Each row's own slot's time, not its card's (LEG-1052).
	durations, err := a.agentSvc.GetAgentDurations(context.Background(), taskIDs)
	if err != nil || len(durations) == 0 {
		return
	}
	shown := make(map[string]agents.DurationData, len(durations))
	for id, d := range durations {
		shown[id] = agents.DurationData{Working: d.Working, Waiting: d.Waiting}
	}
	a.agentView.SetDurations(shown)
}

func (a *App) showCardDurations() {
	durations := a.taskDurations(a.board.TaskIDs())
	if durations == nil {
		return
	}
	shown := make(map[string]board.DurationData, len(durations))
	for id, d := range durations {
		shown[id] = board.DurationData{Working: d.Working, Waiting: d.Waiting}
	}
	a.board.SetDurations(shown)
}

// showCardPullRequests puts the pull requests on their cards, in stack order.
func (a *App) showCardPullRequests() {
	taskIDs := a.board.TaskIDs()
	if len(taskIDs) == 0 {
		return
	}
	if prStates := a.pullRequestStates(taskIDs); len(prStates) > 0 {
		a.board.SetPRStates(prStates)
	}
}

func (a *App) showCardSwarms() {
	stats := make(map[string]board.SwarmStats)
	for _, id := range a.board.TaskIDs() {
		subs, err := a.swarmSvc.ListSubtaskInfos(context.Background(), id)
		if err != nil || len(subs) == 0 {
			continue
		}
		stats[id] = swarmStats(subs)
	}
	if len(stats) > 0 {
		a.board.SetSwarmStats(stats)
	}
}

// swarmStats counts a swarm's sub-tasks by how far they are.
func swarmStats(subs []service.SwarmSubtaskInfo) board.SwarmStats {
	s := board.SwarmStats{Total: len(subs)}
	for _, sub := range subs {
		switch sub.Status {
		case "done":
			s.Done++
		case "reporting":
			s.InReview++
		case "in_progress":
			s.Building++
		case "queued":
			s.Queued++
		case "cancelled":
			s.Rejected++
		}
	}
	return s
}

// followPendingNav selects the card waited for, such as after a task was
// created. An import is waited for until its card is on the board.
func (a *App) followPendingNav() {
	if a.pendingNav == "" {
		return
	}
	importing := a.pendingNav == a.pendingImport
	if importing && !a.boardHasTask(a.pendingNav) {
		return
	}
	a.board.NavigateTo(a.pendingNav)
	if importing {
		a.pendingImport = ""
		a.statusBar, _ = a.statusBar.Update(statusbar.ProgressMsg{})
	}
	a.pendingNav = ""
}
