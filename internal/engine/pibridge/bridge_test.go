package pibridge_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/pibridge"
)

func TestBridgeStartStreamsTurnToolsUsageAndIdentity(t *testing.T) {
	t.Parallel()
	fake := newFakePi(t)

	var (
		mu         sync.Mutex
		gotID      string
		gotCWD     string
		activities []string
		usages     []pibridge.UsageReport
	)

	fake.onPrompt = func(cmd map[string]any) {
		msg, _ := cmd["message"].(string)
		fake.mu.Lock()
		fake.isStreaming = true
		fake.mu.Unlock()
		fake.emit(map[string]any{"type": "agent_start"})
		fake.emit(map[string]any{"type": "turn_start"})
		fake.emit(map[string]any{"type": "message_start", "message": map[string]any{"role": "user", "content": msg}})
		fake.emit(map[string]any{"type": "message_end", "message": map[string]any{"role": "user", "content": msg}})
		fake.emit(map[string]any{"type": "message_start", "message": map[string]any{
			"role": "assistant", "content": []any{}, "provider": "citron", "model": "Muse Glimmer 1.5 30B INT4 (Q4_K)",
		}})
		// Thinking and text interleaved with thinking_end after text_start (matches live Citron).
		fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "thinking_start", "contentIndex": 0}})
		fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "thinking_delta", "contentIndex": 0, "delta": "Checking "}})
		fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_start", "contentIndex": 1}})
		fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_delta", "contentIndex": 1, "delta": "Running tools."}})
		fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "thinking_end", "contentIndex": 0, "content": "Checking task"}})
		fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_end", "contentIndex": 1, "content": "Running tools."}})
		fake.emit(map[string]any{"type": "message_end", "message": map[string]any{
			"role":       "assistant",
			"provider":   "citron",
			"model":      "Muse Glimmer 1.5 30B INT4 (Q4_K)",
			"responseId": "resp-1",
			"stopReason": "toolUse",
			"content": []any{
				map[string]any{"type": "thinking", "thinking": "Checking task"},
				map[string]any{"type": "text", "text": "Running tools."},
			},
			"usage": map[string]any{"input": 1000, "output": 50, "cacheRead": 200, "cacheWrite": 0, "totalTokens": 1250},
		}})
		// MCP tool call
		fake.emit(map[string]any{"type": "tool_execution_start", "toolCallId": "tc-1", "toolName": "mcp__legato__task_context", "args": map[string]any{}})
		fake.emit(map[string]any{"type": "tool_execution_end", "toolCallId": "tc-1", "toolName": "mcp__legato__task_context", "isError": false,
			"result": map[string]any{"content": []any{map[string]any{"type": "text", "text": "# Task: TASK-1"}}}})
		// Edit tool call with patch diff
		fake.emit(map[string]any{"type": "tool_execution_start", "toolCallId": "tc-2", "toolName": "edit",
			"args": map[string]any{"path": "hello.txt", "edits": []any{map[string]any{"oldText": "world", "newText": "pi"}}}})
		fake.emit(map[string]any{"type": "tool_execution_end", "toolCallId": "tc-2", "toolName": "edit", "isError": false,
			"result": map[string]any{
				"content": []any{map[string]any{"type": "text", "text": "Successfully replaced 1 block(s)."}},
				"details": map[string]any{"patch": "--- hello.txt\n+++ hello.txt\n@@ -1,1 +1,1 @@\n-hello world\n+hello pi\n"},
			}})
		// Final reply
		fake.emit(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant", "content": []any{}}})
		fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_start", "contentIndex": 0}})
		fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_delta", "contentIndex": 0, "delta": "All done."}})
		fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_end", "contentIndex": 0, "content": "All done."}})
		fake.emit(map[string]any{"type": "message_end", "message": map[string]any{
			"role": "assistant", "provider": "citron", "model": "Muse Glimmer 1.5 30B INT4 (Q4_K)",
			"responseId": "resp-2", "stopReason": "stop",
			"content": []any{map[string]any{"type": "text", "text": "All done."}},
			"usage":   map[string]any{"input": 1400, "output": 20, "cacheRead": 0, "cacheWrite": 0, "totalTokens": 1420},
		}})
		fake.mu.Lock()
		fake.isStreaming = false
		tokens := 1420
		fake.contextTokens = &tokens
		fake.mu.Unlock()
		fake.emit(map[string]any{"type": "agent_end", "messages": []any{}, "willRetry": false})
		fake.emit(map[string]any{"type": "agent_settled", "aborted": false})
	}

	_, srv := startBridge(t, fake, func(opts *pibridge.Options) {
		opts.OnIdentity = func(sessionID, cwd string) error {
			mu.Lock()
			gotID, gotCWD = sessionID, cwd
			mu.Unlock()
			return nil
		}
		opts.OnActivity = func(activity string) {
			mu.Lock()
			activities = append(activities, activity)
			mu.Unlock()
		}
		opts.OnUsage = func(u pibridge.UsageReport) {
			mu.Lock()
			usages = append(usages, u)
			mu.Unlock()
		}
	})

	mu.Lock()
	if gotID != "pi-sess-1" || gotCWD != "/work/repo" {
		t.Fatalf("identity = (%q, %q), want (pi-sess-1, /work/repo)", gotID, gotCWD)
	}
	mu.Unlock()

	// Auth check: without secret token, 404.
	if code, _ := getJSON(t, srv.URL+"/v1/sessions/TASK-1"); code != http.StatusNotFound {
		t.Fatalf("unauthenticated status = %d, want 404", code)
	}

	// Send message and follow SSE until run_finished.
	eventsDone := make(chan []map[string]any, 1)
	sseReady := make(chan struct{})
	go func() {
		eventsDone <- readSSEUntil(t, srv.URL+"/secret/v1/sessions/TASK-1/events", sseReady, func(ev map[string]any) bool {
			return ev["type"] == "run_finished"
		})
	}()
	<-sseReady

	code, body := postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/messages", map[string]any{"content": "Do the thing"})
	if code != http.StatusAccepted {
		t.Fatalf("POST messages = %d: %s", code, body)
	}
	events := <-eventsDone

	var sawMCP, sawPatch, sawThought bool
	for _, ev := range events {
		if ev["type"] == "tool_call_start" && ev["name"] == "legato.task_context" {
			sawMCP = true
		}
		if ev["type"] == "tool_call_start" && ev["name"] == "patch" {
			sawPatch = true
		}
		if ev["type"] == "reasoning_text_done" && ev["text"] == "Checking task" {
			sawThought = true
		}
	}
	if !sawMCP || !sawPatch || !sawThought {
		t.Fatalf("missing expected SSE events: mcp=%v patch=%v thought=%v", sawMCP, sawPatch, sawThought)
	}

	// Check snapshot hydration has user message, assistant messages, both tool calls (with diff!), and context usage.
	code, snap := getJSON(t, srv.URL+"/secret/v1/sessions/TASK-1")
	if code != http.StatusOK {
		t.Fatalf("GET snapshot = %d", code)
	}
	if snap["status"] != "idle" {
		t.Fatalf("snapshot status = %v, want idle", snap["status"])
	}
	rawCalls, _ := json.Marshal(snap["toolCalls"])
	if !strings.Contains(string(rawCalls), "legato.task_context") || !strings.Contains(string(rawCalls), "+hello pi") {
		t.Fatalf("snapshot toolCalls missing expected calls/diff: %s", rawCalls)
	}
	if snap["usedContextTokens"] == nil || int(snap["usedContextTokens"].(float64)) != 1420 {
		t.Fatalf("usedContextTokens = %v, want 1420", snap["usedContextTokens"])
	}

	waitFor(t, time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(usages) == 2 && len(activities) >= 2 && activities[len(activities)-1] == pibridge.ActivityIdle
	}, "usage and idle activity")
}

