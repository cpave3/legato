package cli_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/cli"
)

// postMod posts events to a bridge as the mod does.
func (c *restartableClaude) postMod(endpoint string, events ...map[string]any) {
	c.t.Helper()
	body, err := json.Marshal(map[string]any{"events": events})
	if err != nil {
		c.t.Fatal(err)
	}
	resp, err := http.Post(endpoint+"/mod/events", "application/json", strings.NewReader(string(body)))
	if err != nil {
		c.t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		c.t.Fatalf("events = %d", resp.StatusCode)
	}
}

func (c *restartableClaude) held() int {
	c.t.Helper()
	session, err := c.s.GetAgentSessionByTaskID(context.Background(), c.taskID)
	if err != nil {
		c.t.Fatal(err)
	}
	return session.HeldMessages
}

// A session stopped from its terminal takes no message from Legato until a
// person types there (LEG-1122): the operator's is typed by the host, into the
// terminal of the agent whose bridge it is, and what waits is counted on the
// agent, across a restart of Legato too.
func TestAStoppedClaudeSessionIsTypedToByTheHostAndItsHeldMessagesCounted(t *testing.T) {
	t.Parallel()
	typed := make(chan [3]string, 4)
	claude := newRestartableClaude(t, "stopped-claude", func(deps *cli.BrokerDeps) {
		deps.TypeOperatorMessage = func(_ context.Context, taskID, executionID, text string) error {
			typed <- [3]string{taskID, executionID, text}
			return nil
		}
	})
	first := claude.nextBridge()
	claude.describe(first)
	claude.postMod(first, map[string]any{"type": "messages_held", "held": []string{"[legato peer a] one", "[legato peer b] two"}})
	if got := claude.held(); got != 2 {
		t.Fatalf("held = %d, want 2", got)
	}

	claude.restart()
	second := claude.nextBridge()
	claude.postMod(second, map[string]any{"type": "hello", "sessionId": "claude-1", "cwd": "/work", "held": []string{"[legato peer a] one", "[legato peer b] two"}})
	if got := claude.held(); got != 2 {
		t.Fatalf("held after a restart = %d, want 2", got)
	}

	control := claude.control(second)
	resp, err := http.Post(control+"/v1/sessions/stopped-claude/messages", "application/json", strings.NewReader(`{"content": "go on", "operator": true}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var id any
	for deadline := time.After(10 * time.Second); id == nil; {
		select {
		case line := <-claude.lines:
			if line["type"] == "submit" {
				id = line["id"]
			}
		case <-deadline:
			t.Fatal("the mod never got the message")
		}
	}
	claude.postMod(second, map[string]any{"type": "type_message", "id": id, "text": "go on"})
	select {
	case got := <-typed:
		if got != [3]string{"stopped-claude", "native-stopped-claude", "go on"} {
			t.Fatalf("typed %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the message was never typed")
	}
	claude.postMod(second, map[string]any{"type": "messages_held", "held": []string{}})
	if got := claude.held(); got != 0 {
		t.Fatalf("held once released = %d, want 0", got)
	}
}
