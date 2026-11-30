package tui

import (
	"context"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/agents"
	"github.com/cpave3/legato/internal/tui/clipboard"
	"github.com/cpave3/legato/internal/tui/detail"
	"github.com/cpave3/legato/internal/tui/overlay"
	"github.com/cpave3/legato/internal/tui/statusbar"
)

// What an overlay answered, and what came of work started in the background.
// A result goes only to the overlay that asked for it, when it is still open.

func (a App) handleSearchResults(msg SearchResultsMsg) (tea.Model, tea.Cmd) {
	if a.overlayType == overlaySearch {
		a.activeOverlay = a.activeOverlay.(overlay.SearchOverlay).SetResults(msg.Results)
	}
	return a, nil
}

func (a App) handleImportResults(msg ImportRemoteResultsMsg) (tea.Model, tea.Cmd) {
	if a.overlayType != overlayImport {
		return a, nil
	}
	open := a.activeOverlay.(overlay.ImportOverlay)
	if msg.Err != "" {
		a.activeOverlay = open.SetError(msg.Err)
	} else {
		a.activeOverlay = open.SetResults(msg.Results)
	}
	return a, nil
}

func (a App) handleImportDone(msg importRemoteDoneMsg) (tea.Model, tea.Cmd) {
	if msg.Err != "" {
		a.pendingImport = ""
		a.statusBar, _ = a.statusBar.Update(statusbar.ProgressMsg{})
		a.statusBar, _ = a.statusBar.Update(statusbar.ErrorMsg{Text: "import failed: " + msg.Err})
		return a, nil
	}
	a.pendingNav = msg.TicketID
	return a, a.board.Init()
}

func (a App) handleLinkPRResult(msg overlay.LinkPRResultMsg) (tea.Model, tea.Cmd) {
	if a.overlayType != overlayLinkPR {
		return a, nil
	}
	open := a.activeOverlay.(overlay.LinkPROverlay)
	if msg.Err != "" {
		a.activeOverlay = open.SetError(msg.Err)
	} else {
		a.activeOverlay = open.SetResult(msg.Status)
	}
	return a, nil
}

func (a App) handleTargetedPRDone(msg targetedPRDoneMsg) (tea.Model, tea.Cmd) {
	a.statusBar, _ = a.statusBar.Update(statusbar.ProgressMsg{})
	var statusCmd tea.Cmd
	if msg.Err != "" {
		a.statusBar, statusCmd = a.statusBar.Update(statusbar.ErrorMsg{Text: "PR sync failed: " + msg.Err})
	} else {
		a.statusBar, statusCmd = a.statusBar.Update(statusbar.InfoMsg{Text: targetedPROutcome(msg.Meta, msg.Rediscover)})
	}
	return a, tea.Batch(a.board.Init(), statusCmd)
}

func (a App) handleManualRefreshDone(msg manualRefreshDoneMsg) (tea.Model, tea.Cmd) {
	a.statusBar, _ = a.statusBar.Update(statusbar.ProgressMsg{})
	var statusCmd tea.Cmd
	if msg.Err != nil {
		a.statusBar, statusCmd = a.statusBar.Update(statusbar.ErrorMsg{Text: msg.Err.Error()})
	} else if text, failed := providerSyncSummary(msg.Result); failed {
		a.statusBar, statusCmd = a.statusBar.Update(statusbar.ErrorMsg{Text: text})
	} else {
		a.statusBar, statusCmd = a.statusBar.Update(statusbar.InfoMsg{Text: text})
	}
	return a, tea.Batch(a.board.Init(), statusCmd)
}

func (a App) handleWorktreeSubmit(msg overlay.WorktreeSubmitMsg) (tea.Model, tea.Cmd) {
	a = a.closeOverlay()
	svc := a.worktreeSvc
	taskID := msg.TaskID
	a.statusBar, _ = a.statusBar.Update(statusbar.ProgressMsg{Text: "creating worktree for " + taskID + "..."})
	return a, func() tea.Msg {
		if _, err := svc.Create(context.Background(), taskID, msg.PrimaryDir, msg.Branch, msg.BaseBranch); err != nil {
			return worktreeCreateDoneMsg{TaskID: taskID, Err: err.Error()}
		}
		return worktreeCreateDoneMsg{TaskID: taskID}
	}
}

func (a App) handleWorktreeCreated(msg worktreeCreateDoneMsg) (tea.Model, tea.Cmd) {
	a.statusBar, _ = a.statusBar.Update(statusbar.ProgressMsg{})
	if msg.Err != "" {
		a.statusBar, _ = a.statusBar.Update(statusbar.ErrorMsg{Text: "worktree failed: " + msg.Err})
		return a, nil
	}
	a.statusBar, _ = a.statusBar.Update(statusbar.InfoMsg{Text: "worktree created"})
	return a, a.board.Init()
}

func (a App) handleArchivedRestore(msg overlay.ArchivedRestoreMsg) (tea.Model, tea.Cmd) {
	if err := a.svc.RestoreTask(context.Background(), msg.CardID); err != nil {
		return a, func() tea.Msg { return statusbar.ErrorMsg{Text: err.Error()} }
	}
	return a.closeOverlay().manualRefresh()
}

func (a App) openURLPickerOverlay(msg detail.OpenURLPickerMsg) (tea.Model, tea.Cmd) {
	a.activeOverlay = overlay.NewOpenURL(msg.Provider, msg.ProviderURL, msg.PRURL, a.width, a.height)
	a.overlayType = overlayOpenURL
	return a, nil
}

