package tui

import (
	"context"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/cpave3/legato/internal/tui/agents"
	"github.com/cpave3/legato/internal/tui/attention"
	"github.com/cpave3/legato/internal/tui/board"
	"github.com/cpave3/legato/internal/tui/detail"
	"github.com/cpave3/legato/internal/tui/overlay"
	"github.com/cpave3/legato/internal/tui/plan"
	"github.com/cpave3/legato/internal/tui/report"
	"github.com/cpave3/legato/internal/tui/review"
	"github.com/cpave3/legato/internal/tui/statusbar"
)

// Update handles messages, and keeps the spinner turning for as long as the
// view in front shows an agent at work.
func (a App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, tick := msg.(spinnerTickMsg); tick {
		return a.handleSpinnerTick()
	}
	if _, updated := msg.(LegatoUpdatedMsg); updated {
		return a.legatoUpdated()
	}
	model, cmd := a.update(msg)
	if app, ok := model.(App); ok {
		return app.keepSpinning(cmd)
	}
	return model, cmd
}

// update says which handler each message goes to. It decides nothing else:
// what a message does belongs in its handler.
func (a App) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if next, cmd, ok := a.updateApprovals(msg); ok {
		return next, cmd
	}

	switch msg := msg.(type) {
	case tea.KeyMsg:
		return a.handleKey(msg)
	case tea.WindowSizeMsg:
		return a.handleWindowSize(msg)

	// Going back to the board.
	case agents.ReturnToBoardMsg:
		a = a.setMode(viewBoard)
		a.agentView.StopPolling()
		return a, nil
	case detail.BackToBoard, report.ReturnToBoardMsg, review.ReturnToBoardMsg,
		plan.ReturnToBoardMsg, attention.ReturnToBoardMsg:
		return a.setMode(viewBoard), nil

	// An overlay that was closed without an answer.
	case overlay.MoveCancelledMsg, overlay.WorkflowTriggerCancelledMsg, overlay.CardContextCancelledMsg,
		overlay.WorkspaceAssignCancelledMsg, overlay.WorkspaceCancelledMsg, overlay.SearchCancelledMsg,
		overlay.HelpClosedMsg, overlay.CreateCancelledMsg, overlay.DeleteCancelledMsg,
		overlay.ArchiveCancelledMsg, overlay.ArchivedCancelledMsg, overlay.ImportCancelledMsg,
		overlay.LinkPRCancelledMsg, overlay.OpenURLCancelledMsg, overlay.TitleEditCancelledMsg,
		overlay.SwarmInitCancelledMsg, overlay.SwarmCancelCancelledMsg, overlay.MacroCancelledMsg,
		overlay.AgentActionCancelledMsg, overlay.GroupCancelledMsg, overlay.AgentSessionCancelledMsg,
		overlay.AgentSpawnCancelledMsg, overlay.WorktreeCancelledMsg:
		return a.closeOverlay(), nil

	// The board and its cards.
	case board.DataLoadedMsg:
		return a.handleBoardLoaded(msg)
	case boardRefreshMsg:
		return a, a.board.Init()
	case reviewBadgesMsg:
		a.board.SetReviewStates(msg.States)
		return a, nil
	case board.OpenDetailMsg:
		return a.handleOpenDetail(msg)
	case detail.CardLoadedMsg:
		return a.handleCardLoaded(msg)
	case board.OpenMoveMsg:
		return a.openMoveOverlay(msg.CardKey)
	case detail.OpenMoveOverlay:
		return a.openMoveOverlay(msg.TaskID)
	case overlay.MoveSelectedMsg:
		return a.handleMoveSelected(msg)
	case board.OpenMoveWorkspaceMsg:
		return a.openMoveWorkspaceOverlay(msg.CardKey)
	case detail.OpenMoveWorkspaceOverlay:
		return a.openMoveWorkspaceOverlay(msg.TaskID)
	case overlay.OpenMoveWorkspaceMsg:
		return a.openMoveWorkspaceOverlay(msg.TaskID)
	case overlay.WorkspaceAssignedMsg:
		return a.handleWorkspaceAssigned(msg)
	case board.OpenWorkspaceMsg:
		return a.openWorkspaceOverlay()
	case overlay.WorkspaceSelectedMsg:
		return a.handleWorkspaceSelected(msg)
	case overlay.SearchQueryChangedMsg:
		return a.handleSearchQuery(msg)
	case SearchResultsMsg:
		return a.handleSearchResults(msg)
	case overlay.SearchSelectedMsg:
		return a.handleSearchSelected(msg)
	case overlay.CreateTaskMsg:
		return a.handleCreateTask(msg)
	case detail.OpenTitleEditOverlay:
		return a.openTitleEditOverlay(msg.TaskID, msg.Title)
	case overlay.TitleEditSubmitMsg:
		return a.handleTitleEditSubmit(msg)
	case board.OpenDeleteMsg:
		return a.openDeleteOverlay(msg.CardKey)
	case detail.OpenDeleteOverlay:
		return a.openDeleteOverlay(msg.TaskID)
	case overlay.DeleteConfirmedMsg:
		return a.handleDeleteConfirmed(msg)
	case overlay.ArchiveConfirmedMsg:
		return a.handleArchiveConfirmed()
	case overlay.ArchivedRestoreMsg:
		return a.handleArchivedRestore(msg)
	case detail.OpenURLPickerMsg:
		return a.openURLPickerOverlay(msg)
	case overlay.OpenURLSelectedMsg:
		return a.handleOpenURLSelected(msg)
	case overlay.WorktreeSubmitMsg:
		return a.handleWorktreeSubmit(msg)
	case worktreeCreateDoneMsg:
		return a.handleWorktreeCreated(msg)

	// The card menu.
	case board.OpenContextMsg:
		return a.openCardContextOverlay(msg.CardKey)
	case overlay.CardContextActionMsg:
		return a.handleCardContextAction(msg)
	case overlay.CardContextLoadWorkflowsMsg:
		return a.handleCardContextLoadWorkflows(msg)
	case taskWorkflowsLoadedMsg:
		return a.handleTaskWorkflowsLoaded(msg)
	case overlay.CardContextStartWorkflowMsg:
		return a.handleCardContextStartWorkflow(msg)
	case taskWorkflowStartedMsg:
		return a.handleTaskWorkflowStarted(msg)
	case overlay.CardContextLoadMacrosMsg:
		return a.handleCardContextLoadMacros(msg)
	case cardMacrosLoadedMsg:
		return a.handleCardMacrosLoaded(msg)
	case overlay.CardContextStartMacroMsg:
		return a.handleCardContextStartMacro(msg)
	case cardMacroStartedMsg:
		return a.handleCardMacroStarted(msg)
	case overlay.CardContextOpenReviewLoopMsg:
		return a.closeOverlay().openReviewLoop(msg.Loop)

	// A workflow trigger that waits for the operator.
	case overlay.WorkflowTriggerSubmitMsg:
		if a.workflowTriggers != nil {
			_, _ = a.workflowTriggers.SupplyInputs(context.Background(), msg.RequestID, map[string]string{"repository": msg.Repository}, msg.Remember)
		}
		return a.closeOverlay(), nil
	case overlay.WorkflowTriggerConfirmMsg:
		if a.workflowTriggers != nil {
			_, _ = a.workflowTriggers.Confirm(context.Background(), msg.RequestID)
		}
		return a.closeOverlay(), nil
	case overlay.WorkflowTriggerSkipMsg:
		if a.workflowTriggers != nil {
			_ = a.workflowTriggers.Skip(context.Background(), msg.RequestID)
		}
		return a.closeOverlay(), nil

	// Ticket providers and pull requests.
	case board.OpenImportMsg:
		return a.openImportOverlay()
	case overlay.ImportQueryChangedMsg:
		return a.handleImportQuery(msg)
	case ImportRemoteResultsMsg:
		return a.handleImportResults(msg)
	case overlay.ImportSelectedMsg:
		return a.handleImportSelected(msg)
	case importRemoteDoneMsg:
		return a.handleImportDone(msg)
	case manualRefreshDoneMsg:
		return a.handleManualRefreshDone(msg)
	case board.OpenLinkPRMsg:
		return a.openLinkPROverlay(msg.CardKey)
	case overlay.LinkPRFetchMsg:
		return a.handleLinkPRFetch(msg)
	case overlay.LinkPRResultMsg:
		return a.handleLinkPRResult(msg)
	case overlay.LinkPRConfirmedMsg:
		return a.handleLinkPRConfirmed(msg)
	case board.RefreshPRMsg:
		return a.runTargetedPRAction(msg.CardKey, false)
	case board.RediscoverPRMsg:
		return a.runTargetedPRAction(msg.CardKey, true)
	case targetedPRDoneMsg:
		return a.handleTargetedPRDone(msg)

	// Swarms and their plans.
	case overlay.SwarmStartMsg:
		return a.handleSwarmStart(msg)
	case detail.SwarmNextStepMsg:
		return a.handleSwarmNextStep(msg)
	case overlay.SwarmFinishConfirmedMsg:
		return a.handleSwarmFinishConfirmed(msg)
	case overlay.SwarmCancelConfirmedMsg:
		return a.handleSwarmCancelConfirmed(msg)
	case planProposalMsg:
		return a.handlePlanProposal(msg)
	case overlay.PlanApproveMsg:
		return a.handlePlanApprove(msg)
	case overlay.PlanRejectMsg:
		return a.handlePlanReject(msg)
	case overlay.PlanCancelMsg:
		return a.handlePlanCancel(msg)
	case overlay.PlanEditedMsg:
		return a.handlePlanEdited(msg)

	// The agents view.
	case agents.InterruptedRefreshedMsg, agents.CaptureOutputMsg, agents.PreviewMsg, agents.ConversationMsg,
		agents.ShownRefreshedMsg, agents.StateTimelinesRefreshedMsg, agents.VoiceTranscribingMsg:
		a.agentView, _ = a.agentView.Update(msg)
		return a, nil
	case agents.AgentsRefreshedMsg:
		a.agentView, _ = a.agentView.Update(msg)
		a.showAgentWork(msg.Agents)
		// The list changed, so what each agent has shown is asked for again,
		// and the interrupted agents are read again beside it.
		return a, tea.Batch(a.loadAgentShown(msg.Agents), a.loadInterrupted())
	case agentTickMsg:
		if a.active != viewAgents || a.agentSvc == nil {
			return a, nil
		}
		return a.handleAgentTick()
	case sparklineTickMsg:
		if a.active != viewAgents || a.agentSvc == nil {
			return a, nil
		}
		return a.handleSparklineTick()
	case attention.OpenAgentMsg:
		// An agent's item in the Attention list: show that agent.
		return a.openAgentView(msg.TaskID)
	case agents.AttachSessionMsg:
		return a.handleAttachSession(msg)
	case agents.OpenShellMsg:
		return a.handleOpenShell(msg)
	case agents.ReloadAgentMsg:
		return a.handleReloadAgent(msg)
	case agents.KillAgentMsg:
		return a.handleKillAgent(msg)
	case agents.ResumeInterruptedMsg:
		return a.handleResumeInterrupted(msg)
	case agents.DismissInterruptedMsg:
		return a.handleDismissInterrupted(msg)
	case agents.ResumeAllInterruptedMsg:
		return a.handleResumeAllInterrupted()
	case agents.ToggleNotifyMsg:
		return a.handleToggleNotify(msg)
	case agents.NotifyToggledMsg:
		return a.handleNotifyToggled(msg)
	case agents.AskReeveMsg:
		return a, a.askReeve(msg)
	case reeveOpenedMsg:
		return a.showReeve(msg)
	case agentUIUpdateMsg:
		return a.handleAgentUIUpdate(msg)
	case agents.OpenShownMsg:
		return a.handleOpenShown(msg)
	case agents.OpenAgentActionMsg:
		return a.openAgentActionOverlay(msg.TaskID, msg.ParentTaskID, msg.Role)
	case overlay.AgentMessageSentMsg:
		return a.handleAgentMessageSent(msg)
	case overlay.AgentCloseConfirmedMsg:
		return a.handleAgentCloseConfirmed(msg)
	case agents.OpenMacroPickerMsg:
		return a.openMacroPickerOverlay()
	case overlay.MacroSelectedMsg:
		return a.handleMacroSelected(msg)
	case agents.OpenGroupMsg:
		return a.openGroupOverlay(msg.TaskID, msg.Group)
	case overlay.GroupSelectedMsg:
		return a.handleGroupSelected(msg)
	case agents.OpenSessionHistoryMsg:
		return a.openSessionHistoryOverlay()
	case sessionHistoryLoadedMsg, overlay.SessionHistorySearchMsg, overlay.SessionHistoryRefusedMsg,
		overlay.SessionHistoryCancelledMsg, overlay.SessionRestoreMsg:
		model, cmd, _ := a.updateSessionHistory(msg)
		return model, cmd

	// Starting an agent.
	case agents.OpenAgentSpawnMsg:
		return a.openAgentSpawnOverlay(msg.TaskID, msg.Title)
	case overlay.AgentSpawnPathChangedMsg:
		return a, a.suggestSpawnDirectories(msg.Query)
	case overlay.AgentSpawnEngramsWantedMsg:
		return a, a.spawnEngrams(msg.Dir, msg.TaskID)
	case overlay.AgentSpawnModelsWantedMsg:
		return a, a.spawnModels(msg.Dir)
	case overlay.AgentSpawnSavePresetMsg:
		return a, a.saveSpawnPreset(msg.Path)
	case overlay.AgentSpawnSuggestionsMsg, overlay.AgentSpawnPresetsMsg, overlay.AgentSpawnEngramsMsg, overlay.AgentSpawnModelsMsg:
		return a.handleSpawnOffers(msg)
	case overlay.AgentSpawnSubmitMsg:
		return a.handleAgentSpawnSubmit(msg)
	case overlay.AgentSessionChoiceMsg:
		return a.handleAgentSessionChoice(msg)

	// Voice dictation.
	case agents.VoiceToggleMsg:
		return a.handleVoiceToggle(msg)
	case agents.VoiceRecordingMsg:
		return a.handleVoiceRecording(msg)
	case agents.VoiceLevelMsg:
		return a.handleVoiceLevel(msg)
	case voiceLevelTickMsg:
		return a.handleVoiceLevelTick()
	case agents.VoiceTranscriptionMsg:
		return a.handleVoiceTranscription(msg)

	// Reports, reviews and usage.
	case report.CopyReportMsg:
		return a.handleCopyReport(msg)
	case report.ReportLoadedMsg:
		a.reportView, _ = a.reportView.Update(msg)
		return a, nil
	case review.QueueLoadedMsg, review.TourLoadedMsg, review.DiffLoadedMsg, review.ActionDoneMsg:
		var cmd tea.Cmd
		a.reviewView, cmd = a.reviewView.Update(msg)
		return a, cmd
	case usageLoadedMsg:
		return a.handleUsageLoaded(msg)
	case usageTickMsg:
		return a, a.loadUsage()
	case subscriptionUsageLoadedMsg:
		return a.handleSubscriptionUsageLoaded(msg)
	case subscriptionUsageTickMsg:
		return a, a.loadSubscriptionUsage()

	// Changes told by the event bus.
	case EventBusMsg:
		return a.handleBusEvent(msg)
	case cardUpdateMsg:
		return a.handleCardUpdate()
	case prUpdateMsg:
		return a.handlePRUpdate()
	case swarmUpdateMsg:
		return a.handleSwarmUpdate(msg)
	case reviewUpdateMsg:
		return a.handleReviewUpdate(msg)
	case workUpdateMsg:
		return a.handleWorkUpdate()
	case attentionUpdateMsg:
		return a.handleAttentionUpdate()
	case durablePlanUpdateMsg:
		return a.handleDurablePlanUpdate(msg)

	// The status bar.
	case statusbar.ClearTransientMsg, statusbar.ErrorMsg:
		a.statusBar, _ = a.statusBar.Update(msg)
		return a, nil
	case statusbar.InfoMsg:
		// A notice a command produced, such as what an agent showed. The
		// status bar's own command clears it after a moment.
		var cmd tea.Cmd
		a.statusBar, cmd = a.statusBar.Update(msg)
		return a, cmd
	}
	return a.forwardToActiveView(msg)
}