func TestBridgeHydratesResumedHistoryAndAcceptsFollowUp(t *testing.T) {
	t.Parallel()
	fake := newFakePi(t)
	fake.messages = []map[string]any{
		{"role": "system", "content": ""},
		{"role": "user", "content": []any{map[string]any{"type": "text", "text": "Remember the codeword ZEBRA."}}},
		{"role": "assistant", "content": []any{
			map[string]any{"type": "thinking", "thinking": "Store ZEBRA."},
			map[string]any{"type": "text", "text": "Understood, codeword ZEBRA noted."},
			map[string]any{"type": "toolCall", "id": "old-1", "name": "bash", "arguments": map[string]any{"command": "echo hi"}},
		}},
		{"role": "toolResult", "toolCallId": "old-1", "toolName": "bash", "isError": false,
			"content": []any{map[string]any{"type": "text", "text": "hi\n"}}},
	}

	gotFollowUp := make(chan string, 1)
	fake.onPrompt = func(cmd map[string]any) {
		msg, _ := cmd["message"].(string)
		gotFollowUp <- msg
		fake.emit(map[string]any{"type": "agent_start"})
		fake.emit(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant", "content": []any{}}})
		fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_start", "contentIndex": 0}})
		fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_delta", "contentIndex": 0, "delta": "ZEBRA"}})
		fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_end", "contentIndex": 0, "content": "ZEBRA"}})
		fake.emit(map[string]any{"type": "message_end", "message": map[string]any{
			"role": "assistant", "stopReason": "stop", "content": []any{map[string]any{"type": "text", "text": "ZEBRA"}},
		}})
		fake.emit(map[string]any{"type": "agent_end", "messages": []any{}, "willRetry": false})
		fake.emit(map[string]any{"type": "agent_settled", "aborted": false})
	}

	_, srv := startBridge(t, fake, func(opts *pibridge.Options) {
		opts.Resumed = true
	})

	// Snapshot immediately shows hydrated history.
	code, snap := getJSON(t, srv.URL+"/secret/v1/sessions/TASK-1")
	if code != http.StatusOK {
		t.Fatalf("GET snapshot = %d", code)
	}
	rawSnap, _ := json.Marshal(snap)
	for _, want := range []string{"Remember the codeword ZEBRA.", "Understood, codeword ZEBRA noted.", "echo hi"} {
		if !strings.Contains(string(rawSnap), want) {
			t.Fatalf("resumed snapshot missing %q: %s", want, rawSnap)
		}
	}

	// Follow-up message starts a real new turn.
	code, _ = postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/messages", map[string]any{"content": "What was the codeword?"})
	if code != http.StatusAccepted {
		t.Fatalf("POST follow-up = %d", code)
	}
	select {
	case msg := <-gotFollowUp:
		if msg != "What was the codeword?" {
			t.Fatalf("prompt = %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("follow-up prompt was not sent to Pi")
	}
	waitFor(t, 2*time.Second, func() bool {
		_, s := getJSON(t, srv.URL+"/secret/v1/sessions/TASK-1")
		raw, _ := json.Marshal(s["messages"])
		return s["status"] == "idle" && strings.Contains(string(raw), `"ZEBRA"`)
	}, "follow-up turn reply")
}

func TestBridgePermissionsQuestionsSteeringInterruptModelAndCompaction(t *testing.T) {
	t.Parallel()
	fake := newFakePi(t)
	fake.models = append(fake.models, map[string]any{
		"id": "claude-sonnet-4-5", "name": "Claude Sonnet 4.5", "provider": "anthropic",
		"input": []string{"text", "image"}, "reasoning": true, "contextWindow": 200000,
	})

	uiDone := make(chan map[string]any, 4)
	fake.onUIResponse = func(resp map[string]any) { uiDone <- resp }

	steered := make(chan string, 1)
	aborted := make(chan struct{}, 1)
	fake.onAbort = func() {
		select {
		case aborted <- struct{}{}:
		default:
		}
		fake.mu.Lock()
		fake.isStreaming = false
		fake.mu.Unlock()
		fake.emit(map[string]any{"type": "agent_end", "messages": []any{}, "willRetry": false})
		fake.emit(map[string]any{"type": "agent_settled", "aborted": true})
	}
	fake.onPrompt = func(cmd map[string]any) {
		if sb, _ := cmd["streamingBehavior"].(string); sb == "steer" {
			steered <- cmd["message"].(string)
			return
		}
		fake.mu.Lock()
		fake.isStreaming = true
		fake.mu.Unlock()
		fake.emit(map[string]any{"type": "agent_start"})
		// 1. Confirm dialog -> native permission_request
		fake.emit(map[string]any{"type": "extension_ui_request", "id": "ui-perm-1", "method": "confirm", "title": "Allow rm -rf?", "message": "Dangerous command"})
	}

	var (
		mu       sync.Mutex
		turnEnds []string
	)
	_, srv := startBridge(t, fake, func(opts *pibridge.Options) {
		opts.OnTurnEnded = func(reason string) {
			mu.Lock()
			turnEnds = append(turnEnds, reason)
			mu.Unlock()
		}
	})

	// Model listing + switching + thinking level
	code, _ := getJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/model")
	if code != http.StatusOK {
		t.Fatalf("GET model = %d", code)
	}
	code, body := postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/model", map[string]any{
		"model":    "anthropic/claude-sonnet-4-5",
		"settings": map[string]any{"reasoningEffort": "high"},
	})
	if code != http.StatusOK {
		t.Fatalf("POST model = %d: %s", code, body)
	}
	if !strings.Contains(string(body), "anthropic/claude-sonnet-4-5") || !strings.Contains(string(body), `"high"`) {
		t.Fatalf("model switch response = %s", body)
	}

	// Compaction with focus instructions
	code, body = postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/compact", map[string]any{"instructions": "Keep test results"})
	if code != http.StatusAccepted {
		t.Fatalf("POST compact = %d: %s", code, body)
	}
	waitFor(t, 2*time.Second, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		for _, c := range fake.commandsSeen {
			if c["type"] == "compact" && c["customInstructions"] == "Keep test results" {
				return true
			}
		}
		return false
	}, "compact command with customInstructions")

	// Start a turn that raises a permission confirm, then a select question, then steer, then interrupt!
	code, _ = postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/messages", map[string]any{"content": "Run task"})
	if code != http.StatusAccepted {
		t.Fatalf("POST message = %d", code)
	}

	// Wait for pending permission in snapshot
	waitFor(t, 2*time.Second, func() bool {
		_, s := getJSON(t, srv.URL+"/secret/v1/sessions/TASK-1")
		perms, _ := s["pendingPermissions"].([]any)
		return len(perms) == 1 && s["status"] == "waiting_for_permission"
	}, "pending permission")

	code, body = postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/permissions/ui-perm-1", map[string]any{"decision": "allow"})
	if code != http.StatusNoContent {
		t.Fatalf("resolve permission = %d: %s", code, body)
	}
	resp := <-uiDone
	if resp["id"] != "ui-perm-1" || resp["confirmed"] != true {
		t.Fatalf("permission UI response = %v", resp)
	}

	// Raise a select question
	fake.emit(map[string]any{"type": "extension_ui_request", "id": "ui-q-1", "method": "select", "title": "Pick mode", "options": []string{"Fast", "Thorough"}})
	waitFor(t, 2*time.Second, func() bool {
		_, s := getJSON(t, srv.URL+"/secret/v1/sessions/TASK-1")
		qs, _ := s["pendingQuestions"].([]any)
		return len(qs) == 1 && s["status"] == "waiting_for_input"
	}, "pending question")

	code, body = postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/questions/ui-q-1", map[string]any{
		"answers": map[string][]string{"answer": {"Thorough"}},
	})
	if code != http.StatusNoContent {
		t.Fatalf("resolve question = %d: %s", code, body)
	}
	resp = <-uiDone
	if resp["id"] != "ui-q-1" || resp["value"] != "Thorough" {
		t.Fatalf("question UI response = %v", resp)
	}

	// Steering while streaming
	code, _ = postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/messages", map[string]any{"content": "Switch to plan B"})
	if code != http.StatusAccepted {
		t.Fatalf("POST steer = %d", code)
	}
	select {
	case msg := <-steered:
		if msg != "Switch to plan B" {
			t.Fatalf("steer message = %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("steer was not sent with streamingBehavior=steer")
	}

	// Interrupt
	code, _ = postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/interrupt", map[string]any{})
	if code != http.StatusNoContent {
		t.Fatalf("POST interrupt = %d", code)
	}
	<-aborted
	waitFor(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(turnEnds) > 0 && turnEnds[len(turnEnds)-1] == "interrupted"
	}, "interrupted TurnEnded callback")
}

