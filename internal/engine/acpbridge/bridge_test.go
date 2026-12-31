package acpbridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestStartOpensASessionWithLegatoToolsAndSendsThePrompt(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) {
		o.SystemPrompt = "You are a worker."
		o.Prompt = "Do the task."
		o.Profile.SystemPromptMeta = func(prompt string) map[string]any {
			return map[string]any{"fake": map[string]any{"systemPrompt": map[string]any{"append": prompt}}}
		}
		o.MCPServers = []MCPServer{{Name: "legato", Command: "/bin/legato", Args: []string{"mcp", "serve"}, Env: []EnvVariable{{Name: "LEGATO_TASK_ID", Value: "task-1"}}}}
		o.AdditionalDirectories = []string{"/extra"}
	})
	h.start()

	initialize := h.agent.called("initialize").Params
	if initialize["protocolVersion"] != float64(1) {
		t.Errorf("protocolVersion = %v", initialize["protocolVersion"])
	}
	caps, _ := initialize["clientCapabilities"].(map[string]any)
	if _, ok := caps["elicitation"]; !ok {
		t.Errorf("forms not advertised: %v", caps)
	}
	if _, ok := caps["fs"]; ok {
		t.Errorf("fs must not be advertised: %v", caps)
	}

	opened := h.agent.called("session/new").Params
	if opened["cwd"] != "/work" {
		t.Errorf("cwd = %v", opened["cwd"])
	}
	wantServers := `[{"args":["mcp","serve"],"command":"/bin/legato","env":[{"name":"LEGATO_TASK_ID","value":"task-1"}],"name":"legato"}]`
	if got := mustJSON(t, opened["mcpServers"]); got != wantServers {
		t.Errorf("mcpServers = %s", got)
	}
	if got := mustJSON(t, opened["_meta"]); got != `{"fake":{"systemPrompt":{"append":"You are a worker."}}}` {
		t.Errorf("_meta = %s", got)
	}
	if got := mustJSON(t, opened["additionalDirectories"]); got != `["/extra"]` {
		t.Errorf("additionalDirectories = %s", got)
	}

	prompt := h.agent.called("session/prompt").Params
	if prompt["sessionId"] != "sess-1" || !reflect.DeepEqual(promptTexts(prompt), []string{"Do the task."}) {
		t.Errorf("prompt = %v", prompt)
	}
	h.waitFor("identity", func() bool { return len(h.identities) == 1 && h.identities[0] == "sess-1@/work" })
	h.waitFor("turn end", func() bool { return h.lastActivity() == ActivityIdle })
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.operator) != 0 {
		t.Errorf("the launch prompt is not the operator's turn: %v", h.operator)
	}
	if !reflect.DeepEqual(h.activities, []string{ActivityWorking, ActivityIdle}) {
		t.Errorf("activities = %v", h.activities)
	}
}

func TestAProfileWithoutSystemPromptMetaSendsTheSystemPromptFirst(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) {
		o.SystemPrompt = "Role."
		o.Prompt = "Brief."
	})
	h.start()
	if _, ok := h.agent.called("session/new").Params["_meta"]; ok {
		t.Error("no _meta for a generic profile")
	}
	if got := promptTexts(h.agent.called("session/prompt").Params); !reflect.DeepEqual(got, []string{"Role.", "Brief."}) {
		t.Errorf("prompt = %v", got)
	}
}

func TestReplyChunksBecomeOneAssistantMessage(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("hello")
	id := h.agent.turn()
	h.agent.update(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": text("Thinking.")})
	h.agent.update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": text("Hel")})
	h.agent.update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": text("lo there")})
	h.agent.update(map[string]any{"sessionUpdate": "something_new", "x": 1})
	h.event("assistant_text_delta", func(e map[string]any) bool { return e["delta"] == "lo there" })
	h.agent.endTurn(id, "end_turn")
	h.event("run_finished", func(e map[string]any) bool { return e["reason"] == "stop" })
	h.event("assistant_text_done", func(e map[string]any) bool { return e["text"] == "Hello there" })
	h.event("reasoning_text_done", func(e map[string]any) bool { return e["text"] == "Thinking." })

	snap := h.snapshot()
	got := normalJSON(t, mustJSON(t, snap.Messages))
	want := normalJSON(t, `[{"role":"system","content":""},{"role":"user","content":"hello"},{"role":"assistant","content":[{"type":"reasoning","text":"Thinking."},{"type":"text","text":"Hello there"}]}]`)
	if got != want {
		t.Errorf("messages = %s", got)
	}
	if snap.Status != "idle" {
		t.Errorf("status = %s", snap.Status)
	}
}

func TestToolCallsMapToNativeCards(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("go")
	id := h.agent.turn()
	h.agent.update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c1", "title": "Run tests", "kind": "execute", "status": "pending", "rawInput": map[string]any{"command": "go test ./..."}})
	h.agent.update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "c1", "status": "completed", "content": []any{map[string]any{"type": "content", "content": text("ok")}}})
	old := "a\nb\n"
	h.agent.update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c2", "title": "Edit", "kind": "edit", "status": "in_progress",
		"content": []any{map[string]any{"type": "diff", "path": "/work/x.go", "oldText": old, "newText": "a\nc\n"}}})
	h.agent.update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "c2", "status": "completed",
		"content": []any{map[string]any{"type": "diff", "path": "/work/y.go", "newText": "new\n"}}})
	h.agent.update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c3", "title": "legato.show_card", "kind": "other", "status": "failed", "rawInput": map[string]any{"title": "x"},
		"content": []any{map[string]any{"type": "content", "content": text("boom")}}})
	h.agent.update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c4", "title": "Read x.go", "kind": "read", "status": "completed", "locations": []any{map[string]any{"path": "/work/x.go"}}})
	h.event("tool_call_result", func(e map[string]any) bool { return e["callId"] == "c4" })
	h.agent.endTurn(id, "end_turn")
	h.event("run_finished", nil)

	start := h.event("tool_call_start", func(e map[string]any) bool { return e["callId"] == "c1" })
	if start["name"] != "bash" || mustJSON(t, start["args"]) != `{"command":"go test ./..."}` {
		t.Errorf("c1 start = %v", start)
	}
	calls := map[string]snapshotToolCall{}
	for _, call := range h.snapshot().ToolCalls {
		calls[call.CallID] = call
	}
	if got := mustJSON(t, calls["c1"].Result); got != `{"exit_code":0,"stdout":"ok"}` {
		t.Errorf("c1 result = %s", got)
	}
	// An update's content replaces the earlier content.
	if calls["c2"].Name != "patch" || mustJSON(t, calls["c2"].Args) != `{"changes":[{"diff":"new\n","kind":"add","path":"/work/y.go"}]}` {
		t.Errorf("c2 = %+v", calls["c2"])
	}
	if calls["c3"].Name != "legato.show_card" || mustJSON(t, calls["c3"].Result) != `{"error":"boom"}` {
		t.Errorf("c3 = %+v", calls["c3"])
	}
	if calls["c4"].Name != "read" || calls["c4"].Args["path"] != "/work/x.go" {
		t.Errorf("c4 = %+v", calls["c4"])
	}
}