// closeOverlay closes the overlay in front.
func (a App) closeOverlay() App {
	a.overlayType, a.activeOverlay = overlayNone, nil
	return a
}

// updateDetail gives a message to the detail view.
func (a App) updateDetail(msg tea.Msg) (App, tea.Cmd) {
	model, cmd := a.detail.Update(msg)
	a.detail = model.(detail.Model)
	return a, cmd
}

// forwardToActiveView gives a message the app does not know to the view in
// front.
func (a App) forwardToActiveView(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch a.active {
	case viewBoard:
		a.board, cmd = a.board.Update(msg)
	case viewDetail:
		a, cmd = a.updateDetail(msg)
	}
	return a, cmd
}

// handleKey gives a key to the overlay in front, or to the binding it
// resolves to.
func (a App) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if a.overlayType != overlayNone {
		return a.handleOverlayKey(msg)
	}

	// Escape during recording cancels without transcribing.
	if msg.Type == tea.KeyEsc && a.voiceRecording {
		return a.cancelVoice()
	}

	ctx := a.hotkeyContext()
	binding, ok := a.hotkeys.Resolve(msg, ctx)
	if !ok {
		if ctx.InputFocused {
			return a.delegateKey(msg)
		}
		return a, nil
	}
	return a.dispatchHotkey(binding, msg)
}

