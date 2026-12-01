package cli_test

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
)

func (a *hookAgent) session() *store.AgentSession {
	a.t.Helper()
	session, err := a.s.GetAgentSessionByTaskID(context.Background(), a.taskID)
	if err != nil {
		a.t.Fatal(err)
	}
	return session
}

// A tool call's hook is progress, a subagent's too; a turn that begins is
// none by itself.
func TestAToolCallIsProgress(t *testing.T) {
	a := newHookAgent(t)
	a.send([]byte(`{"hook_event_name":"UserPromptSubmit","prompt":"go"}`))
	if got := a.session(); got.LastToolAt != "" || got.ActivityAt == "" {
		t.Fatalf("a turn began: last tool %q, activity at %q", got.LastToolAt, got.ActivityAt)
	}
	a.send([]byte(`{"hook_event_name":"PostToolUse","tool_name":"Read","agent_id":"sub-1"}`))
	if a.session().LastToolAt == "" {
		t.Fatal("a subagent's tool call left no trace")
	}
}

// A bridge's report says since when a call runs, and nothing of the agent's
// activity or of who reports its state; a time to come is now.
func TestABridgeReportsTheCallThatRuns(t *testing.T) {
	a := newHookAgent(t)
	host := cli.StoreBridgeHost(a.s)
	ctx := context.Background()
	if _, err := host.Session(ctx, a.taskID, a.execution); err != nil {
		t.Fatal(err)
	}
	before := a.session()
	since := time.Now().UTC().Add(-10 * time.Minute).Truncate(time.Second)
	if err := host.ToolCalls(ctx, since, since); err != nil {
		t.Fatal(err)
	}
	if got := a.session(); got.ToolSince != since.Format(time.RFC3339) || got.Activity != before.Activity || got.HookSource != before.HookSource {
		t.Fatalf("running since %q, activity %q, source %q", got.ToolSince, got.Activity, got.HookSource)
	}
	if err := host.ToolCalls(ctx, time.Now().Add(time.Hour), time.Time{}); err != nil {
		t.Fatal(err)
	}
	got := a.session()
	if at, err := time.Parse(time.RFC3339, got.LastToolAt); err != nil || at.After(time.Now()) || got.ToolSince != "" {
		t.Fatalf("last tool %q, running since %q; want now and none", got.LastToolAt, got.ToolSince)
	}
}
