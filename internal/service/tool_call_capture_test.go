package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/chimera"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/leaf/replaystream"
	"github.com/cpave3/legato/internal/storetest"
)

// ringStream is a native endpoint whose events are kept in a replay ring, as
// a Claude Code bridge keeps them: a subscriber names the last event it has
// and is given those after it that the ring still holds.
type ringStream struct {
	mu       sync.Mutex
	ring     *replaystream.Stream
	snapshot *chimera.SessionSnapshot
	opened   chan string
}

func newRingStream(limit int) *ringStream {
	return &ringStream{
		ring: replaystream.New("abc", limit, 4096), snapshot: &chimera.SessionSnapshot{},
		opened: make(chan string, 16),
	}
}

func (r *ringStream) Snapshot(context.Context, string, string) (*chimera.SessionSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := *r.snapshot
	return &copied, nil
}

func (r *ringStream) Subscribe(ctx context.Context, _, _, since string, onEvent func(chimera.EventEnvelope)) error {
	r.mu.Lock()
	subscriber, replay := r.ring.Subscribe(since)
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.ring.Unsubscribe(subscriber)
		r.mu.Unlock()
	}()
	r.opened <- since
	for _, event := range replay {
		onEvent(envelopeOf(event))
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event, ok := <-subscriber.Events():
			if !ok {
				return nil
			}
			onEvent(envelopeOf(event))
		}
	}
}

func envelopeOf(event replaystream.Event) chimera.EventEnvelope {
	var head struct {
		Type string `json:"type"`
		TS   int64  `json:"ts"`
	}
	_ = json.Unmarshal(event.Data, &head)
	return chimera.EventEnvelope{EventID: event.ID, Type: head.Type, Timestamp: head.TS, Data: event.Data}
}

// emit publishes an event at ts and returns its ID.
func (r *ringStream) emit(eventType string, ts int64, fields map[string]any) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := r.ring.NextID()
	fields["type"], fields["eventId"], fields["ts"] = eventType, id, ts
	data, _ := json.Marshal(fields)
	r.ring.Publish(id, data)
	return id
}

// skip spends n event IDs that no subscriber is given, as events the ring
// let go of before anyone read them.
func (r *ringStream) skip(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for range n {
		r.ring.NextID()
	}
}

type toolCaptureFixture struct {
	db       *store.Store
	stream   *ringStream
	watcher  *ApprovalWatcher
	observed chan chimera.EventEnvelope
}

// newToolCaptureFixture watches one agent (execution ex-1) whose endpoint is
// stream, with the tool-call capture on, in a store at path.
func newToolCaptureFixture(t *testing.T, db *store.Store, stream *ringStream) toolCaptureFixture {
	t.Helper()
	approvals := NewApprovalService(db, ApprovalServiceOptions{})
	endpoint, session := "http://127.0.0.1:1/x", "task-1"
	watcher := NewApprovalWatcher(approvals, &recordingInteraction{}, ApprovalWatcherOptions{
		Sessions: func(context.Context) ([]store.AgentSession, error) {
			return []store.AgentSession{{TaskID: "task-1", ExecutionID: "ex-1", Status: "running", AgentKind: "fake", ChimeraEndpoint: &endpoint, ChimeraSessionID: &session}}, nil
		},
		Stream:     stream,
		ToolCalls:  NewToolCallCapture(db),
		RetryDelay: time.Millisecond,
	})
	observed := make(chan chimera.EventEnvelope, 64)
	watcher.AddListener(func(_ WatchedAgent, event chimera.EventEnvelope) { observed <- event })
	t.Cleanup(watcher.Stop)
	return toolCaptureFixture{db: db, stream: stream, watcher: watcher, observed: observed}
}

func (f toolCaptureFixture) start(t *testing.T) string {
	t.Helper()
	f.watcher.Reconcile(context.Background())
	select {
	case since := <-f.stream.opened:
		return since
	case <-time.After(2 * time.Second):
		t.Fatal("the watcher did not open the agent's stream")
		return ""
	}
}

func openCaptureStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "capture.db")
	db, err := storetest.Open(t, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, path
}