// handleOverlayKey: help explicitly overrides non-input overlays; all other
// keys stay with the active overlay.
func (a App) handleOverlayKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyCtrlC {
		return a, tea.Quit
	}
	if msg.String() == "?" && !overlay.ConsumesPrintableInput(a.activeOverlay) {
		return a.openHelpOverlay()
	}
	var cmd tea.Cmd
	a.activeOverlay, cmd = a.activeOverlay.Update(msg)
	return a, cmd
}

// handleWindowSize tells every view its size: the bar along the bottom takes
// one line of all but the detail view.
func (a App) handleWindowSize(msg tea.WindowSizeMsg) (tea.Model, tea.Cmd) {
	a.width = msg.Width
	a.height = msg.Height
	contentHeight := msg.Height - 1

	var boardCmd, detailCmd tea.Cmd
	a.board, boardCmd = a.board.Update(tea.WindowSizeMsg{Width: msg.Width, Height: contentHeight})
	if a.active == viewDetail {
		a, detailCmd = a.updateDetail(msg)
	}
	a.agentView.SetSize(msg.Width, contentHeight)
	a.reportView.SetSize(msg.Width, contentHeight)
	a.reviewView.SetSize(msg.Width, contentHeight)
	a.statusBar, _ = a.statusBar.Update(msg)
	return a, tea.Batch(boardCmd, detailCmd)
}