func TestBridgeSurfacesProviderErrorsAndStopGate(t *testing.T) {
	t.Parallel()
	fake := newFakePi(t)

	calls := 0
	fake.onPrompt = func(cmd map[string]any) {
		calls++
		fake.emit(map[string]any{"type": "agent_start"})
		if calls == 1 {
			fake.emit(map[string]any{"type": "message_end", "message": map[string]any{
				"role": "assistant", "stopReason": "stop", "content": []any{map[string]any{"type": "text", "text": "Draft"}},
			}})
		} else {
			fake.emit(map[string]any{"type": "message_end", "message": map[string]any{
				"role": "assistant", "stopReason": "error", "errorMessage": "citron upstream 503", "content": []any{},
			}})
		}
		fake.emit(map[string]any{"type": "agent_end", "messages": []any{}, "willRetry": false})
		fake.emit(map[string]any{"type": "agent_settled", "aborted": false})
	}

	gateHits := 0
	var (
		mu       sync.Mutex
		turnEnds []string
	)
	_, srv := startBridge(t, fake, func(opts *pibridge.Options) {
		opts.StopGate = func(ctx context.Context, stop pibridge.Stop) pibridge.StopDecision {
			gateHits++
			if gateHits == 1 {
				return pibridge.StopDecision{Block: true, Reason: "Run tests first"}
			}
			return pibridge.StopDecision{}
		}
		opts.OnTurnEnded = func(reason string) {
			mu.Lock()
			turnEnds = append(turnEnds, reason)
			mu.Unlock()
		}
	})

	eventsDone := make(chan []map[string]any, 1)
	sseReady := make(chan struct{})
	go func() {
		eventsDone <- readSSEUntil(t, srv.URL+"/secret/v1/sessions/TASK-1/events", sseReady, func(ev map[string]any) bool {
			return ev["type"] == "run_finished"
		})
	}()
	<-sseReady

	code, _ := postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/messages", map[string]any{"content": "Go"})
	if code != http.StatusAccepted {
		t.Fatalf("POST message = %d", code)
	}
	events := <-eventsDone

	var sawErr bool
	for _, ev := range events {
		if ev["type"] == "error" && strings.Contains(ev["error"].(string), "citron upstream 503") {
			sawErr = true
		}
	}
	if !sawErr {
		t.Fatalf("expected error event for provider failure, got %v", events)
	}
	waitFor(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(turnEnds) > 0 && turnEnds[0] == "failed"
	}, "failed TurnEnded callback")
}

