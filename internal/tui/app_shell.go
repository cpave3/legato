package tui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/agents"
	"github.com/cpave3/legato/internal/tui/statusbar"
)

// handleOpenShell opens the operator's own shell in the folder of the
// selected agent (or goes to the one open on its card), then attaches to it
// as Enter attaches to an agent.
func (a App) handleOpenShell(msg agents.OpenShellMsg) (tea.Model, tea.Cmd) {
	shells, tmux, svc := a.shells, a.tmux, a.agentSvc
	if shells == nil || tmux == nil {
		return a, func() tea.Msg {
			return statusbar.ErrorMsg{Text: "Could not open a shell: this Legato has no tmux to start one in"}
		}
	}
	return a, func() tea.Msg {
		shell, _, err := shells.Open(context.Background(), msg.AgentID, 0, 0)
		if err != nil {
			return statusbar.ErrorMsg{Text: "Could not open a shell: " + err.Error()}
		}
		return attachShell(tmux, svc, shell.TmuxSession)()
	}
}

// attachShell attaches to an open shell; tmux sizes its window to the
// terminal that attaches.
func attachShell(tmux service.TmuxManager, svc service.AgentService, session string) tea.Cmd {
	_ = tmux.SetOption(session, "window-size", "latest")
	return tea.ExecProcess(tmux.Attach(session), func(err error) tea.Msg {
		if err != nil {
			return statusbar.ErrorMsg{Text: "Could not attach to the shell: " + err.Error()}
		}
		if svc == nil {
			return nil
		}
		list, _ := svc.ListAgents(context.Background())
		return agents.AgentsRefreshedMsg{Agents: list}
	})
}
