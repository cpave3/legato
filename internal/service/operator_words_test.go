package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// typingTmux shows a screen and records what is typed on it.
type typingTmux struct {
	*mockTmux
	screen string
	typed  []string
}

func (m *typingTmux) TypeMessage(name, text string, ready func(string) error) error {
	if err := ready(m.screen); err != nil {
		return err
	}
	m.typed = append(m.typed, name+": "+text)
	return nil
}

func TestTheOperatorsMessageIsTypedOnlyAtAClaudeMessageBox(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := storetest.New(t)
	rule := strings.Repeat("─", 40)
	tmux := &typingTmux{mockTmux: newMockTmux(), screen: "Interrupted\n" + rule + "\n❯ \n" + rule + "\n  auto mode on\n"}
	typer := NewAgentService(s, tmux, t.TempDir()).(OperatorTyper)
	for id, kind := range map[string]string{"card": "claude-code", "other": "codex"} {
		createTask(t, s, id)
		if err := s.InsertAgentSession(ctx, store.AgentSession{TaskID: id, TmuxSession: "legato-" + id, AgentKind: kind, Status: "running"}); err != nil {
			t.Fatal(err)
		}
		session, err := s.GetAgentSessionByTaskID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.CreateExecution(ctx, store.Execution{ID: "ex-" + id, TaskID: id, ExecutionTaskID: id, Kind: "interactive", Status: store.ExecutionRunning, StartedAt: time.Now(), AgentSessionID: &session.ID}); err != nil {
			t.Fatal(err)
		}
	}

	if err := typer.TypeOperatorMessage(ctx, "card", "ex-card", "go on"); err != nil {
		t.Fatal(err)
	}
	if err := typer.TypeOperatorMessage(ctx, "card", "ex-gone", "go on"); err == nil {
		t.Error("typed for an execution that is not the agent's")
	}
	if err := typer.TypeOperatorMessage(ctx, "other", "ex-other", "go on"); err == nil {
		t.Error("typed into another agent tool")
	}
	tmux.screen = rule + "\n Allow this read?\n ❯ 1. Yes\n Esc to cancel\n"
	if err := typer.TypeOperatorMessage(ctx, "card", "ex-card", "go on"); !errors.Is(err, ErrNotAtMessageBox) {
		t.Errorf("at a dialog: %v, want ErrNotAtMessageBox", err)
	}
	if len(tmux.typed) != 1 || tmux.typed[0] != "legato-card: go on" {
		t.Fatalf("typed %q", tmux.typed)
	}
}

func TestAWorkItemSaysItsStoppedAgentHoldsMessages(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card")
	f.session(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"}, "")
	session, err := f.db.GetAgentSessionByTaskID(context.Background(), "card")
	f.ok(err)
	if changed, err := f.db.SetAgentHeldMessages(context.Background(), session.ID, 2); err != nil || !changed {
		t.Fatalf("SetAgentHeldMessages = %v, %v", changed, err)
	}

	facts := f.read("card")
	state := Derive(facts, f.now)

	const want = "The agent was stopped, with 2 messages held: your next message will start it again"
	if state.Rule != WorkRuleAgentRunning || state.Reason != want {
		t.Fatalf("state = %s: %q, want %q", state.Rule, state.Reason, want)
	}
	if why := workWhy(&facts, &state); why.Facts[1].Text != want {
		t.Fatalf("facts = %+v", why.Facts)
	}
}