// TestBridgeRefreshesContextStatsBeforeAnnouncingTheTurnEnd pins that the
// final session stats land before run_finished: a message_end's usage
// underreports the fill a large tool result left, and Pi's stats only
// catch up at settlement.
func TestBridgeRefreshesContextStatsBeforeAnnouncingTheTurnEnd(t *testing.T) {
	t.Parallel()
	fake := newFakePi(t)
	fake.onPrompt = func(cmd map[string]any) {
		fake.emit(map[string]any{"type": "agent_start"})
		fake.emit(map[string]any{"type": "message_end", "message": map[string]any{
			"role": "assistant", "stopReason": "stop", "content": []any{map[string]any{"type": "text", "text": "Done."}},
			"usage": map[string]any{"input": 100, "output": 10, "totalTokens": 100},
		}})
		fake.mu.Lock()
		tokens := 9000
		fake.contextTokens = &tokens
		fake.mu.Unlock()
		fake.emit(map[string]any{"type": "agent_end", "messages": []any{}, "willRetry": false})
		fake.emit(map[string]any{"type": "agent_settled", "aborted": false})
	}

	_, srv := startBridge(t, fake, nil)

	eventsDone := make(chan []map[string]any, 1)
	sseReady := make(chan struct{})
	go func() {
		eventsDone <- readSSEUntil(t, srv.URL+"/secret/v1/sessions/TASK-1/events", sseReady, func(ev map[string]any) bool {
			return ev["type"] == "run_finished"
		})
	}()
	<-sseReady
	if code, body := postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/messages", map[string]any{"content": "Go"}); code != http.StatusAccepted {
		t.Fatalf("POST messages = %d: %s", code, body)
	}
	events := <-eventsDone

	var lastUsage float64
	for _, ev := range events {
		if ev["type"] == "usage_updated" {
			lastUsage = ev["usedContextTokens"].(float64)
		}
	}
	if lastUsage != 9000 {
		t.Fatalf("last usage_updated before run_finished = %v, want the refreshed 9000; events = %v", lastUsage, events)
	}
	if _, snap := getJSON(t, srv.URL+"/secret/v1/sessions/TASK-1"); snap["usedContextTokens"] == nil || snap["usedContextTokens"].(float64) != 9000 {
		t.Fatalf("snapshot usedContextTokens = %v, want 9000", snap["usedContextTokens"])
	}
}

