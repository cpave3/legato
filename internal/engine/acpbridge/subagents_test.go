package acpbridge

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// capturedLine is one line of a captured `agy acp` session: "in" is what
// the client sent agy, "out" what agy sent the client.
type capturedLine struct {
	Dir string          `json:"dir"`
	Msg json.RawMessage `json:"msg"`
}

type capturedMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params map[string]any  `json:"params"`
	Result map[string]any  `json:"result"`
}

// replayCapture plays one captured turn of agy 1.5.27 (testdata/agy-*.ndjson,
// recorded through `agy acp` by LEG-1053) through the bridge: agy's updates
// and requests as the fake agent's, and each permission answered in Legato as
// the capture answered it. beforeEnd runs before the turn's answer is given.
func replayCapture(t *testing.T, h *harness, path string, beforeEnd func()) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var lines []capturedLine
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	for scanner.Scan() {
		var line capturedLine
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("go")
	turn := h.agent.turn()
	for index := 1; index < len(lines); index++ {
		var msg capturedMessage
		if err := json.Unmarshal(lines[index].Msg, &msg); err != nil {
			t.Fatal(err)
		}
		switch {
		case lines[index].Dir != "out":
			continue
		case msg.Method == "session/update":
			h.agent.update(msg.Params["update"].(map[string]any))
		case msg.Method == "session/request_permission":
			msg.Params["sessionId"] = "sess-1"
			h.agent.write(map[string]any{"id": msg.ID, "method": msg.Method, "params": msg.Params})
			var answered struct {
				Result struct {
					Outcome struct {
						OptionID string `json:"optionId"`
					} `json:"outcome"`
				} `json:"result"`
			}
			if err := json.Unmarshal(lines[index+1].Msg, &answered); err != nil {
				t.Fatal(err)
			}
			requestID := "request-" + strings.Trim(string(msg.ID), `"`)
			h.event("permission_request", func(e map[string]any) bool { return e["requestId"] == requestID })
			h.post("/permissions/"+requestID, map[string]any{"decision": answered.Result.Outcome.OptionID})
			h.agent.answer()
		case msg.Result != nil:
			if beforeEnd != nil {
				beforeEnd()
			}
			h.agent.endTurn(turn, msg.Result["stopReason"].(string))
			return
		}
	}
	t.Fatal("the capture has no answer to its prompt")
}

func subagentsHarness(t *testing.T) (*harness, *[][]Subagent) {
	lists := &[][]Subagent{}
	var h *harness
	h = newHarness(t, func(o *Options) {
		o.OnSubagents = func(running []Subagent) {
			h.mu.Lock()
			*lists = append(*lists, running)
			h.mu.Unlock()
		}
	})
	return h, lists
}

func spawnCalls(snap sessionSnapshot) []snapshotToolCall {
	var out []snapshotToolCall
	for _, call := range snap.ToolCalls {
		if call.Name == "spawn_agent" {
			out = append(out, call)
		}
	}
	return out
}

const (
	listerCall = "toolu_vrtx_011V3chtBYLuwaFAdJ34RP75"
	writerCall = "toolu_vrtx_01VVxgsJDEZAmHoPix5ecrVB"
	listerLs   = "4582f43f-e66d-426d-ba29-eeb35a675426:toolu_vrtx_01SmbHnKfP5KByCVaUxY5MGp"
	writerFile = "9a675088-d567-43a9-925c-fa659a610ff4:toolu_vrtx_017fR1CkoiXSHKwxwC9RXrwP"
)

func TestAntigravitySubagentsAreShownAsSubagents(t *testing.T) {
	t.Parallel()
	h, lists := subagentsHarness(t)
	replayCapture(t, h, "testdata/agy-subagents-allowed.ndjson", func() {
		h.waitFor("both subagents listed", func() bool {
			return len(*lists) > 0 && len((*lists)[len(*lists)-1]) == 2
		})
		h.mu.Lock()
		running := (*lists)[len(*lists)-1]
		h.mu.Unlock()
		if running[0] != (Subagent{ID: listerCall, Label: "Directory Lister", State: ActivityWorking}) ||
			running[1] != (Subagent{ID: writerCall, Label: "File Writer", State: ActivityWorking}) {
			t.Errorf("running = %+v", running)
		}
		for _, call := range spawnCalls(h.snapshot()) {
			if call.Subagent == nil || call.Subagent.Status != "running" {
				t.Errorf("before the turn ends, %s = %+v", call.CallID, call.Subagent)
			}
		}
	})

	// invoke_subagent is the native panel's subagent card.
	spawned := h.event("subagent_spawned", func(e map[string]any) bool { return e["parentCallId"] == listerCall })
	if spawned["subagentId"] != listerCall || spawned["purpose"] != "Directory Lister" {
		t.Errorf("spawned = %v", spawned)
	}
	h.event("subagent_spawned", func(e map[string]any) bool { return e["parentCallId"] == writerCall })

	// A subagent's tool calls are its activity, never the agent's own calls.
	inner := func(subagent, kind, callID string) map[string]any {
		event := h.event("subagent_event", func(e map[string]any) bool {
			wrapped, _ := e["event"].(map[string]any)
			return e["subagentId"] == subagent && wrapped["type"] == kind && wrapped["callId"] == callID
		})
		return event["event"].(map[string]any)
	}
	ls := inner(listerCall, "tool_call_start", listerLs)
	if ls["name"] != "bash" || ls["display"].(map[string]any)["summary"] != "ls -la" {
		t.Errorf("the lister's call = %v", ls)
	}
	inner(listerCall, "tool_call_result", listerLs)
	write := inner(writerCall, "tool_call_start", writerFile)
	if write["name"] != "patch" || mustJSON(t, write["args"]) != `{"changes":[{"path":"/home/ubuntu/.local/state/legato/reeve/work/agycap/work/hello.txt"}]}` {
		t.Errorf("the writer's call = %v", write)
	}
	inner(writerCall, "tool_call_result", writerFile)
	h.mu.Lock()
	for _, event := range h.events {
		if callID, _ := event["callId"].(string); strings.Contains(callID, ":") {
			t.Errorf("a subagent's call reached the conversation: %v", event)
		}
	}
	h.mu.Unlock()

	// Its permission is asked as the agent's own are.
	asked := h.event("permission_request", func(e map[string]any) bool { return e["requestId"] == "request-1" })
	if asked["tool"] != "bash" || asked["command"] != "ls -la" {
		t.Errorf("the lister's permission = %v", asked)
	}

	// agy holds a turn open while its subagents run: its end is theirs.
	for _, id := range []string{listerCall, writerCall} {
		h.event("subagent_finished", func(e map[string]any) bool { return e["subagentId"] == id && e["reason"] == "stop" })
	}
	h.waitFor("no subagent listed", func() bool { return len((*lists)[len(*lists)-1]) == 0 })

	snap := h.snapshot()
	calls := spawnCalls(snap)
	if len(calls) != 2 {
		t.Fatalf("spawn calls = %+v", snap.ToolCalls)
	}
	for _, call := range calls {
		if call.Subagent == nil || call.Subagent.Status != "finished" || call.Subagent.SubagentID != call.CallID || len(call.Subagent.Events) != 2 {
			t.Errorf("%s = %+v", call.CallID, call.Subagent)
		}
		if _, ended := call.Result["reason"]; ended {
			t.Errorf("the launch's answer is not the subagent's end: %v", call.Result)
		}
	}
	if calls[0].Args["purpose"] != "Directory Lister" || calls[0].Args["agent"] != "self" || calls[0].Args["background"] != true {
		t.Errorf("args = %v", calls[0].Args)
	}
	for _, call := range snap.ToolCalls {
		if strings.Contains(call.CallID, ":") {
			t.Errorf("a subagent's call is in the conversation: %+v", call)
		}
	}
}