// callsSoon waits until the execution has want tool calls, the last of
// which satisfies done.
func callsSoon(t *testing.T, db *store.Store, want int, done func([]store.AgentToolCall) bool) []store.AgentToolCall {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		calls, err := db.ListToolCalls(context.Background(), "ex-1")
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) == want && (done == nil || done(calls)) {
			return calls
		}
		if time.Now().After(deadline) {
			t.Fatalf("tool calls = %+v, want %d", calls, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func byCall(calls []store.AgentToolCall) map[string]store.AgentToolCall {
	out := map[string]store.AgentToolCall{}
	for _, call := range calls {
		out[call.CallID] = call
	}
	return out
}

func ms(v *int64) int64 {
	if v == nil {
		return -1
	}
	return *v
}

func TestEveryToolCallIsCapturedFromTheFirstEventOfTheStream(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, _ := openCaptureStore(t)
	if err := db.RecordToolCapture(ctx, "ex-1", true); err != nil {
		t.Fatal(err)
	}
	stream := newRingStream(2000)
	// Before Legato follows the agent, it ran a command: the snapshot holds
	// it, and the stream has gone on past the snapshot.
	stream.emit("tool_call_start", 1000, map[string]any{"callId": "c1", "name": "bash", "rawName": "Bash", "args": map[string]any{"command": "go test ./... --secret=hunter2"}})
	last := stream.emit("tool_call_result", 1500, map[string]any{"callId": "c1", "result": map[string]any{"stdout": "ok", "exit_code": 0}})
	stream.snapshot = &chimera.SessionSnapshot{
		LastEventID: last,
		ToolCalls: json.RawMessage(`[{"callId":"c1","name":"bash","rawName":"Bash","args":{"command":"go test ./... --secret=hunter2"},
			"result":{"stdout":"ok","exit_code":0},"startedAt":1000,"endedAt":1500}]`),
	}
	stream.emit("tool_call_start", 2000, map[string]any{"callId": "c2", "name": "edit", "rawName": "Edit", "args": map[string]any{"path": "/w/main.go", "old_string": "a", "new_string": "b"}})

	f := newToolCaptureFixture(t, db, stream)
	if since := f.start(t); since != last {
		t.Fatalf("subscribed since %q, want the snapshot's last event %q", since, last)
	}
	stream.emit("tool_call_result", 2600, map[string]any{"callId": "c2", "result": map[string]any{"ok": true}})
	stream.emit("tool_call_start", 3000, map[string]any{"callId": "c3", "name": "mcp__plugin_legato-tools_legato__report_stage", "args": map[string]any{"stage": "implementing"}})
	stream.emit("tool_call_error", 3100, map[string]any{"callId": "c3", "error": "refused"})
	stream.emit("subagent_event", 3200, map[string]any{"subagentId": "sub-1", "event": map[string]any{"type": "tool_call_start", "callId": "c4", "name": "Read", "args": map[string]any{"path": "/w/go.mod"}}})

	calls := byCall(callsSoon(t, db, 4, func(calls []store.AgentToolCall) bool {
		return byCall(calls)["c3"].Outcome == store.ToolCallError && byCall(calls)["c2"].Outcome == store.ToolCallOK
	}))

	c1 := calls["c1"]
	if c1.RawName != "Bash" || c1.Name != "bash" || c1.Outcome != store.ToolCallOK || ms(c1.StartedMs) != 1000 || ms(c1.EndedMs) != 1500 || c1.Path != nil || c1.Source != store.ToolCallSourceNative {
		t.Fatalf("c1 = %+v", c1)
	}
	if c1.ArgsHash == nil || !strings.HasPrefix(*c1.ArgsHash, "sha256:") || c1.ArgsSize == nil || *c1.ArgsSize == 0 {
		t.Fatalf("c1 arguments = %v %v, want a hash and a size", c1.ArgsHash, c1.ArgsSize)
	}
	c2 := calls["c2"]
	if c2.RawName != "Edit" || c2.Name != "edit" || c2.Path == nil || *c2.Path != "/w/main.go" || ms(c2.StartedMs) != 2000 || ms(c2.EndedMs) != 2600 {
		t.Fatalf("c2 = %+v", c2)
	}
	c3 := calls["c3"]
	if c3.RawName != "mcp__plugin_legato-tools_legato__report_stage" || c3.Name != "legato/report_stage" ||
		c3.MCPServer != "legato" || c3.Outcome != store.ToolCallError || c3.Path != nil {
		t.Fatalf("c3 = %+v", c3)
	}
	c4 := calls["c4"]
	if c4.Subagent != "sub-1" || c4.Name != "read" || c4.Path == nil || *c4.Path != "/w/go.mod" || c4.Outcome != store.ToolCallRunning {
		t.Fatalf("c4 = %+v", c4)
	}

	capture, err := db.GetToolCapture(ctx, "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	if capture.State != store.ToolCaptureCaptured || capture.Source != store.ToolCallSourceNative || capture.BeganMs == nil || capture.FirstEventID != "abc-3" {
		t.Fatalf("capture = %+v", capture)
	}
}

// Arguments are never stored as text: no column holds what was passed.
func TestToolCallArgumentsAreNeverStoredAsText(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, path := openCaptureStore(t)
	if err := db.RecordToolCapture(ctx, "ex-1", true); err != nil {
		t.Fatal(err)
	}
	stream := newRingStream(2000)
	f := newToolCaptureFixture(t, db, stream)
	f.start(t)
	stream.emit("tool_call_start", 1000, map[string]any{"callId": "c1", "name": "bash", "args": map[string]any{"command": "echo hunter2-secret"}})
	callsSoon(t, db, 1, nil)
	f.watcher.Stop()
	_ = db.Close()
	for _, file := range []string{path, path + "-wal"} {
		raw, _ := os.ReadFile(file)
		if strings.Contains(string(raw), "hunter2-secret") {
			t.Fatalf("%s holds the call's arguments as text", filepath.Base(file))
		}
	}
}

func TestAGapInEventIDsMarksTheCapturePartial(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, _ := openCaptureStore(t)
	if err := db.RecordToolCapture(ctx, "ex-1", true); err != nil {
		t.Fatal(err)
	}
	stream := newRingStream(2000)
	f := newToolCaptureFixture(t, db, stream)
	f.start(t)
	stream.emit("tool_call_start", 1000, map[string]any{"callId": "c1", "name": "bash"})
	stream.skip(3)
	stream.emit("tool_call_start", 2000, map[string]any{"callId": "c2", "name": "bash"})
	callsSoon(t, db, 2, nil)

	capture, err := db.GetToolCapture(ctx, "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	if capture.State != store.ToolCapturePartial || capture.Reason != store.ToolCaptureRingOverflow {
		t.Fatalf("capture = %+v, want partial (ring_overflow)", capture)
	}
}

// After a restart, the capture replays the ring from the last event it
// wrote and writes no call twice; the replayed events reach no other
// listener, which had them already.
func TestAReattachAfterARestartReplaysTheRingWithoutDuplicates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, _ := openCaptureStore(t)
	if err := db.RecordToolCapture(ctx, "ex-1", true); err != nil {
		t.Fatal(err)
	}
	stream := newRingStream(2000)
	first := newToolCaptureFixture(t, db, stream)
	first.start(t)
	stream.emit("tool_call_start", 1000, map[string]any{"callId": "c1", "name": "bash", "args": map[string]any{"command": "ls"}})
	callsSoon(t, db, 1, nil)
	first.watcher.Stop()

	// While no Legato ran, the agent made two more calls; the snapshot is
	// taken after them.
	stream.emit("tool_call_result", 1100, map[string]any{"callId": "c1", "result": map[string]any{"exit_code": 0}})
	stream.emit("tool_call_start", 1200, map[string]any{"callId": "c2", "name": "bash"})
	last := stream.emit("tool_call_start", 1300, map[string]any{"callId": "c3", "name": "read", "args": map[string]any{"path": "/a"}, "subagent": nil})
	stream.snapshot = &chimera.SessionSnapshot{LastEventID: last}

	second := newToolCaptureFixture(t, db, stream)
	if since := second.start(t); since != "abc-1" {
		t.Fatalf("reattached since %q, want the capture's last event abc-1", since)
	}
	stream.emit("tool_call_result", 1400, map[string]any{"callId": "c3", "result": map[string]any{"ok": true}})

	calls := byCall(callsSoon(t, db, 3, func(calls []store.AgentToolCall) bool { return byCall(calls)["c3"].Outcome == store.ToolCallOK }))
	if calls["c1"].Outcome != store.ToolCallOK || ms(calls["c1"].EndedMs) != 1100 {
		t.Fatalf("c1 = %+v, want its replayed end", calls["c1"])
	}
	select {
	case event := <-second.observed:
		if event.EventID != "abc-5" {
			t.Fatalf("a listener was given %s, want only the live event abc-5", event.EventID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the live event reached no listener")
	}
	capture, err := db.GetToolCapture(ctx, "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	if capture.State != store.ToolCaptureCaptured {
		t.Fatalf("capture = %+v, want captured: nothing was lost", capture)
	}
}

// When the ring let go of the event the capture had reached, the reattach
// cannot replay what came between: the capture is partial.
func TestAReattachPastTheRingMarksTheCapturePartial(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, _ := openCaptureStore(t)
	if err := db.RecordToolCapture(ctx, "ex-1", true); err != nil {
		t.Fatal(err)
	}
	stream := newRingStream(3)
	first := newToolCaptureFixture(t, db, stream)
	first.start(t)
	stream.emit("tool_call_start", 1000, map[string]any{"callId": "c1", "name": "bash"})
	callsSoon(t, db, 1, nil)
	first.watcher.Stop()
	for i := range 5 {
		stream.emit("assistant_text_delta", int64(1100+i), map[string]any{"delta": "x"})
	}
	stream.snapshot = &chimera.SessionSnapshot{LastEventID: stream.emit("assistant_text_done", 1200, map[string]any{"text": "x"})}

	second := newToolCaptureFixture(t, db, stream)
	second.start(t)
	stream.emit("tool_call_start", 2000, map[string]any{"callId": "c2", "name": "bash"})
	callsSoon(t, db, 2, nil)

	capture, err := db.GetToolCapture(ctx, "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	if capture.State != store.ToolCapturePartial || capture.Reason != store.ToolCaptureRingOverflow {
		t.Fatalf("capture = %+v, want partial (ring_overflow)", capture)
	}
}

// Capture follows the adapter's capability: an execution recorded without
// it is not captured, whatever its stream says.
func TestAnExecutionWithoutTheCapabilityIsNotCaptured(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, _ := openCaptureStore(t)
	if err := db.RecordToolCapture(ctx, "ex-1", false); err != nil {
		t.Fatal(err)
	}
	stream := newRingStream(2000)
	f := newToolCaptureFixture(t, db, stream)
	f.start(t)
	stream.emit("tool_call_start", 1000, map[string]any{"callId": "c1", "name": "bash"})
	select {
	case <-f.observed:
	case <-time.After(2 * time.Second):
		t.Fatal("the event was not read")
	}
	calls, err := db.ListToolCalls(ctx, "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatalf("calls = %+v, want none", calls)
	}
	capture, err := db.GetToolCapture(ctx, "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	if capture.State != store.ToolCaptureNotCaptured || capture.Reason != store.ToolCaptureNoCapability {
		t.Fatalf("capture = %+v, want not_captured (no_capability)", capture)
	}
}

func TestToolNamesAreNormalizedKeepingTheMCPServer(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ raw, name, server string }{
		{"Bash", "bash", ""},
		{"spawn_agent", "spawn_agent", ""},
		// Legato's own server is legato whatever name the tool host gives it
		// (LEG-935: a plugin's server is plugin_<plugin>_<server>), so a
		// scorer's legato/report_stage reads every agent tool's calls.
		{"mcp__plugin_legato-tools_legato__report_stage", "legato/report_stage", "legato"},
		{"mcp__legato__message_reeve", "legato/message_reeve", "legato"},
		{"mcp__plugin_x_notlegato__report_stage", "plugin_x_notlegato/report_stage", "plugin_x_notlegato"},
		{"mcp__Burnlite__get_task", "burnlite/get_task", "burnlite"},
		{"mcp__broken", "mcp__broken", ""},
	} {
		name, server := NormalizeToolName(test.raw)
		if name != test.name || server != test.server {
			t.Errorf("NormalizeToolName(%q) = %q, %q; want %q, %q", test.raw, name, server, test.name, test.server)
		}
	}
	// A name stored before that (a row captured or imported earlier) reads
	// the same.
	for stored, want := range map[string]string{
		"plugin_legato-tools_legato/report_stage": "legato/report_stage",
		"legato/report_stage":                     "legato/report_stage",
		"burnlite/get_task":                       "burnlite/get_task",
		"bash":                                    "bash",
	} {
		if got := CanonicalToolName(stored); got != want {
			t.Errorf("CanonicalToolName(%q) = %q, want %q", stored, got, want)
		}
	}
}