// TestBridgeAnnouncesTheTurnEndBeforeTheNextTurnStarts pins the atomic
// announcement: while the final get_session_stats fetch is in flight, a
// next message is held and run_finished lands before any event of the
// new turn.
func TestBridgeAnnouncesTheTurnEndBeforeTheNextTurnStarts(t *testing.T) {
	t.Parallel()
	fake := newFakePi(t)
	prompts := make(chan string, 4)
	fake.onPrompt = func(cmd map[string]any) {
		prompts <- cmd["message"].(string)
		fake.emit(map[string]any{"type": "agent_start"})
	}

	_, srv := startBridge(t, fake, nil)
	statsBlock := make(chan struct{})
	fake.mu.Lock()
	fake.statsBlock = statsBlock
	fake.mu.Unlock()
	eventsDone := make(chan []map[string]any, 1)
	sseReady := make(chan struct{})
	go func() {
		eventsDone <- readSSEUntil(t, srv.URL+"/secret/v1/sessions/TASK-1/events", sseReady, func(ev map[string]any) bool {
			return ev["type"] == "run_finished"
		})
	}()
	<-sseReady
	if code, body := postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/messages", map[string]any{"content": "First"}); code != http.StatusAccepted {
		t.Fatalf("POST first message = %d: %s", code, body)
	}
	<-prompts
	fake.emit(map[string]any{"type": "agent_settled", "aborted": false})
	// Wait until the settlement is fetching stats, then deliver the next
	// message: it must be held, not started, until run_finished lands.
	waitFor(t, 2*time.Second, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		for _, c := range fake.commandsSeen {
			if c["type"] == "get_session_stats" {
				return true
			}
		}
		return false
	}, "the settlement's get_session_stats call")
	if code, body := postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/messages", map[string]any{"content": "Second"}); code != http.StatusAccepted {
		t.Fatalf("POST second message = %d: %s", code, body)
	}
	select {
	case msg := <-prompts:
		t.Fatalf("second message %q was submitted before run_finished", msg)
	case <-time.After(200 * time.Millisecond):
	}
	close(statsBlock)
	events := <-eventsDone
	if len(events) == 0 || events[len(events)-1]["type"] != "run_finished" {
		t.Fatalf("events = %v, want run_finished last", events)
	}
	select {
	case msg := <-prompts:
		if msg != "Second" {
			t.Fatalf("prompt after run_finished = %q, want Second", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second message was not submitted after run_finished")
	}
}

// TestBridgeClearsStaleContextAfterAnUnknownCompaction pins that a
// compaction Pi reports without a size after it clears the stored fill
// instead of keeping the pre-compaction reading, and says so with a null
// usage_updated the panel can act on.
func TestBridgeClearsStaleContextAfterAnUnknownCompaction(t *testing.T) {
	t.Parallel()
	fake := newFakePi(t)
	fake.onCompact = func(cmd map[string]any) map[string]any {
		return map[string]any{"summary": "Compacted.", "tokensBefore": 50000}
	}

	_, srv := startBridge(t, fake, nil)
	if _, snap := getJSON(t, srv.URL+"/secret/v1/sessions/TASK-1"); snap["usedContextTokens"] == nil {
		t.Fatal("the session starts with no context reading")
	}

	eventsDone := make(chan []map[string]any, 1)
	sseReady := make(chan struct{})
	go func() {
		eventsDone <- readSSEUntil(t, srv.URL+"/secret/v1/sessions/TASK-1/events", sseReady, func(ev map[string]any) bool {
			return ev["type"] == "compaction_finished"
		})
	}()
	<-sseReady
	if code, body := postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/compact", map[string]any{}); code != http.StatusAccepted {
		t.Fatalf("POST compact = %d: %s", code, body)
	}
	events := <-eventsDone

	var sawNullUsage bool
	for _, ev := range events {
		if ev["type"] == "usage_updated" {
			if _, present := ev["usedContextTokens"]; present && ev["usedContextTokens"] == nil {
				sawNullUsage = true
			}
		}
	}
	if !sawNullUsage {
		t.Fatalf("no null usage_updated in %v", events)
	}
	if _, snap := getJSON(t, srv.URL+"/secret/v1/sessions/TASK-1"); snap["usedContextTokens"] != nil {
		t.Fatalf("snapshot usedContextTokens = %v, want absent after an unknown compaction", snap["usedContextTokens"])
	}
}