func TestAnEditIsAUnifiedDiff(t *testing.T) {
	t.Parallel()
	call := acpTool{Kind: "edit", Content: []toolContent{{Type: "diff", Path: "/w/f", OldText: ptr("a\nb\n"), NewText: "a\nc\n"}}}
	name, args, summary := call.native()
	changes := args["changes"].([]map[string]any)
	if name != "patch" || summary != "f" || changes[0]["kind"] != "update" {
		t.Fatalf("native = %s %v %s", name, args, summary)
	}
	if diff := changes[0]["diff"].(string); !strings.HasPrefix(diff, "@@") || !strings.Contains(diff, "-b\n+c") {
		t.Errorf("diff = %q", diff)
	}
}

func ptr(s string) *string { return &s }

func TestPermissionRequestsRoundTrip(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("go")
	id := h.agent.turn()
	options := []any{
		map[string]any{"optionId": "always", "name": "Always allow", "kind": "allow_always"},
		map[string]any{"optionId": "once", "name": "Allow", "kind": "allow_once"},
		map[string]any{"optionId": "no", "name": "Reject", "kind": "reject_once"},
	}
	ask := func(rpc int, call string) {
		h.agent.ask(rpc, "session/request_permission", map[string]any{"sessionId": "sess-1", "options": options,
			"toolCall": map[string]any{"toolCallId": call, "title": "rm", "kind": "execute", "rawInput": map[string]any{"command": "rm -rf build"}}})
	}
	ask(7, "c1")
	raised := h.event("permission_request", func(e map[string]any) bool { return e["requestId"] == "request-7" })
	if raised["tool"] != "bash" || raised["command"] != "rm -rf build" {
		t.Errorf("raised = %v", raised)
	}
	h.waitFor("waiting", func() bool { return h.lastActivity() == ActivityWaiting })
	snap := h.snapshot()
	if len(snap.PendingPermissions) != 1 || snap.Status != "waiting_for_permission" || snap.PendingPermissions[0].Options[0].ID != "once" {
		t.Fatalf("snapshot = %+v", snap.PendingPermissions)
	}

	if resp := h.post("/permissions/request-7", map[string]any{"decision": "allow"}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("allow: %d", resp.StatusCode)
	}
	if got := string(h.agent.answer().Result); got != `{"outcome":{"optionId":"once","outcome":"selected"}}` {
		t.Errorf("allow answer = %s", got)
	}
	h.waitFor("working again", func() bool { return h.lastActivity() == ActivityWorking })

	ask(8, "c2")
	h.event("permission_request", func(e map[string]any) bool { return e["requestId"] == "request-8" })
	h.post("/permissions/request-8", map[string]any{"decision": "deny"})
	if got := string(h.agent.answer().Result); got != `{"outcome":{"optionId":"no","outcome":"selected"}}` {
		t.Errorf("deny answer = %s", got)
	}

	ask(9, "c3")
	h.event("permission_request", func(e map[string]any) bool { return e["requestId"] == "request-9" })
	h.post("/permissions/request-9", map[string]any{"decision": "allow", "option": "always"})
	if got := string(h.agent.answer().Result); got != `{"outcome":{"optionId":"always","outcome":"selected"}}` {
		t.Errorf("always answer = %s", got)
	}
	h.agent.endTurn(id, "end_turn")
}

