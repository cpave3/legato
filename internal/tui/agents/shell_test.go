package agents

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/theme"
)

func TestShellKeyOpensTheShellOfTheSelectedAgent(t *testing.T) {
	t.Parallel()
	m := New(theme.NewIcons("unicode"))
	m.SetAgents([]service.AgentSession{{TaskID: "task-1_reviewer", Status: "running"}})

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'$'}})
	if cmd == nil {
		t.Fatal("expected a shell command")
	}
	msg, ok := cmd().(OpenShellMsg)
	if !ok || msg.AgentID != "task-1_reviewer" {
		t.Fatalf("message = %#v, want OpenShellMsg for the selected agent", msg)
	}
}