// TestBridgeDeliversHeldMessagesAfterAnIdleCompaction pins the fix for a
// message posted while a manual compaction runs: with no turn to settle
// after it, the bridge itself must submit what the compaction held.
func TestBridgeDeliversHeldMessagesAfterAnIdleCompaction(t *testing.T) {
	t.Parallel()
	fake := newFakePi(t)

	compacting := make(chan struct{}, 1)
	release := make(chan struct{})
	fake.onCompact = func(cmd map[string]any) map[string]any {
		compacting <- struct{}{}
		<-release
		return map[string]any{"summary": "Compacted.", "tokensBefore": 50000, "estimatedTokensAfter": 12000}
	}

	_, srv := startBridge(t, fake, nil)

	compactionStarted := make(chan struct{})
	sseReady := make(chan struct{})
	go func() {
		readSSEUntil(t, srv.URL+"/secret/v1/sessions/TASK-1/events", sseReady, func(ev map[string]any) bool {
			if ev["type"] == "compaction_started" {
				close(compactionStarted)
				return true
			}
			return false
		})
	}()
	<-sseReady

	code, body := postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/compact", map[string]any{})
	if code != http.StatusAccepted {
		t.Fatalf("POST compact = %d: %s", code, body)
	}
	<-compactionStarted

	// Delivered while the compaction runs and no turn does: held, then
	// submitted once the compaction ends.
	code, body = postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/messages", map[string]any{"content": "Also update the docs."})
	if code != http.StatusAccepted {
		t.Fatalf("POST messages during compaction = %d: %s", code, body)
	}
	close(release)

	waitFor(t, 2*time.Second, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		for _, c := range fake.commandsSeen {
			if c["type"] == "prompt" && c["message"] == "Also update the docs." {
				return true
			}
		}
		return false
	}, "the message held during the compaction to be submitted after it")
}

