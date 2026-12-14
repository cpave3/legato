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
// and requests as the fake agent's, each permission answered in Legato as the
// capture answered it, a form declined, an interrupt sent where the capture
// cancelled, and what agy sent after the turn. inspect, when given, is called
// while a question waits (with its ID) and before the turn's answer ("end").
func replayCapture(t *testing.T, h *harness, path string, inspect func(at string)) {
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
	ended := false
	for index := 1; index < len(lines); index++ {
		var msg capturedMessage
		if err := json.Unmarshal(lines[index].Msg, &msg); err != nil {
			t.Fatal(err)
		}
		if lines[index].Dir == "in" {
			if msg.Method == "session/cancel" {
				h.post("/interrupt", map[string]any{})
				h.agent.called("session/cancel")
			}
			continue
		}
		id := strings.Trim(string(msg.ID), `"`)
		// How the capture answered a request: the client's next message with
		// its ID.
		answer := func() map[string]any {
			for _, later := range lines[index+1:] {
				var answered struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
					Result map[string]any  `json:"result"`
				}
				if err := json.Unmarshal(later.Msg, &answered); err != nil {
					t.Fatal(err)
				}
				if later.Dir == "in" && answered.Method == "" && strings.Trim(string(answered.ID), `"`) == id {
					return answered.Result
				}
			}
			t.Fatalf("the capture never answered request %s", id)
			return nil
		}
		switch {
		case msg.Method == "session/update":
			h.agent.update(msg.Params["update"].(map[string]any))
		case msg.Method == "session/request_permission":
			msg.Params["sessionId"] = "sess-1"
			h.agent.write(map[string]any{"id": msg.ID, "method": msg.Method, "params": msg.Params})
			option := answer()["outcome"].(map[string]any)["optionId"]
			h.event("permission_request", func(e map[string]any) bool { return e["requestId"] == "request-"+id })
			h.post("/permissions/request-"+id, map[string]any{"decision": option})
			h.agent.answer()
		case msg.Method == "elicitation/create":
			msg.Params["sessionId"] = "sess-1"
			h.agent.write(map[string]any{"id": msg.ID, "method": msg.Method, "params": msg.Params})
			if answer()["action"] != "decline" {
				t.Fatal("the replay answers a form only by declining it")
			}
			h.event("question_request", func(e map[string]any) bool { return e["requestId"] == "question-"+id })
			if inspect != nil {
				inspect("question-" + id)
			}
			h.post("/questions/question-"+id, map[string]any{"dismissed": true})
			h.agent.answer()
		case msg.Result != nil && !ended:
			if inspect != nil {
				inspect("end")
			}
			h.agent.endTurn(turn, msg.Result["stopReason"].(string))
			ended = true
		}
	}
	if !ended {
		t.Fatal("the capture has no answer to its prompt")
	}
	// What agy sent after the turn is in once the turn's end is.
	h.event("run_finished", nil)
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

// newest is the last list of running subagents the host was told, nil
// before the first. The caller holds h.mu.
func newest(lists *[][]Subagent) []Subagent {
	if len(*lists) == 0 {
		return nil
	}
	return (*lists)[len(*lists)-1]
}

