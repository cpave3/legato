package store

import (
	"context"
	"testing"
)

// A bridge with no hooks of its own (an ACP agent) reports its turns as
// legacy activity, so the end of one must be kept as a hook's is: held
// workflow steps wait for it (LEG-979).
func TestLegacyActivityKeepsWhenATurnEnded(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "acp-task")
	if err := s.InsertAgentSession(ctx, AgentSession{TaskID: "acp-task", TmuxSession: "legato-acp-task", AgentKind: "antigravity", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	read := func() *AgentSession {
		t.Helper()
		a, err := s.GetAgentSessionByTaskID(ctx, "acp-task")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	id := read().ID

	if err := s.UpdateAgentActivityForSession(ctx, id, ActivityWorking); err != nil {
		t.Fatal(err)
	}
	if got := read().TurnEndedAt; got != "" {
		t.Fatalf("a turn that starts has not ended: %q", got)
	}
	if err := s.UpdateAgentActivityForSession(ctx, id, ActivityWaiting); err != nil {
		t.Fatal(err)
	}
	if got := read().TurnEndedAt; got != "" {
		t.Fatalf("waiting on the operator is not the end of a turn: %q", got)
	}
	if err := s.UpdateAgentActivityForSession(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	ended := read().TurnEndedAt
	if ended == "" {
		t.Fatal("going idle after working did not keep when the turn ended")
	}
	if err := s.UpdateAgentActivityForSession(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	if got := read().TurnEndedAt; got != ended {
		t.Fatalf("an idle report while idle moved the turn's end: %q to %q", ended, got)
	}
}