// TestBridgeLongStreamedMessagesAreNotDuplicatedAtMessageEnd pins the fix
// for a reply of five or more streamed blocks: the whole message streamed,
// so message_end must not re-emit blocks that fell outside any recent-text
// window.
func TestBridgeLongStreamedMessagesAreNotDuplicatedAtMessageEnd(t *testing.T) {
	t.Parallel()
	fake := newFakePi(t)

	fake.onPrompt = func(cmd map[string]any) {
		fake.mu.Lock()
		fake.isStreaming = true
		fake.mu.Unlock()
		fake.emit(map[string]any{"type": "agent_start"})
		fake.emit(map[string]any{"type": "turn_start"})
		fake.emit(map[string]any{"type": "message_start", "message": map[string]any{"role": "user", "content": cmd["message"]}})
		fake.emit(map[string]any{"type": "message_end", "message": map[string]any{"role": "user", "content": cmd["message"]}})
		fake.emit(map[string]any{"type": "message_start", "message": map[string]any{
			"role": "assistant", "content": []any{}, "provider": "citron", "model": "Muse Glimmer 1.5 30B INT4 (Q4_K)",
		}})
		content := []any{}
		for i := 0; i < 5; i++ {
			text := fmt.Sprintf("Part %d", i+1)
			fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_start", "contentIndex": i}})
			fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_delta", "contentIndex": i, "delta": text}})
			fake.emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_end", "contentIndex": i, "content": text}})
			content = append(content, map[string]any{"type": "text", "text": text})
		}
		fake.emit(map[string]any{"type": "message_end", "message": map[string]any{
			"role": "assistant", "provider": "citron", "model": "Muse Glimmer 1.5 30B INT4 (Q4_K)", "stopReason": "end",
			"content": content,
		}})
		fake.emit(map[string]any{"type": "agent_end", "messages": []any{}, "willRetry": false})
		fake.emit(map[string]any{"type": "agent_settled", "aborted": false})
	}

	_, srv := startBridge(t, fake, nil)

	eventsDone := make(chan []map[string]any, 1)
	sseReady := make(chan struct{})
	go func() {
		eventsDone <- readSSEUntil(t, srv.URL+"/secret/v1/sessions/TASK-1/events", sseReady, func(ev map[string]any) bool {
			return ev["type"] == "run_finished"
		})
	}()
	<-sseReady

	code, body := postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/messages", map[string]any{"content": "Answer at length"})
	if code != http.StatusAccepted {
		t.Fatalf("POST messages = %d: %s", code, body)
	}
	events := <-eventsDone

	for i := 1; i <= 5; i++ {
		text := fmt.Sprintf("Part %d", i)
		seen := 0
		for _, ev := range events {
			if ev["type"] == "assistant_text_done" && ev["text"] == text {
				seen++
			}
		}
		if seen != 1 {
			t.Fatalf("streamed block %q emitted %d times, want exactly 1", text, seen)
		}
	}
}