// listedNone says the host was told of subagents, and then that none run.
// The caller holds h.mu.
func listedNone(lists *[][]Subagent) bool {
	return len(*lists) > 0 && len(newest(lists)) == 0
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
	replayCapture(t, h, "testdata/agy-subagents-allowed.ndjson", func(string) {
		h.waitFor("both subagents listed", func() bool {
			return len(newest(lists)) == 2
		})
		h.mu.Lock()
		running := newest(lists)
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
	h.waitFor("no subagent listed", func() bool { return listedNone(lists) })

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
		last := newest(lists)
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

// Two subagents whose first calls come in the same millisecond, the second's
// first: each is the one whose prompt names the command.
func TestParallelAntigravitySubagentsAreToldApartByWhatTheyWereAsked(t *testing.T) {
	t.Parallel()
	h, _ := subagentsHarness(t)
	replayCapture(t, h, "testdata/agy-subagents-parallel.ndjson", nil)
	owner := func(callID string) string {
		event := h.event("subagent_event", func(e map[string]any) bool {
			return e["event"].(map[string]any)["callId"] == callID
		})
		return event["subagentId"].(string)
	}
	if got := owner("dcf87fb3-587b-44e4-9018-cbd84f655a2b:toolu_vrtx_011bsQqJreuLH9WLSqTw8v2h"); got != "toolu_vrtx_0136mPriPFjBpk1Kt99KU5HK" {
		t.Errorf("ls -la is %s's", got)
	}
	if got := owner("add064a9-9dee-4300-a12d-fd9fe6700a09:toolu_vrtx_0188y2o4kh4urpm4jSythurq"); got != "toolu_vrtx_01KEvQjCgLHshRXWSDHP6tFK" {
		t.Errorf("wc -c is %s's", got)
	}
}

func TestTheSameSubagentsWhenTheirFirstCallsComeTheOtherWay(t *testing.T) {
	t.Parallel()
	h, _ := subagentsHarness(t)
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("go")
	turn := h.agent.turn()
	spawn := func(id, role, prompt string) {
		h.agent.update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": id, "name": "invoke_subagent", "kind": "other",
			"status": "completed", "rawInput": map[string]any{"Role": role, "TypeName": "self", "Prompt": prompt}})
	}
	spawn("lister", "Directory Lister", "Run `ls -la` in the current working directory and report the file count.")
	spawn("counter", "Byte Counter", "Run `wc -c a.txt b.txt` and report the byte counts.")
	call := func(id, command string) {
		h.agent.update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": id, "name": "run_command", "kind": "execute",
			"status": "pending", "rawInput": map[string]any{"CommandLine": command}})
	}
	call("conv-b:1", "wc -c a.txt b.txt")
	call("conv-a:1", `ls -la; echo "count: $(ls -A | wc -l)"`)
	for callID, want := range map[string]string{"conv-b:1": "counter", "conv-a:1": "lister"} {
		event := h.event("subagent_event", func(e map[string]any) bool { return e["event"].(map[string]any)["callId"] == callID })
		if event["subagentId"] != want {
			t.Errorf("%s is %v's, want %s's", callID, event["subagentId"], want)
		}
	}
	h.agent.endTurn(turn, "end_turn")
}

// A subagent's question is asked as the agent's are, and shows it waiting.
func TestAnAntigravitySubagentsQuestionIsItsOwn(t *testing.T) {
	t.Parallel()
	h, lists := subagentsHarness(t)
	asker := "toolu_vrtx_01SXgm7uX6fsiEijReyjtm95"
	replayCapture(t, h, "testdata/agy-subagents-question.ndjson", func(at string) {
		if at != "question-1" {
			return
		}
		h.waitFor("the subagent waits on its question", func() bool {
			last := newest(lists)
			return len(last) == 1 && last[0].ID == asker && last[0].State == ActivityWaiting
		})
	})
	h.event("subagent_event", func(e map[string]any) bool {
		inner := e["event"].(map[string]any)
		return e["subagentId"] == asker && inner["type"] == "tool_call_start" && inner["name"] == "patch"
	})
	h.event("subagent_finished", func(e map[string]any) bool { return e["subagentId"] == asker && e["reason"] == "stop" })
}

// An interrupt ends the turn and the subagent with it; the failure of its
// call that agy sends again afterwards changes nothing.
func TestAnInterruptedAntigravitySubagent(t *testing.T) {
	t.Parallel()
	h, lists := subagentsHarness(t)
	replayCapture(t, h, "testdata/agy-subagents-cancel.ndjson", nil)
	sleeper := "toolu_vrtx_01YPPt7ey7CYMbgnRyx7Lwp6"
	h.event("subagent_finished", func(e map[string]any) bool { return e["subagentId"] == sleeper && e["reason"] == "interrupted" })
	got := spawnCalls(h.snapshot())[0].Subagent
	if got.Status != "interrupted" || len(got.Events) != 2 || got.Events[1]["type"] != "tool_call_error" {
		t.Errorf("subagent = %+v", got)
	}
	// The host is told after the panel: wait for it.
	h.waitFor("no subagent listed", func() bool { return listedNone(lists) })
}
