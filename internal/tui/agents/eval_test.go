package agents

import (
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/theme"
)

func evalAgents() []service.AgentSession {
	return []service.AgentSession{
		{ID: 1, TaskID: "wr-shadow", AgentKind: "codex", Status: "running", Activity: "working", Title: "Health check", Eval: true},
		{ID: 2, TaskID: "LEG-1", AgentKind: "codex", Status: "running", Activity: "working", Title: "Real work"},
	}
}

// The agents list and the ensemble tag an eval's agent "Eval" before its
// task, and no other (spec LEG-905 story 86).
func TestTheAgentsViewTagsEvalAgents(t *testing.T) {
	t.Parallel()
	m := New(theme.NewIcons("unicode"))
	m.SetSize(160, 40)
	m, _ = m.Update(AgentsRefreshedMsg{Agents: evalAgents()})
	view := m.View()
	for _, want := range []string{"codex · Eval · Health check", "codex › Eval › Health check"} {
		if !strings.Contains(view, want) {
			t.Errorf("the list lacks %q: %s", want, view)
		}
	}
	if strings.Contains(view, "Eval · Real work") {
		t.Errorf("a real agent is tagged: %s", view)
	}

	m, _ = m.Update(key('e'))
	if m.Layout() != LayoutGrid {
		t.Fatalf("layout = %v", m.Layout())
	}
	grid := m.View()
	if !strings.Contains(grid, "Eval · Health check") || strings.Contains(grid, "Eval · Real work") {
		t.Errorf("the ensemble's tags are wrong: %s", grid)
	}
}