func TestFormsBecomeQuestionsAndTheirAnswersAreTyped(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("go")
	h.agent.turn()
	h.agent.ask(3, "elicitation/create", map[string]any{"sessionId": "sess-1", "mode": "form", "message": "A few things",
		"requestedSchema": map[string]any{"type": "object", "required": []any{"color", "sure"}, "properties": map[string]any{
			"color": map[string]any{"type": "string", "title": "Colour", "enum": []any{"red", "blue"}},
			"sure":  map[string]any{"type": "boolean", "description": "Are you sure?"},
			"count": map[string]any{"type": "integer", "description": "How many?"},
			"tags":  map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []any{"a", "b"}}},
		}}})
	raised := h.event("question_request", nil)
	questions := decodeQuestions(t, raised["questions"])
	var ids []string
	for _, asked := range questions {
		ids = append(ids, asked.ID)
	}
	if !reflect.DeepEqual(ids, []string{"color", "sure", "count", "tags"}) {
		t.Fatalf("questions = %v", ids)
	}
	if !questions[2].AllowOther || !questions[3].MultiSelect || questions[1].Options[0].Label != "Yes" {
		t.Errorf("questions = %+v", questions)
	}
	if snap := h.snapshot(); len(snap.PendingQuestions) != 1 || snap.Status != "waiting_for_input" {
		t.Fatalf("snapshot = %+v", snap.PendingQuestions)
	}

	if resp := h.post("/questions/question-3", map[string]any{"answers": map[string][]string{"color": {"blue"}, "sure": {"Yes"}, "count": {"x"}}}); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a word for a number: %d", resp.StatusCode)
	}
	answers := map[string][]string{"color": {"blue"}, "sure": {"Yes"}, "count": {"3"}, "tags": {"a", "b"}}
	if resp := h.post("/questions/question-3", map[string]any{"answers": answers}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("answer: %d", resp.StatusCode)
	}
	if got := string(h.agent.answer().Result); got != `{"action":"accept","content":{"color":"blue","count":3,"sure":true,"tags":["a","b"]}}` {
		t.Errorf("answer = %s", got)
	}

	h.agent.ask(4, "elicitation/create", map[string]any{"sessionId": "sess-1", "mode": "form", "message": "Name?",
		"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}}}})
	asked := h.event("question_request", func(e map[string]any) bool { return e["requestId"] == "question-4" })
	if q := decodeQuestions(t, asked["questions"])[0]; q.Question != "Name?" {
		t.Errorf("a one-field form asks its message: %+v", q)
	}
	h.post("/questions/question-4", map[string]any{"dismissed": true})
	if got := string(h.agent.answer().Result); got != `{"action":"decline"}` {
		t.Errorf("dismiss = %s", got)
	}

	h.agent.ask(5, "elicitation/create", map[string]any{"sessionId": "sess-1", "mode": "url", "url": "https://example.com"})
	if got := string(h.agent.answer().Result); got != `{"action":"decline"}` {
		t.Errorf("url mode = %s", got)
	}
}

func TestInterruptCancelsTheTurnAndItsOpenRequests(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("go")
	id := h.agent.turn()
	h.agent.ask(11, "session/request_permission", map[string]any{"sessionId": "sess-1",
		"options":  []any{map[string]any{"optionId": "y", "kind": "allow_once"}},
		"toolCall": map[string]any{"toolCallId": "c1", "kind": "execute", "title": "ls"}})
	h.event("permission_request", nil)

	if resp := h.post("/interrupt", map[string]any{}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("interrupt: %d", resp.StatusCode)
	}
	if got := string(h.agent.answer().Result); got != `{"outcome":{"outcome":"cancelled"}}` {
		t.Errorf("open request answered %s", got)
	}
	h.agent.called("session/cancel")
	h.event("permission_timeout", nil)
	h.agent.endTurn(id, "cancelled")
	h.event("run_finished", func(e map[string]any) bool { return e["reason"] == "interrupted" })
	h.waitFor("turn ended", func() bool {
		return len(h.ended) == 1 && h.ended[0] == "interrupted" && h.lastActivity() == ActivityIdle
	})
	if snap := h.snapshot(); len(snap.PendingPermissions) != 0 {
		t.Errorf("pending = %v", snap.PendingPermissions)
	}
}

func TestAMessageDuringATurnSteersOrWaits(t *testing.T) {
	t.Parallel()
	for _, steer := range []bool{true, false} {
		h := newHarness(t, func(o *Options) { o.Profile.SteerWhileBusy = steer })
		h.agent.holdPrompts()
		h.start()
		h.bridge.Send("first")
		first := h.agent.turn()
		if resp := h.post("/messages", map[string]any{"content": "second"}); resp.StatusCode != http.StatusAccepted {
			t.Fatalf("message: %d", resp.StatusCode)
		}
		h.event("user_message", func(e map[string]any) bool { return e["content"] == "second" })
		if steer {
			second := h.agent.turn()
			if h.agent.count("session/prompt") != 2 {
				t.Errorf("steering sends at once")
			}
			h.agent.endTurn(first, "end_turn")
			time.Sleep(20 * time.Millisecond)
			if snap := h.snapshot(); snap.Status != "running" {
				t.Errorf("the turn runs while the steering prompt does: %s", snap.Status)
			}
			h.agent.endTurn(second, "end_turn")
		} else {
			time.Sleep(30 * time.Millisecond)
			if n := h.agent.count("session/prompt"); n != 1 {
				t.Errorf("a message waits for the turn: %d prompts", n)
			}
			h.agent.endTurn(first, "end_turn")
			second := h.agent.turn()
			if got := promptTexts(h.agent.called("session/prompt").Params); !reflect.DeepEqual(got, []string{"second"}) {
				t.Errorf("held prompt = %v", got)
			}
			h.agent.endTurn(second, "end_turn")
		}
		h.waitFor("idle", func() bool { return h.lastActivity() == ActivityIdle })
		h.waitFor("operator turns", func() bool { return len(h.operator) == 2 })
	}
}

func TestATurnThatFailsIsReported(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.agent.on("session/prompt", func(map[string]any) (any, *RPCError) { return map[string]any{"stopReason": "refusal"}, nil })
	h.start()
	h.bridge.Send("go")
	h.event("run_finished", func(e map[string]any) bool { return e["reason"] == "refusal" })
	h.event("error", func(e map[string]any) bool { return strings.Contains(e["error"].(string), "refused") })
	h.waitFor("failed", func() bool { return len(h.ended) == 1 && h.ended[0] == "failed" })

	h.agent.on("session/prompt", func(map[string]any) (any, *RPCError) { return nil, &RPCError{Code: -32603, Message: "backend down"} })
	h.bridge.Send("again")
	h.event("error", func(e map[string]any) bool { return strings.Contains(e["error"].(string), "backend down") })
	h.waitFor("failed twice", func() bool { return len(h.ended) == 2 })
}

func TestUsageAndModelSettings(t *testing.T) {
	t.Parallel()
	options := []any{
		map[string]any{"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": "flash",
			"options": []any{map[string]any{"value": "flash", "name": "Flash"}, map[string]any{"value": "pro", "name": "Pro"}}},
		map[string]any{"id": "thinking", "name": "Thinking", "category": "thought_level", "type": "select", "currentValue": "low",
			"options": []any{map[string]any{"group": "g", "name": "Levels", "options": []any{map[string]any{"value": "low", "name": "Low"}, map[string]any{"value": "high", "name": "High"}}}}},
	}
	h := newHarness(t, func(o *Options) { o.Model = "pro" })
	h.agent.on("session/new", func(map[string]any) (any, *RPCError) {
		return map[string]any{"sessionId": "sess-1", "configOptions": options,
			"modes": map[string]any{"currentModeId": "default", "availableModes": []any{map[string]any{"id": "default", "name": "Default"}, map[string]any{"id": "plan", "name": "Plan"}}}}, nil
	})
	h.agent.on("session/set_config_option", func(params map[string]any) (any, *RPCError) {
		updated := []any{}
		for _, raw := range options {
			option := map[string]any{}
			for key, value := range raw.(map[string]any) {
				option[key] = value
			}
			if option["id"] == params["configId"] {
				option["currentValue"] = params["value"]
			}
			updated = append(updated, option)
		}
		options = updated
		return map[string]any{"configOptions": updated}, nil
	})
	h.start()
	if params := h.agent.called("session/set_config_option").Params; params["configId"] != "model" || params["value"] != "pro" {
		t.Errorf("model chosen at start: %v", params)
	}
	h.agent.update(map[string]any{"sessionUpdate": "usage_update", "used": 1200, "size": 100000})
	h.event("usage_updated", nil)
	snap := h.snapshot()
	if snap.ContextWindow != 100000 || snap.UsedContextTokens == nil || *snap.UsedContextTokens != 1200 {
		t.Errorf("context = %d %v", snap.ContextWindow, snap.UsedContextTokens)
	}
	if snap.Model.ModelID != "pro" || snap.Mode != "default" {
		t.Errorf("model = %+v mode = %s", snap.Model, snap.Mode)
	}
	if got := snap.Model.Capabilities.Settings[effortSetting].Values; !reflect.DeepEqual(got, []string{"low", "high"}) {
		t.Errorf("effort levels = %v", got)
	}

	resp, err := http.Get(h.server.URL + "/v1/sessions/task-1/models")
	if err != nil {
		t.Fatal(err)
	}
	var models []modelListEntry
	_ = json.NewDecoder(resp.Body).Decode(&models)
	resp.Body.Close()
	if len(models) != 2 || models[0].Ref != "fake/pro" || !models[0].IsDefault || models[0].ContextWindow != 100000 {
		t.Errorf("models = %+v", models)
	}
	if resp := h.post("/model", map[string]any{"settings": map[string]any{effortSetting: "high"}}); resp.StatusCode != http.StatusOK {
		t.Errorf("effort: %d", resp.StatusCode)
	}
	if params := h.agent.called("session/set_config_option").Params; params["configId"] != "thinking" || params["value"] != "high" {
		t.Errorf("effort set: %v", params)
	}
	if resp := h.post("/model", map[string]any{"model": "fake/nope"}); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown model: %d", resp.StatusCode)
	}
	if resp := h.post("/mode", map[string]any{"mode": "plan"}); resp.StatusCode != http.StatusNoContent {
		t.Errorf("mode: %d", resp.StatusCode)
	}
	if params := h.agent.called("session/set_mode").Params; params["modeId"] != "plan" {
		t.Errorf("mode set: %v", params)
	}
	h.event("mode_changed", func(e map[string]any) bool { return e["mode"] == "plan" })
}