// handleOpenDetail shows a task. The card is read synchronously: GetCard
// hits local SQLite, not the remote API.
func (a App) handleOpenDetail(msg board.OpenDetailMsg) (tea.Model, tea.Cmd) {
	a = a.setMode(viewDetail)
	card, err := a.svc.GetCard(context.Background(), msg.CardKey)
	if err != nil {
		a.detail = detail.NewLoading(msg.CardKey, a.svc, a.clip, a.editor)
	} else {
		a.detail = detail.New(card, a.svc, a.clip, a.editor)
	}
	a.detail.SetAway(a.board.AwayTask(msg.CardKey))
	if a.designSvc != nil {
		if designs, err := a.designSvc.TaskDesigns(context.Background(), msg.CardKey); err == nil {
			a.detail.SetDesigns(designs, a.webURL)
		}
	}
	a.showWork()
	if a.swarmSvc != nil {
		if subs, err := a.swarmSvc.ListSubtaskInfos(context.Background(), msg.CardKey); err == nil && len(subs) > 0 {
			a.detail.SetSubtasks(subs)
		}
	}
	return a.updateDetail(tea.WindowSizeMsg{Width: a.width, Height: a.height})
}

func (a App) handleCardLoaded(msg detail.CardLoadedMsg) (tea.Model, tea.Cmd) {
	if a.active != viewDetail {
		return a, nil
	}
	return a.updateDetail(msg)
}

func (a App) handleCopyReport(msg report.CopyReportMsg) (tea.Model, tea.Cmd) {
	if a.clip != nil && a.clip.Available() {
		if err := a.clip.Copy(msg.Markdown); err == nil {
			a.statusBar, _ = a.statusBar.Update(statusbar.InfoMsg{Text: "Report copied to clipboard"})
		}
	}
	return a, nil
}

// handleSwarmNextStep answers the detail view's request for a swarm's next
// step.
func (a App) handleSwarmNextStep(msg detail.SwarmNextStepMsg) (tea.Model, tea.Cmd) {
	if a.swarmSvc == nil {
		return a, nil
	}
	if err := a.swarmSvc.NextStep(context.Background(), msg.TaskID); err != nil {
		return a, func() tea.Msg { return statusbar.ErrorMsg{Text: err.Error()} }
	}
	return a, func() tea.Msg {
		return statusbar.InfoMsg{Text: fmt.Sprintf("Advanced swarm for %s", msg.TaskID)}
	}
}
