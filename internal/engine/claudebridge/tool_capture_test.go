package claudebridge

import (
	"net/http"
	"testing"
)

// A call renamed for the panel keeps the name Claude Code gave it, on the
// stream and in the snapshot, so Legato records both (LEG-906).
func TestAToolCallKeepsItsRawNameBesideThePanelsName(t *testing.T) {
	h := newHarness(t)
	h.mod(hello(nil))
	events := h.subscribe("")

	h.mod(assistantRow("row-a", toolUse("toolu_1", "Bash", map[string]any{"command": "ls"})))
	start := nextEvent(t, events)
	if start["type"] != "tool_call_start" || start["name"] != "bash" || start["rawName"] != "Bash" {
		t.Fatalf("start = %v, want name bash and rawName Bash", start)
	}
	var snap struct {
		ToolCalls []struct {
			Name    string `json:"name"`
			RawName string `json:"rawName"`
		} `json:"toolCalls"`
	}
	if code := h.getJSON("/v1/sessions/task-1", &snap); code != http.StatusOK {
		t.Fatalf("GET snapshot = %d", code)
	}
	if len(snap.ToolCalls) != 1 || snap.ToolCalls[0].Name != "bash" || snap.ToolCalls[0].RawName != "Bash" {
		t.Fatalf("tool calls = %+v", snap.ToolCalls)
	}
}

// The snapshot names the newest event it includes: subscribing since it
// gives what follows the snapshot and nothing it holds already.
func TestTheSnapshotNamesItsLastEvent(t *testing.T) {
	h := newHarness(t)
	h.mod(hello(nil), userRow("row-1", "first"))
	var snap struct {
		LastEventID string `json:"lastEventId"`
	}
	if code := h.getJSON("/v1/sessions/task-1", &snap); code != http.StatusOK || snap.LastEventID == "" {
		t.Fatalf("GET snapshot = %d, lastEventId %q", code, snap.LastEventID)
	}
	events := h.subscribe(snap.LastEventID)
	h.mod(userRow("row-2", "second"))
	if next := nextEvent(t, events); next["content"] != "second" {
		t.Fatalf("first event after the snapshot = %v, want the second prompt", next)
	}
}