func TestAReconnectingViewerSeesOpenRequests(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("go")
	h.agent.turn()
	h.agent.ask(1, "session/request_permission", map[string]any{"sessionId": "sess-1",
		"options":  []any{map[string]any{"optionId": "y", "kind": "allow_once"}},
		"toolCall": map[string]any{"toolCallId": "c1", "kind": "execute", "title": "ls"}})
	h.agent.ask(2, "elicitation/create", map[string]any{"sessionId": "sess-1", "mode": "form", "message": "Which?",
		"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{"pick": map[string]any{"type": "string", "enum": []any{"a"}}}}})
	h.event("question_request", nil)

	// A Legato that restarted reads the snapshot first, then follows events.
	snap := h.snapshot()
	if len(snap.PendingPermissions) != 1 || len(snap.PendingQuestions) != 1 {
		t.Fatalf("snapshot = %+v %+v", snap.PendingPermissions, snap.PendingQuestions)
	}
	// It follows from the last event it read before it went away.
	h.mu.Lock()
	cursor := h.events[0]["eventId"].(string)
	h.mu.Unlock()
	resp, err := http.Get(h.server.URL + "/v1/sessions/task-1/events?since=" + cursor)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	seen := map[string]bool{}
	deadline := time.Now().Add(3 * time.Second)
	for !(seen["permission_request"] && seen["question_request"]) && time.Now().Before(deadline) {
		line, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		if data, ok := strings.CutPrefix(strings.TrimSpace(line), "data: "); ok {
			var event map[string]any
			if json.Unmarshal([]byte(data), &event) == nil {
				seen[event["type"].(string)] = true
			}
		}
	}
	if !seen["permission_request"] || !seen["question_request"] {
		t.Errorf("replayed: %v", seen)
	}
	// Answering after the reconnect reaches the agent.
	h.post("/questions/question-2", map[string]any{"answers": map[string][]string{"pick": {"a"}}})
	if got := string(h.agent.answer().Result); got != `{"action":"accept","content":{"pick":"a"}}` {
		t.Errorf("answer = %s", got)
	}
}

func TestAnAgentThatIsNotSignedInSaysHowToSignIn(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.agent.on("session/new", func(map[string]any) (any, *RPCError) {
		return nil, &RPCError{Code: CodeAuthRequired, Message: "Authentication required"}
	})
	err := h.bridge.Start(context.Background())
	var signIn *SignInError
	if !errors.As(err, &signIn) || !strings.Contains(err.Error(), "fake login") {
		t.Fatalf("err = %v", err)
	}
	h.event("error", func(e map[string]any) bool { return strings.Contains(e["error"].(string), "fake login") })
}

func TestResumeLoadsTheSessionAndReplaysItsHistory(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) {
		o.ResumeSessionID = "old"
		o.Prompt = "Brief."
	})
	h.agent.on("session/load", func(params map[string]any) (any, *RPCError) {
		if params["sessionId"] != "old" {
			return nil, &RPCError{Code: CodeNotFound, Message: "no"}
		}
		write := func(update map[string]any) {
			h.agent.write(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": "old", "update": update}})
		}
		write(map[string]any{"sessionUpdate": "user_message_chunk", "content": text("Earlier ")})
		write(map[string]any{"sessionUpdate": "user_message_chunk", "content": text("question")})
		write(map[string]any{"sessionUpdate": "agent_message_chunk", "content": text("Earlier answer")})
		return map[string]any{}, nil
	})
	h.start()
	if !h.bridge.Resumed() || h.agent.count("session/new") != 0 || h.agent.count("session/prompt") != 0 {
		t.Fatalf("resumed=%v calls=%v", h.bridge.Resumed(), h.agent.methods())
	}
	got := normalJSON(t, mustJSON(t, h.snapshot().Messages))
	want := normalJSON(t, `[{"role":"system","content":""},{"role":"user","content":"Earlier question"},{"role":"assistant","content":[{"type":"text","text":"Earlier answer"}]}]`)
	if got != want {
		t.Errorf("messages = %s", got)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.operator) != 0 {
		t.Errorf("a replayed message is no operator turn: %v", h.operator)
	}
	if h.identities[0] != "old@/work" {
		t.Errorf("identity = %v", h.identities)
	}
}

func TestResumeOfAGoneSessionStartsANewOne(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) { o.ResumeSessionID = "gone" })
	h.agent.on("session/load", func(map[string]any) (any, *RPCError) {
		return nil, &RPCError{Code: CodeNotFound, Message: "Session not found"}
	})
	h.start()
	if h.bridge.Resumed() || h.bridge.SessionID() != "sess-1" {
		t.Fatalf("resumed=%v id=%s", h.bridge.Resumed(), h.bridge.SessionID())
	}
	h.event("error", func(e map[string]any) bool { return strings.Contains(e["error"].(string), "new session") })
}

