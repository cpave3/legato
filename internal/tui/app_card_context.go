package tui

import (
	"context"
	"errors"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/board"
	"github.com/cpave3/legato/internal/tui/overlay"
	"github.com/cpave3/legato/internal/tui/statusbar"
)

// The card menu (c on a card): its own actions, and the workflows and macros
// it starts. Each starts by a message to the menu's overlay, which shows an
// error itself and closes once something has started.

var (
	errNoWorkflowLauncher = errors.New("workflow launcher is unavailable")
	errNoMacroStarter     = errors.New("macros cannot start agents here")
)

func (a App) openCardContextOverlay(taskID string) (tea.Model, tea.Cmd) {
	a.activeOverlay, _ = overlay.NewCardContext(taskID).Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.overlayType = overlayCardContext
	return a, nil
}

func (a App) handleCardContextAction(msg overlay.CardContextActionMsg) (tea.Model, tea.Cmd) {
	a = a.closeOverlay()
	switch msg.Action {
	case overlay.CardContextOpen:
		return a.Update(board.OpenDetailMsg{CardKey: msg.TaskID})
	case overlay.CardContextMove:
		return a.Update(board.OpenMoveMsg{CardKey: msg.TaskID})
	case overlay.CardContextDelete:
		return a.Update(board.OpenDeleteMsg{CardKey: msg.TaskID})
	}
	return a, nil
}

func (a App) handleCardContextLoadWorkflows(msg overlay.CardContextLoadWorkflowsMsg) (tea.Model, tea.Cmd) {
	if refused, cmd, away := a.refuseAway(msg.TaskID); away {
		return refused.closeOverlay(), cmd
	}
	if a.taskWorkflows == nil {
		return a.Update(taskWorkflowsLoadedMsg{Err: errNoWorkflowLauncher})
	}
	launcher, taskID := a.taskWorkflows, msg.TaskID
	return a, func() tea.Msg {
		workflows, err := launcher.List(context.Background(), taskID)
		return taskWorkflowsLoadedMsg{Workflows: workflows, Err: err, ReviewNotice: launcher.ReviewUnavailable(context.Background(), taskID)}
	}
}

func (a App) handleTaskWorkflowsLoaded(msg taskWorkflowsLoadedMsg) (tea.Model, tea.Cmd) {
	if menu, ok := a.activeOverlay.(overlay.CardContextOverlay); ok {
		a.activeOverlay = menu.SetWorkflows(msg.Workflows, msg.Err).SetReviewNotice(msg.ReviewNotice)
	}
	return a, nil
}

func (a App) handleCardContextStartWorkflow(msg overlay.CardContextStartWorkflowMsg) (tea.Model, tea.Cmd) {
	if a.taskWorkflows == nil {
		return a.Update(taskWorkflowStartedMsg{Err: errNoWorkflowLauncher})
	}
	launcher, name, inputs := a.taskWorkflows, msg.Name, msg.Inputs
	return a, func() tea.Msg {
		run, err := launcher.Start(context.Background(), name, inputs)
		return taskWorkflowStartedMsg{Run: run, Err: err}
	}
}

func (a App) handleTaskWorkflowStarted(msg taskWorkflowStartedMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		return a.showCardContextError(a.withWebLink(msg.Err)), nil
	}
	a = a.closeOverlay()
	a.statusBar, _ = a.statusBar.Update(statusbar.InfoMsg{Text: fmt.Sprintf("Started %s (%s)", msg.Run.Title, msg.Run.ID)})
	return a, nil
}

func (a App) handleCardContextLoadMacros(msg overlay.CardContextLoadMacrosMsg) (tea.Model, tea.Cmd) {
	if refused, cmd, away := a.refuseAway(msg.TaskID); away {
		return refused.closeOverlay(), cmd
	}
	if a.macroStarter == nil {
		return a.Update(cardMacrosLoadedMsg{Err: errNoMacroStarter})
	}
	starter, cards, taskID := a.macroStarter, a.svc, msg.TaskID
	return a, func() tea.Msg {
		list, err := starter.List(context.Background())
		if err != nil {
			return cardMacrosLoadedMsg{Err: err}
		}
		var prs []service.PRMetaView
		if card, err := cards.GetCard(context.Background(), taskID); err == nil && card != nil {
			prs = card.PullRequests
		}
		return cardMacrosLoadedMsg{Items: cardMacroItems(list, prs)}
	}
}

func (a App) handleCardMacrosLoaded(msg cardMacrosLoadedMsg) (tea.Model, tea.Cmd) {
	if menu, ok := a.activeOverlay.(overlay.CardContextOverlay); ok {
		a.activeOverlay = menu.SetMacros(msg.Items, msg.Err)
	}
	return a, nil
}

func (a App) handleCardContextStartMacro(msg overlay.CardContextStartMacroMsg) (tea.Model, tea.Cmd) {
	if a.macroStarter == nil {
		return a.Update(cardMacroStartedMsg{Err: errNoMacroStarter})
	}
	starter, req := a.macroStarter, service.MacroStart{Name: msg.Name, TaskID: msg.TaskID, PR: msg.PR}
	return a, func() tea.Msg {
		result, err := starter.Start(service.WithOperatorWords(context.Background()), req)
		return cardMacroStartedMsg{Name: req.Name, Result: result, Err: err}
	}
}

func (a App) handleCardMacroStarted(msg cardMacroStartedMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		return a.showCardContextError(msg.Err), nil
	}
	a = a.closeOverlay()
	text := "Started the agent with " + msg.Name
	if msg.Result.Queued {
		text = msg.Name + " will be the agent's next message"
	}
	a.statusBar, _ = a.statusBar.Update(statusbar.InfoMsg{Text: text})
	return a, nil
}

// showCardContextError says in the open card menu why something did not
// start.
func (a App) showCardContextError(err error) App {
	if menu, ok := a.activeOverlay.(overlay.CardContextOverlay); ok {
		a.activeOverlay = menu.SetError(err)
	}
	return a
}