func TestAnAntigravitySubagentsDeniedCallIsAToolError(t *testing.T) {
	t.Parallel()
	h, _ := subagentsHarness(t)
	replayCapture(t, h, "testdata/agy-subagents-denied.ndjson", nil)
	failed := h.event("subagent_event", func(e map[string]any) bool {
		wrapped, _ := e["event"].(map[string]any)
		return wrapped["type"] == "tool_call_error"
	})
	if !strings.HasPrefix(failed["event"].(map[string]any)["error"].(string), `permission check failed for unsandboxed "ls -la"`) {
		t.Errorf("failed = %v", failed)
	}
	h.event("subagent_finished", func(e map[string]any) bool { return e["reason"] == "stop" })
}

func TestAnInterruptedTurnInterruptsItsSubagents(t *testing.T) {
	t.Parallel()
	h, lists := subagentsHarness(t)
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("go")
	turn := h.agent.turn()
	h.agent.update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "spawn-1", "name": "invoke_subagent", "kind": "other",
		"status": "in_progress", "rawInput": map[string]any{"Role": "Researcher", "TypeName": "research", "Prompt": "Look."}})
	h.agent.update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "spawn-1", "status": "completed"})
	h.agent.update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "conv-9:t1", "kind": "execute", "status": "pending", "rawInput": map[string]any{"CommandLine": "make"}})
	h.agent.ask(4, "session/request_permission", map[string]any{"sessionId": "sess-1",
		"options":  []any{map[string]any{"optionId": "allow", "kind": "allow_once"}},
		"toolCall": map[string]any{"toolCallId": "conv-9:t1", "kind": "execute", "status": "pending", "rawInput": map[string]any{"CommandLine": "make"}}})
	h.event("permission_request", nil)
	h.waitFor("the subagent waits", func() bool {
		last := (*lists)[len(*lists)-1]
		return len(last) == 1 && last[0].State == ActivityWaiting
	})
	h.post("/interrupt", map[string]any{})
	h.agent.answer()
	h.agent.endTurn(turn, "cancelled")
	h.event("subagent_finished", func(e map[string]any) bool { return e["subagentId"] == "spawn-1" && e["reason"] == "interrupted" })
	if got := spawnCalls(h.snapshot())[0].Subagent; got.Status != "interrupted" {
		t.Errorf("subagent = %+v", got)
	}
}

func TestACallOfNoKnownSubagentIsTheAgentsOwn(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("go")
	turn := h.agent.turn()
	h.agent.update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "server:1", "kind": "read", "status": "completed", "title": "README"})
	h.event("tool_call_start", func(e map[string]any) bool { return e["callId"] == "server:1" })
	h.agent.endTurn(turn, "end_turn")
	h.event("run_finished", nil)
}

func TestAResumedSessionsSubagentsEndedWithTheirTurn(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) { o.ResumeSessionID = "old" })
	h.agent.on("session/load", func(map[string]any) (any, *RPCError) {
		write := func(update map[string]any) {
			h.agent.write(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": "old", "update": update}})
		}
		write(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "spawn-1", "name": "invoke_subagent", "kind": "other",
			"status": "completed", "rawInput": map[string]any{"Role": "Researcher", "Prompt": "Look."}})
		write(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "conv-9:t1", "kind": "read", "status": "completed", "title": "a.go"})
		return map[string]any{}, nil
	})
	h.start()
	calls := spawnCalls(h.snapshot())
	if len(calls) != 1 || calls[0].Subagent == nil || calls[0].Subagent.Status != "finished" || len(calls[0].Subagent.Events) != 2 {
		t.Fatalf("calls = %+v", calls)
	}
}