func TestTheNewSessionOfAGoneResumeGetsTheHostsSystemPrompt(t *testing.T) {
	t.Parallel()
	asked := 0
	h := newHarness(t, func(o *Options) {
		o.ResumeSessionID = "gone"
		o.Profile.SystemPromptMeta = func(prompt string) map[string]any {
			return map[string]any{"fake": map[string]any{"systemPrompt": map[string]any{"append": prompt}}}
		}
		o.NewSessionPrompt = func(context.Context) (string, error) {
			asked++
			return "You are the engram mneme.", nil
		}
	})
	h.agent.on("session/load", func(map[string]any) (any, *RPCError) {
		return nil, &RPCError{Code: CodeNotFound, Message: "Session not found"}
	})
	h.start()
	opened := h.agent.called("session/new").Params
	if got := mustJSON(t, opened["_meta"]); got != `{"fake":{"systemPrompt":{"append":"You are the engram mneme."}}}` {
		t.Errorf("_meta = %s", got)
	}
	if asked != 1 {
		t.Errorf("asked %d times", asked)
	}
}

func TestAResumeThatLoadsNeverAsksForANewSessionPrompt(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) {
		o.ResumeSessionID = "sess-old"
		o.NewSessionPrompt = func(context.Context) (string, error) {
			t.Error("a loaded session asked for a new session's prompt")
			return "", nil
		}
	})
	h.agent.on("session/load", func(map[string]any) (any, *RPCError) { return map[string]any{}, nil })
	h.start()
	if !h.bridge.Resumed() {
		t.Fatal("the session was not resumed")
	}
}

func TestANewSessionPromptThatFailsIsShownAndTheSessionOpens(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) {
		o.ResumeSessionID = "gone"
		o.NewSessionPrompt = func(context.Context) (string, error) { return "", errors.New("disk is full") }
	})
	h.agent.on("session/load", func(map[string]any) (any, *RPCError) {
		return nil, &RPCError{Code: CodeNotFound, Message: "Session not found"}
	})
	h.start()
	if h.bridge.SessionID() != "sess-1" {
		t.Fatalf("id=%s", h.bridge.SessionID())
	}
	h.event("error", func(e map[string]any) bool { return strings.Contains(e["error"].(string), "disk is full") })
}

func TestShutdownClosesTheSessionAndTheAgentsInput(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("go")
	h.agent.turn()
	done := make(chan struct{})
	go func() {
		h.bridge.Shutdown(context.Background())
		close(done)
	}()
	h.agent.called("session/cancel")
	h.agent.called("session/close")
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not finish")
	}
	if _, err := h.agent.stdinW.Write([]byte("x")); err == nil {
		t.Error("the agent's input is still open")
	}
}

func TestMalformedAndOverlongLinesAreSkipped(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.start()
	_, _ = h.agent.stdoutW.Write([]byte("not json\n"))
	big := make([]byte, lineLimit+10)
	for i := range big {
		big[i] = 'x'
	}
	_, _ = h.agent.stdoutW.Write(append(big, '\n'))
	h.agent.update(map[string]any{"sessionUpdate": "usage_update", "used": 1, "size": 2})
	h.event("usage_updated", nil)
}

func TestTheAgentExitingIsShown(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.start()
	h.agent.exit()
	select {
	case <-h.bridge.Ended():
	case <-time.After(3 * time.Second):
		t.Fatal("not ended")
	}
	h.event("error", func(e map[string]any) bool { return e["error"] == "Fake exited." })
	if resp := h.post("/messages", map[string]any{"content": "hi"}); resp.StatusCode != http.StatusConflict {
		t.Errorf("message to an exited agent: %d", resp.StatusCode)
	}
}

