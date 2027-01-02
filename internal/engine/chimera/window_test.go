package chimera

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

type testMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

func said(role, text string) testMessage { return testMessage{role, text} }

func did(parts ...map[string]any) testMessage { return testMessage{"assistant", parts} }

func textPart(text string) map[string]any { return map[string]any{"type": "text", "text": text} }

func callPart(id string) map[string]any {
	part := map[string]any{"type": "tool-call"}
	if id != "" {
		part["toolCallId"] = id
	}
	return part
}

func testSnapshot(t *testing.T, status string, messages []testMessage, calls ...map[string]any) *SessionSnapshot {
	t.Helper()
	encode := func(value any) json.RawMessage {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	if calls == nil {
		calls = []map[string]any{}
	}
	return &SessionSnapshot{ID: "s", Status: status, Messages: encode(messages), ToolCalls: encode(calls)}
}

func cut(t *testing.T, snap *SessionSnapshot, req WindowRequest) *SnapshotWindow {
	t.Helper()
	if err := snap.Window(req); err != nil {
		t.Fatal(err)
	}
	if snap.WindowOf == nil {
		t.Fatal("the snapshot has no window")
	}
	return snap.WindowOf
}

func contents(t *testing.T, snap *SessionSnapshot) string {
	t.Helper()
	var messages []testMessage
	if err := json.Unmarshal(snap.Messages, &messages); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, message := range messages {
		out = append(out, fmt.Sprint(message.Content))
	}
	return strings.Join(out, ",")
}

func callIDs(t *testing.T, raws ...json.RawMessage) string {
	t.Helper()
	var out []string
	for _, raw := range raws {
		var call windowCall
		if err := json.Unmarshal(raw, &call); err != nil {
			t.Fatal(err)
		}
		out = append(out, call.CallID)
	}
	return strings.Join(out, ",")
}

func windowCallIDs(t *testing.T, snap *SessionSnapshot) string {
	t.Helper()
	var raws []json.RawMessage
	if err := json.Unmarshal(snap.ToolCalls, &raws); err != nil {
		t.Fatal(err)
	}
	return callIDs(t, raws...)
}

func numbered(count int) []testMessage {
	var out []testMessage
	for index := range count {
		out = append(out, said("user", fmt.Sprintf("m%d", index)))
	}
	return out
}

func TestWindowPagesFromTheNewestToTheBeginning(t *testing.T) {
	t.Parallel()
	snap := testSnapshot(t, "idle", numbered(7))
	window := cut(t, snap, WindowRequest{Limit: 3})
	if got := contents(t, snap); got != "m4,m5,m6" || window.Start != 4 || window.Total != 7 || window.Continues {
		t.Fatalf("newest = %s %+v", got, window)
	}
	snap = testSnapshot(t, "idle", numbered(9))
	window = cut(t, snap, WindowRequest{Limit: 3, Before: window.Before})
	if got := contents(t, snap); got != "m1,m2,m3" || window.Start != 1 || window.After != "" {
		t.Fatalf("older = %s %+v", got, window)
	}
	snap = testSnapshot(t, "idle", numbered(9))
	window = cut(t, snap, WindowRequest{Limit: 3, Before: window.Before})
	if got := contents(t, snap); got != "m0" || window.Before != "" {
		t.Fatalf("beginning = %s %+v", got, window)
	}
}

func TestWindowGoesOnFromTheLastMessageWhichMayHaveGrown(t *testing.T) {
	t.Parallel()
	before := cut(t, testSnapshot(t, "running", append(numbered(5), did(textPart("a")))), WindowRequest{Limit: 2})
	snap := testSnapshot(t, "idle", append(numbered(5), did(textPart("a"), textPart("b")), said("user", "next")))
	window := cut(t, snap, WindowRequest{Limit: 1, After: before.After})
	if !window.Continues || window.Start != 5 || !strings.Contains(contents(t, snap), "b") || !strings.Contains(contents(t, snap), "next") {
		t.Fatalf("continued = %s %+v", contents(t, snap), window)
	}
}

func TestWindowStartsOverWhenTheConversationChanged(t *testing.T) {
	t.Parallel()
	first := cut(t, testSnapshot(t, "idle", numbered(6)), WindowRequest{Limit: 2})
	compacted := numbered(6)[2:]
	snap := testSnapshot(t, "idle", compacted)
	if window := cut(t, snap, WindowRequest{Limit: 2, After: first.After}); window.Continues || contents(t, snap) != "m4,m5" {
		t.Fatalf("after a compaction = %s %+v", contents(t, snap), window)
	}
	for _, cursor := range []string{first.Before, "nonsense", "-1:x", "99:x"} {
		if err := testSnapshot(t, "idle", compacted).Window(WindowRequest{Before: cursor}); !errors.Is(err, ErrWindowMoved) {
			t.Fatalf("before %q: err = %v", cursor, err)
		}
	}
	// So much may have been said that catching up is worse than starting over.
	snap = testSnapshot(t, "idle", append(numbered(6), numbered(maxCatchUpItems+10)...))
	if window := cut(t, snap, WindowRequest{After: first.After}); window.Continues || window.Total-window.Start != DefaultWindowItems {
		t.Fatalf("far behind = %+v", window)
	}
}

func TestWindowDoesNotStartInsideARunOfSteps(t *testing.T) {
	t.Parallel()
	step := func() testMessage { return did(callPart("")) }
	calls := []map[string]any{{"callId": "c1"}, {"callId": "c2"}, {"callId": "c3"}}
	snap := testSnapshot(t, "idle", []testMessage{said("user", "a"), said("user", "b"), step(), step(), step()}, calls...)
	if window := cut(t, snap, WindowRequest{Limit: 3}); window.Start != 1 {
		t.Fatalf("window = %+v", window)
	}
	// A run longer than twice the limit is cut all the same.
	snap = testSnapshot(t, "idle", []testMessage{said("user", "a"), step(), step(), step()}, calls...)
	if window := cut(t, snap, WindowRequest{Limit: 1}); window.Start != 2 || windowCallIDs(t, snap) != "c2,c3" {
		t.Fatalf("window = %+v calls %s", window, windowCallIDs(t, snap))
	}
}

func TestWindowHoldsTheCallsOfItsMessages(t *testing.T) {
	t.Parallel()
	committed := func(id, provider string) map[string]any {
		return map[string]any{"callId": id, "toolCallId": provider, "messageCommitted": true, "pendingMessage": false}
	}
	call := func(id string) map[string]any { return map[string]any{"callId": id} }
	history := func(ids ...string) []testMessage {
		out := []testMessage{}
		for _, id := range ids {
			out = append(out, did(textPart("t"), callPart(id)))
		}
		return out
	}
	for name, test := range map[string]struct {
		status   string
		messages []testMessage
		calls    []map[string]any
		want     string
	}{
		"running, by order from the start": {"running", history("", "", ""), []map[string]any{call("a"), call("b"), call("c"), call("d")}, "c,d"},
		"idle after a compaction":          {"idle", history("", "", ""), []map[string]any{call("gone"), call("a"), call("b"), call("c")}, "c"},
		"a reused provider ID":             {"idle", history("x", "x", "x"), []map[string]any{committed("a", "x"), committed("b", "x"), committed("c", "x")}, "c"},
		"records from before an upgrade":   {"running", history("x", "x", "x"), []map[string]any{call("gone"), call("a"), call("b"), committed("c", "x")}, "c"},
		"a step not committed yet": {"running", history("x", "y"), []map[string]any{
			committed("a", "x"), committed("b", "y"), {"callId": "p", "toolCallId": "z", "messageCommitted": false, "pendingMessage": true}}, "b,p"},
	} {
		snap := testSnapshot(t, test.status, test.messages, test.calls...)
		cut(t, snap, WindowRequest{Limit: 2})
		if got := windowCallIDs(t, snap); got != test.want {
			t.Errorf("%s: calls = %s, want %s", name, got, test.want)
		}
	}
}

func TestWindowReportsEarlierCallsThatStillMatter(t *testing.T) {
	t.Parallel()
	messages := append([]testMessage{did(callPart(""), callPart(""), callPart(""), callPart(""))}, numbered(3)...)
	calls := []map[string]any{
		{"callId": "live", "name": "spawn_agent", "subagent": map[string]any{"status": "running"}},
		{"callId": "done", "name": "spawn_agent", "subagent": map[string]any{"status": "finished"}},
		{"callId": "child", "name": "spawn_agent"},
		{"callId": "asked", "name": "bash"},
	}
	snap := testSnapshot(t, "idle", messages, calls...)
	snap.SubagentStates = json.RawMessage(`[{"sessionId":"s","parentCallId":"child","status":"running"},{"sessionId":"other","parentCallId":"done","status":"running"}]`)
	window := cut(t, snap, WindowRequest{Limit: 2, Calls: []string{"asked", "unknown"}})
	if got := callIDs(t, window.EarlierCalls...); got != "live,child,asked" || windowCallIDs(t, snap) != "" {
		t.Fatalf("earlier = %s, calls = %s", got, windowCallIDs(t, snap))
	}
}

func TestWindowSendsTheBeginningOfALongToolCall(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("é", inlineTextLimit)
	call := func(id, name string) map[string]any {
		return map[string]any{"callId": id, "name": name, "args": map[string]any{"command": "cat", "n": 12345678901234567}, "result": map[string]any{"stdout": long, "lines": make([]int, 500)}}
	}
	snap := testSnapshot(t, "idle", []testMessage{did(callPart(""), callPart(""), callPart(""))},
		call("bash", "bash"), call("spawn", "spawn_agent"), call("card", "mcp__plugin_legato-tools_legato__show_card"))
	full, ok := snap.ToolCall("bash")
	if !ok || !strings.Contains(string(full), long) {
		t.Fatal("the whole call is not to be had")
	}
	cut(t, snap, WindowRequest{})
	var calls []struct {
		CallID  string
		Trimmed bool
		Args    struct{ N json.Number }
		Result  struct {
			Stdout string
			Lines  []int
		}
	}
	_ = json.Unmarshal(snap.ToolCalls, &calls)
	if len(calls) != 3 {
		t.Fatalf("calls = %d", len(calls))
	}
	bash := calls[0]
	if bash.Args.N != "12345678901234567" {
		t.Fatalf("a number changed: %s", bash.Args.N)
	}
	if !bash.Trimmed || len(bash.Result.Stdout) > inlineTextLimit+len("…") || !strings.HasPrefix(long, strings.TrimSuffix(bash.Result.Stdout, "…")) || len(bash.Result.Lines) != inlineListLimit {
		t.Fatalf("bash = trimmed %v, %d bytes, %d lines", bash.Trimmed, len(bash.Result.Stdout), len(bash.Result.Lines))
	}
	for _, whole := range calls[1:] {
		if whole.Trimmed || whole.Result.Stdout != long {
			t.Fatalf("%s was cut", whole.CallID)
		}
	}
	if _, ok := snap.ToolCall("nothing"); ok {
		t.Fatal("found a call that is not there")
	}
}

func TestWindowLeavesWhatItCannotRead(t *testing.T) {
	t.Parallel()
	for _, messages := range []string{"", "null", `{"a":1}`, `[1]`} {
		snap := &SessionSnapshot{Messages: json.RawMessage(messages)}
		if err := snap.Window(WindowRequest{}); err != nil || snap.WindowOf != nil || string(snap.Messages) != messages {
			t.Fatalf("%q: err=%v window=%+v messages=%s", messages, err, snap.WindowOf, snap.Messages)
		}
	}
}

func BenchmarkWindowOf50kItems(b *testing.B) {
	var messages []testMessage
	var calls []map[string]any
	output := strings.Repeat("output ", 300)
	for index := range 16_667 {
		messages = append(messages, said("user", fmt.Sprintf("question %d", index)), did(textPart("answer"), callPart("")))
		calls = append(calls, map[string]any{"callId": fmt.Sprintf("c%d", index), "name": "bash", "result": map[string]any{"stdout": output}})
	}
	rawMessages, _ := json.Marshal(messages)
	rawCalls, _ := json.Marshal(calls)
	b.ReportMetric(float64(len(rawMessages)+len(rawCalls)), "bytes-in")
	for b.Loop() {
		snap := &SessionSnapshot{Status: "idle", Messages: rawMessages, ToolCalls: rawCalls}
		if err := snap.Window(WindowRequest{}); err != nil {
			b.Fatal(err)
		}
		b.ReportMetric(float64(len(snap.Messages)+len(snap.ToolCalls)), "bytes-out")
	}
}
