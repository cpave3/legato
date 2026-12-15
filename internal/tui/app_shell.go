package tui

import (
	"context"
	"errors"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cpave3/legato/internal/tui/agents"
	"github.com/cpave3/legato/internal/tui/statusbar"
)

// shellOpenedMsg is a shell open and ready to attach to.
type shellOpenedMsg struct{ session string }

// handleOpenShell opens the operator's own shell in the folder of the
// selected agent (or goes to the one open on its card), then attaches to it
// as Enter attaches to an agent.
func (a App) handleOpenShell(msg agents.OpenShellMsg) (tea.Model, tea.Cmd) {
	shells := a.shells
	if shells == nil {
		return a, func() tea.Msg {
			return statusbar.ErrorMsg{Text: "Could not open a shell: this Legato has no tmux to start one in"}
		}
	}
	return a, func() tea.Msg {
		shell, _, err := shells.Open(context.Background(), msg.AgentID, 0, 0)
		if err != nil {
			return statusbar.ErrorMsg{Text: "Could not open a shell: " + err.Error()}
		}
		return shellOpenedMsg{session: shell.TmuxSession}
	}
}

func (a App) attachShell(msg shellOpenedMsg) (tea.Model, tea.Cmd) {
	if a.tmux == nil {
		return a, nil
	}
	// tmux sizes the window to the terminal that attaches.
	_ = a.tmux.SetOption(msg.session, "window-size", "latest")
	svc := a.agentSvc
	return a, tea.ExecProcess(a.tmux.Attach(msg.session), func(err error) tea.Msg {
		if err != nil && !errors.Is(err, context.Canceled) {
			return statusbar.ErrorMsg{Text: "Could not attach to the shell: " + err.Error()}
		}
		if svc == nil {
			return nil
		}
		list, _ := svc.ListAgents(context.Background())
		return agents.AgentsRefreshedMsg{Agents: list}
	})
}