func TestAPlanIsShownOncePerChange(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.start()
	entries := []any{map[string]any{"content": "Read", "status": "completed"}, map[string]any{"content": "Write", "status": "pending"}}
	h.agent.update(map[string]any{"sessionUpdate": "plan", "entries": entries})
	h.agent.update(map[string]any{"sessionUpdate": "plan", "entries": entries})
	h.agent.update(map[string]any{"sessionUpdate": "usage_update", "used": 1, "size": 2})
	h.event("usage_updated", nil)
	calls := h.snapshot().ToolCalls
	if len(calls) != 1 || calls[0].Name != "plan" || calls[0].Display.Summary != "Plan: 1 of 2 done" || calls[0].Result["output"] != "- [x] Read\n- [ ] Write" {
		t.Errorf("calls = %+v", calls)
	}
}

func TestUnknownRequestsAreRefused(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.start()
	h.agent.ask(5, "fs/read_text_file", map[string]any{"path": "/etc/passwd"})
	if answered := h.agent.answer(); answered.Error == nil || answered.Error.Code != codeMethodNotFound {
		t.Errorf("answer = %+v", answered)
	}
}

func TestLockfileRoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := WriteLockfile(dir, "t/1", Lockfile{PID: 1, URL: "http://127.0.0.1:1/x"}); err != nil {
		t.Fatal(err)
	}
	got, err := ReadLockfile(dir, "t/1")
	if err != nil || got.URL != "http://127.0.0.1:1/x" {
		t.Fatalf("read = %+v %v", got, err)
	}
	RemoveLockfile(dir, "t/1", "http://other")
	if _, err := ReadLockfile(dir, "t/1"); err != nil {
		t.Error("another bridge's endpoint must not remove it")
	}
	RemoveLockfile(dir, "t/1", "http://127.0.0.1:1/x")
	if _, err := ReadLockfile(dir, "t/1"); err == nil {
		t.Error("not removed")
	}
}

func TestCompactSendsTheAgentsOwnCommandBetweenTurns(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) { o.Profile.CompactCommand = "/compact" })
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("work")
	first := h.agent.turn()
	if resp := h.post("/compact", map[string]any{}); resp.StatusCode != http.StatusConflict {
		t.Errorf("compact during a turn: %d", resp.StatusCode)
	}
	h.agent.endTurn(first, "end_turn")
	h.event("run_finished", nil)
	if resp := h.post("/compact", map[string]any{}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("compact: %d", resp.StatusCode)
	}
	compact := h.agent.turn()
	if got := promptTexts(h.agent.called("session/prompt").Params); !reflect.DeepEqual(got, []string{"/compact"}) {
		t.Errorf("prompt = %v", got)
	}
	h.event("compaction_started", func(e map[string]any) bool { return e["reason"] == "manual" })
	h.agent.endTurn(compact, "end_turn")
	h.event("compaction_finished", nil)

	plain := newHarness(t, nil)
	plain.start()
	if resp := plain.post("/compact", map[string]any{}); resp.StatusCode != http.StatusNotImplemented {
		t.Errorf("a profile without a command: %d", resp.StatusCode)
	}
}

func TestOpeningOrResumingAnnouncesModelsAndModesToAnEarlyViewer(t *testing.T) {
	t.Parallel()
	options := []any{
		map[string]any{"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": "flash",
			"options": []any{map[string]any{"value": "flash", "name": "Flash"}, map[string]any{"value": "pro", "name": "Pro"}}},
		map[string]any{"id": "thinking", "name": "Thinking", "category": "thought_level", "type": "select", "currentValue": "high",
			"options": []any{map[string]any{"value": "low", "name": "Low"}, map[string]any{"value": "high", "name": "High"}}},
	}
	modes := map[string]any{
		"currentModeId":  "default",
		"availableModes": []any{map[string]any{"id": "default", "name": "Default"}, map[string]any{"id": "plan", "name": "Plan"}},
	}

	t.Run("session/new", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, nil)
		releaseOpen := make(chan struct{})
		opening := make(chan struct{})
		h.agent.on("session/new", func(map[string]any) (any, *RPCError) {
			close(opening)
			<-releaseOpen
			return map[string]any{"sessionId": "sess-1", "configOptions": options, "modes": modes}, nil
		})

		// A viewer subscribes and fetches the catalog before session/new answers.
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.server.URL+"/v1/sessions/task-1/events", nil)
		if err != nil {
			t.Fatal(err)
		}
		sseResp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { sseResp.Body.Close() })

		started := make(chan error, 1)
		go func() {
			startCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			started <- h.bridge.Start(startCtx)
		}()
		<-opening

		// Before session/new finishes, models, modes, and snapshot model/mode are empty.
		var earlyModels []modelListEntry
		getJSON(t, h.server.URL+"/v1/sessions/task-1/models", &earlyModels)
		var earlyModes []modeListEntry
		getJSON(t, h.server.URL+"/v1/sessions/task-1/modes", &earlyModes)
		earlySnap := h.snapshot()
		if len(earlyModels) != 0 || len(earlyModes) != 0 || earlySnap.Model.ModelID != "" || earlySnap.Mode != "" {
			t.Fatalf("before open: models=%+v modes=%+v snap.model=%q snap.mode=%q", earlyModels, earlyModes, earlySnap.Model.ModelID, earlySnap.Mode)
		}

		// Once session/new finishes, the bridge wakes the early viewer over SSE.
		close(releaseOpen)
		if err := <-started; err != nil {
			t.Fatalf("start: %v", err)
		}

		seen := readSSEUntil(t, sseResp.Body, map[string]bool{
			"mode_changed":           true,
			"model_changed":          true,
			"model_settings_changed": true,
		})
		if seen["mode_changed"]["mode"] != "default" {
			t.Errorf("mode_changed = %v", seen["mode_changed"])
		}
		if seen["model_changed"]["to"] != "fake/flash" {
			t.Errorf("model_changed = %v", seen["model_changed"])
		}

		var gotModels []modelListEntry
		getJSON(t, h.server.URL+"/v1/sessions/task-1/models", &gotModels)
		var gotModes []modeListEntry
		getJSON(t, h.server.URL+"/v1/sessions/task-1/modes", &gotModes)
		if len(gotModels) != 2 || len(gotModes) != 2 {
			t.Fatalf("after open: models=%+v modes=%+v", gotModels, gotModes)
		}
	})

	t.Run("session/load", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, func(o *Options) { o.ResumeSessionID = "old" })
		h.agent.on("session/load", func(map[string]any) (any, *RPCError) {
			return map[string]any{"configOptions": options, "modes": modes}, nil
		})
		h.start()

		h.event("mode_changed", func(e map[string]any) bool { return e["mode"] == "default" })
		h.event("model_changed", func(e map[string]any) bool { return e["to"] == "fake/flash" })
		h.event("model_settings_changed", nil)
	})
}