func (a App) handleOpenURLSelected(msg overlay.OpenURLSelectedMsg) (tea.Model, tea.Cmd) {
	a = a.closeOverlay()
	if err := clipboard.OpenURL(msg.URL); err != nil {
		return a, func() tea.Msg {
			return statusbar.ErrorMsg{Text: fmt.Sprintf("Open failed: %v", err)}
		}
	}
	return a, nil
}

// handlePlanEdited reads the plan again through the service layer, which
// keeps the engine import out of the overlay package, and gives it to the
// overlay to show.
func (a App) handlePlanEdited(msg overlay.PlanEditedMsg) (tea.Model, tea.Cmd) {
	if a.overlayType != overlayPlanApproval {
		return a, nil
	}
	var plan *service.SwarmPlan
	err := msg.Err
	if err == nil && a.swarmSvc != nil {
		plan, err = a.swarmSvc.LoadPlan(msg.PlanPath)
	}
	var cmd tea.Cmd
	a.activeOverlay, cmd = a.activeOverlay.Update(overlay.PlanReloadedMsg{ParentTaskID: msg.ParentTaskID, PlanPath: msg.PlanPath, Plan: plan, Err: err})
	return a, cmd
}

// handleSpawnOffers gives what can be chosen in the spawn overlay to it.
func (a App) handleSpawnOffers(msg tea.Msg) (tea.Model, tea.Cmd) {
	if a.overlayType != overlayAgentSpawn || a.activeOverlay == nil {
		return a, nil
	}
	var cmd tea.Cmd
	a.activeOverlay, cmd = a.activeOverlay.Update(msg)
	return a, cmd
}

func (a App) handleAgentSessionChoice(msg overlay.AgentSessionChoiceMsg) (tea.Model, tea.Cmd) {
	policy := "new"
	if msg.Resume {
		policy = "resume"
	}
	return a.closeOverlay().spawnTaskAgent(msg.Spawn, policy, msg.SessionID, msg.ResumeWorkingDir)
}

func (a App) handleGroupSelected(msg overlay.GroupSelectedMsg) (tea.Model, tea.Cmd) {
	a = a.closeOverlay()
	if a.agentSvc == nil {
		return a, nil
	}
	svc, notify := a.agentSvc, a.notifyTaskChanged
	return a, func() tea.Msg {
		if err := svc.SetTaskGroup(context.Background(), msg.TaskID, msg.Group); err != nil {
			return statusbar.ErrorMsg{Text: "group failed: " + err.Error()}
		}
		if notify != nil {
			notify(msg.TaskID)
		}
		agentList, err := svc.ListAgents(context.Background())
		if err != nil {
			return statusbar.ErrorMsg{Text: "refresh agents: " + err.Error()}
		}
		return agents.AgentsRefreshedMsg{Agents: agentList, SelectTask: msg.TaskID}
	}
}

func (a App) handleToggleNotify(msg agents.ToggleNotifyMsg) (tea.Model, tea.Cmd) {
	if a.agentSvc == nil {
		return a, nil
	}
	svc, taskID := a.agentSvc, msg.TaskID
	return a, func() tea.Msg {
		cur, _ := svc.GetTaskNotifyEnabled(context.Background(), taskID)
		next := !cur
		if err := svc.SetTaskNotifyEnabled(context.Background(), taskID, next); err != nil {
			return agents.NotifyToggledMsg{TaskID: taskID, Enabled: cur, Err: err.Error()}
		}
		return agents.NotifyToggledMsg{TaskID: taskID, Enabled: next}
	}
}

func (a App) handleNotifyToggled(msg agents.NotifyToggledMsg) (tea.Model, tea.Cmd) {
	text := "notify off for " + msg.TaskID
	switch {
	case msg.Err != "":
		text = "notify error: " + msg.Err
	case msg.Enabled:
		text = "notify on for " + msg.TaskID
	}
	a.statusBar, _ = a.statusBar.Update(statusbar.InfoMsg{Text: text})
	a.agentView, _ = a.agentView.Update(msg)
	return a, nil
}

// cancelVoice stops the recording and throws it away.
func (a App) cancelVoice() (tea.Model, tea.Cmd) {
	a.voiceRecording = false
	a.voiceSvc.Stop()
	a.voiceSvc.Cleanup()
	a.agentView, _ = a.agentView.Update(agents.VoiceRecordingMsg{Recording: false})
	return a, func() tea.Msg { return statusbar.InfoMsg{Text: "voice: cancelled"} }
}

func (a App) handleVoiceRecording(msg agents.VoiceRecordingMsg) (tea.Model, tea.Cmd) {
	a.voiceRecording = msg.Recording
	a.agentView, _ = a.agentView.Update(msg)
	if msg.Recording {
		return a, voiceLevelTickCmd()
	}
	return a, nil
}

func (a App) handleVoiceLevel(msg agents.VoiceLevelMsg) (tea.Model, tea.Cmd) {
	a.agentView, _ = a.agentView.Update(msg)
	if a.voiceRecording {
		return a, voiceLevelTickCmd()
	}
	return a, nil
}

func (a App) handleVoiceLevelTick() (tea.Model, tea.Cmd) {
	if !a.voiceRecording || a.voiceSvc == nil {
		return a, nil
	}
	a.agentView, _ = a.agentView.Update(agents.VoiceLevelMsg{Levels: a.voiceSvc.Levels()})
	return a, voiceLevelTickCmd()
}