// TestBridgeKeepsARepeatedNonStreamingReply pins the fix for a provider that
// sends whole messages without streaming deltas: a reply whose text equals
// an earlier one must still be emitted, not dropped as a presumed duplicate.
func TestBridgeKeepsARepeatedNonStreamingReply(t *testing.T) {
	t.Parallel()
	fake := newFakePi(t)

	fake.onPrompt = func(cmd map[string]any) {
		fake.mu.Lock()
		fake.isStreaming = false
		fake.mu.Unlock()
		fake.emit(map[string]any{"type": "agent_start"})
		fake.emit(map[string]any{"type": "turn_start"})
		fake.emit(map[string]any{"type": "message_start", "message": map[string]any{"role": "user", "content": cmd["message"]}})
		fake.emit(map[string]any{"type": "message_end", "message": map[string]any{"role": "user", "content": cmd["message"]}})
		fake.emit(map[string]any{"type": "message_start", "message": map[string]any{
			"role": "assistant", "content": []any{}, "provider": "citron", "model": "Muse Glimmer 1.5 30B INT4 (Q4_K)",
		}})
		fake.emit(map[string]any{"type": "message_end", "message": map[string]any{
			"role": "assistant", "provider": "citron", "model": "Muse Glimmer 1.5 30B INT4 (Q4_K)", "stopReason": "end",
			"content": []any{map[string]any{"type": "text", "text": "Done."}},
		}})
		fake.emit(map[string]any{"type": "agent_end", "messages": []any{}, "willRetry": false})
		fake.emit(map[string]any{"type": "agent_settled", "aborted": false})
	}

	_, srv := startBridge(t, fake, nil)

	for _, ask := range []string{"First job", "Second job"} {
		eventsDone := make(chan []map[string]any, 1)
		sseReady := make(chan struct{})
		go func() {
			eventsDone <- readSSEUntil(t, srv.URL+"/secret/v1/sessions/TASK-1/events", sseReady, func(ev map[string]any) bool {
				return ev["type"] == "run_finished"
			})
		}()
		<-sseReady

		code, body := postJSON(t, srv.URL+"/secret/v1/sessions/TASK-1/messages", map[string]any{"content": ask})
		if code != http.StatusAccepted {
			t.Fatalf("POST messages = %d: %s", code, body)
		}
		events := <-eventsDone
		seen := 0
		for _, ev := range events {
			if ev["type"] == "assistant_text_done" && ev["text"] == "Done." {
				seen++
			}
		}
		if seen != 1 {
			t.Fatalf("turn %q: reply emitted %d times, want exactly 1", ask, seen)
		}
	}
}

// TestBridgeFailsAResumeWhoseHistoryItCannotRead pins the fix for a resume
// whose get_messages fails: it must fail loudly, not report a successful
// resume with an empty conversation.
func TestBridgeFailsAResumeWhoseHistoryItCannotRead(t *testing.T) {
	t.Parallel()
	fake := newFakePi(t)
	fake.getMessagesErr = "history unavailable"

	opts := pibridge.Options{
		TaskID:      "TASK-1",
		Token:       "secret",
		CWD:         "/work/repo",
		AgentInput:  fake.inWriter,
		AgentOutput: fake.outReader,
		Resumed:     true,
	}
	b := pibridge.New(opts)
	t.Cleanup(b.Close)
	srv := httptest.NewServer(b.Handler())
	t.Cleanup(srv.Close)

	// The event stream is live-only without a cursor, so subscribe before
	// the failure is published and read the error as it arrives.
	eventsDone := make(chan []map[string]any, 1)
	sseReady := make(chan struct{})
	go func() {
		eventsDone <- readSSEUntil(t, srv.URL+"/secret/v1/sessions/TASK-1/events", sseReady, func(ev map[string]any) bool {
			return ev["type"] == "error" && strings.Contains(fmt.Sprint(ev["error"]), "reading its history")
		})
	}()
	<-sseReady

	err := b.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "reading its history") {
		t.Fatalf("Start error = %v, want a resume-history failure", err)
	}
	<-eventsDone
}