func getJSON(t *testing.T, url string, dst any) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d", url, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		t.Fatal(err)
	}
}

func TestMCPToolCallsNamedByNameAndSingleUnderscoresMapToLegatoTools(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) {
		o.MCPServers = []MCPServer{
			{Name: "legato", Command: "/bin/legato", Args: []string{"mcp", "serve"}},
			{Name: "my_server", Command: "/bin/custom"},
		}
	})
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("show card")
	id := h.agent.turn()

	// agy acp sends top-level "name": "mcp_legato_show_card" while "title" is the human toolSummary.
	h.agent.update(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "c-card",
		"name":          "mcp_legato_show_card",
		"kind":          "other",
		"title":         "Show comparison card",
		"status":        "in_progress",
		"rawInput":      map[string]any{"title": "Badge comparison", "html": "<b>hi</b>", "fallback_text": "hi"},
	})
	h.agent.update(map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    "c-card",
		"name":          "mcp_legato_show_card",
		"status":        "completed",
		"content":       []any{map[string]any{"type": "content", "content": text("Shown as a card [legato-ui:ui-0123456789:1].")}},
	})

	h.agent.update(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "c-speak",
		"name":          "mcp_legato_speak",
		"kind":          "other",
		"title":         "Speak reply",
		"status":        "completed",
		"rawInput":      map[string]any{"text": "All done."},
	})

	h.agent.update(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "c-burnlite",
		"name":          "mcp_legato_burnlite__get_task",
		"kind":          "other",
		"title":         "Get task",
		"status":        "completed",
		"rawInput":      map[string]any{"taskId": "LEG-959"},
	})

	h.agent.update(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "c-custom",
		"name":          "mcp_my_server_do_thing",
		"kind":          "other",
		"title":         "Do thing",
		"status":        "completed",
		"rawInput":      map[string]any{"arg": "x"},
	})

	h.event("tool_call_result", func(e map[string]any) bool { return e["callId"] == "c-custom" })
	h.agent.endTurn(id, "end_turn")
	h.event("run_finished", nil)

	startCard := h.event("tool_call_start", func(e map[string]any) bool { return e["callId"] == "c-card" })
	if startCard["name"] != "legato.show_card" {
		t.Fatalf("card start name = %v, want legato.show_card", startCard["name"])
	}

	calls := map[string]snapshotToolCall{}
	for _, call := range h.snapshot().ToolCalls {
		calls[call.CallID] = call
	}
	if calls["c-card"].Name != "legato.show_card" || calls["c-card"].Args["title"] != "Badge comparison" {
		t.Errorf("c-card = %+v", calls["c-card"])
	}
	if out, _ := calls["c-card"].Result["output"].(string); !strings.Contains(out, "[legato-ui:ui-0123456789:1]") {
		t.Errorf("c-card result = %+v", calls["c-card"].Result)
	}
	if calls["c-speak"].Name != "speak" {
		t.Errorf("c-speak name = %q, want speak", calls["c-speak"].Name)
	}
	if calls["c-burnlite"].Name != "legato.burnlite__get_task" {
		t.Errorf("c-burnlite name = %q, want legato.burnlite__get_task", calls["c-burnlite"].Name)
	}
	if calls["c-custom"].Name != "my_server.do_thing" {
		t.Errorf("c-custom name = %q, want my_server.do_thing", calls["c-custom"].Name)
	}
}

func TestBackgroundExecuteCallsBecomeBackgroundShells(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("watch ci")
	id := h.agent.turn()

	// Path 1: IsDaemon: true promotes immediately to a running background shell.
	h.agent.update(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "c-bg1",
		"name":          "run_command",
		"kind":          "execute",
		"title":         "npm run dev",
		"status":        "in_progress",
		"rawInput":      map[string]any{"CommandLine": "npm run dev", "IsDaemon": true, "toolSummary": "Dev server"},
	})
	h.event("tool_call_result", func(e map[string]any) bool { return e["callId"] == "c-bg1" })
	h.event("background_shell", func(e map[string]any) bool {
		shell, _ := e["shell"].(map[string]any)
		return shell["shellId"] == "c-bg1" && shell["status"] == "running" && shell["description"] == "Dev server"
	})

	// Path 2: ordinary execute call starts foreground, then agent replies while it is still open.
	h.agent.update(map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "c-bg2",
		"name":          "run_command",
		"kind":          "execute",
		"title":         "gh pr checks 660 --watch",
		"status":        "in_progress",
		"rawInput":      map[string]any{"CommandLine": "gh pr checks 660 --watch", "WaitMsBeforeAsync": 500, "toolSummary": "Watch PR CI"},
	})
	h.event("tool_call_start", func(e map[string]any) bool { return e["callId"] == "c-bg2" })
	if snap := h.snapshot(); len(snap.BackgroundShells) != 1 {
		t.Fatalf("foreground execute promoted too early: %+v", snap.BackgroundShells)
	}

	// Agent speaks while c-bg2 is still in_progress -> c-bg2 is now running in background.
	h.agent.update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": text("Watching CI in the background.")})
	h.event("tool_call_result", func(e map[string]any) bool { return e["callId"] == "c-bg2" })
	h.event("background_shell", func(e map[string]any) bool {
		shell, _ := e["shell"].(map[string]any)
		return shell["shellId"] == "c-bg2" && shell["status"] == "running" && shell["command"] == "gh pr checks 660 --watch"
	})

	// Later, c-bg1 exits cleanly and c-bg2 fails with exit code 1.
	h.agent.update(map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    "c-bg1",
		"status":        "completed",
		"rawOutput":     map[string]any{"exit_code": 0, "stdout": "stopped cleanly\n"},
		"content":       []any{map[string]any{"type": "content", "content": text("stopped cleanly\n")}},
	})
	h.agent.update(map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    "c-bg2",
		"status":        "failed",
		"rawOutput":     map[string]any{"exit_code": 1},
		"content":       []any{map[string]any{"type": "content", "content": text("check failed\n")}},
	})
	h.event("background_shell_output", func(e map[string]any) bool { return e["shellId"] == "c-bg2" && e["chunk"] == "check failed\n" })
	h.event("background_shell", func(e map[string]any) bool {
		shell, _ := e["shell"].(map[string]any)
		return shell["shellId"] == "c-bg2" && shell["status"] == "exited"
	})

	h.agent.endTurn(id, "end_turn")
	h.event("run_finished", nil)

	snap := h.snapshot()
	if len(snap.BackgroundShells) != 2 {
		t.Fatalf("backgroundShells = %+v", snap.BackgroundShells)
	}
	if snap.BackgroundShells[0].ShellID != "c-bg1" || snap.BackgroundShells[0].Status != "exited" || snap.BackgroundShells[0].ExitCode == nil || *snap.BackgroundShells[0].ExitCode != 0 || snap.BackgroundShells[0].Output.Text != "stopped cleanly\n" {
		t.Errorf("shell[0] = %+v", snap.BackgroundShells[0])
	}
	if snap.BackgroundShells[1].ShellID != "c-bg2" || snap.BackgroundShells[1].Status != "exited" || snap.BackgroundShells[1].ExitCode == nil || *snap.BackgroundShells[1].ExitCode != 1 || snap.BackgroundShells[1].Output.Text != "check failed\n" {
		t.Errorf("shell[1] = %+v", snap.BackgroundShells[1])
	}
}

func TestStartFailsClosedWithoutPromptWhenLaunchModelIsUnavailable(t *testing.T) {
	t.Parallel()
	options := []any{
		map[string]any{"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": "flash",
			"options": []any{map[string]any{"value": "flash", "name": "Flash"}, map[string]any{"value": "pro", "name": "Pro"}}},
	}
	prompted := false
	h := newHarness(t, func(o *Options) {
		o.Model = "missing-model"
		o.Prompt = "Do not send to fallback"
	})
	h.agent.on("session/new", func(map[string]any) (any, *RPCError) {
		return map[string]any{"sessionId": "sess-1", "configOptions": options}, nil
	})
	h.agent.on("session/prompt", func(map[string]any) (any, *RPCError) {
		prompted = true
		return map[string]any{"stopReason": "end_turn"}, nil
	})
	err := h.bridge.Start(context.Background())
	if err == nil {
		t.Fatal("Start() succeeded with unavailable launch model, want error")
	}
	if !strings.Contains(err.Error(), "missing-model") {
		t.Errorf("Start() error = %q, want model name", err.Error())
	}
	if prompted {
		t.Fatal("session/prompt ran despite unavailable launch model")
	}
	errEvent := h.event("error", nil)
	if text, _ := errEvent["error"].(string); !strings.Contains(text, "missing-model") {
		t.Errorf("error event = %v, want missing-model", errEvent)
	}
}

func TestStartStripsProviderPrefixForLaunchModel(t *testing.T) {
	t.Parallel()
	options := []any{
		map[string]any{"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": "flash",
			"options": []any{map[string]any{"value": "flash", "name": "Flash"}, map[string]any{"value": "pro", "name": "Pro"}}},
	}
	var callOrder []string
	h := newHarness(t, func(o *Options) {
		o.Profile.ModelProvider = "google"
		o.Model = "google/pro"
		o.Prompt = "Run first turn on pro"
	})
	h.agent.on("session/new", func(map[string]any) (any, *RPCError) {
		return map[string]any{"sessionId": "sess-1", "configOptions": options}, nil
	})
	h.agent.on("session/set_config_option", func(params map[string]any) (any, *RPCError) {
		callOrder = append(callOrder, "set_config_option:"+params["value"].(string))
		updated := []any{
			map[string]any{"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": params["value"],
				"options": []any{map[string]any{"value": "flash", "name": "Flash"}, map[string]any{"value": "pro", "name": "Pro"}}},
		}
		return map[string]any{"configOptions": updated}, nil
	})
	h.agent.on("session/prompt", func(map[string]any) (any, *RPCError) {
		callOrder = append(callOrder, "prompt")
		return map[string]any{"stopReason": "end_turn"}, nil
	})
	h.start()
	h.waitFor("turn end", func() bool { return h.lastActivity() == ActivityIdle })
	if !reflect.DeepEqual(callOrder, []string{"set_config_option:pro", "prompt"}) {
		t.Fatalf("call order = %v, want [set_config_option:pro prompt]", callOrder)
	}
}

func readSSEUntil(t *testing.T, body io.Reader, want map[string]bool) map[string]map[string]any {
	t.Helper()
	found := map[string]map[string]any{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		reader := bufio.NewReader(body)
		for len(found) < len(want) {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			data, ok := strings.CutPrefix(strings.TrimSpace(line), "data: ")
			if !ok {
				continue
			}
			var event map[string]any
			if json.Unmarshal([]byte(data), &event) != nil {
				continue
			}
			kind, _ := event["type"].(string)
			if want[kind] {
				found[kind] = event
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for SSE events; got %v, want %v", found, want)
	}
	return found
}
