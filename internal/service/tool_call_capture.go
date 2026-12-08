package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/chimera"
	"github.com/cpave3/legato/internal/engine/store"
)

// ToolCallStreamAdapter is the ToolCallStream capability (LEG-906): the
// native stream of a session the adapter launches reports each tool call
// (tool_call_start, tool_call_result, tool_call_error, and the same inside
// subagent_event), so Legato records the calls as they happen. Claude Code
// with its bridge and Chimera report it. An execution records it as it
// starts (its tool-call capture record), and only an execution whose adapter
// reports it is captured; the others' tool calls are not_captured
// (no_capability). The eval engine reads the capability, never a tool name.
type ToolCallStreamAdapter interface {
	ToolCallStream() bool
}

// reportsToolCalls is whether the sessions an adapter launches report their
// tool calls on their native stream.
func reportsToolCalls(adapter AIToolAdapter) bool {
	reporter, ok := adapter.(ToolCallStreamAdapter)
	return ok && reporter.ToolCallStream()
}

// ToolCallObserver is told of every native stream the ApprovalWatcher
// follows, and of each of its events. ToolCallCapture is one.
type ToolCallObserver interface {
	// Cursor is the event a reattach to an execution's stream replays from
	// (the newest event a call was written from), "" for none.
	Cursor(ctx context.Context, executionID string) string
	// Attach says the stream of agent is followed from the event after
	// since ("" for the next one). snapshot is what the endpoint held then,
	// nil when it could not be read.
	Attach(ctx context.Context, agent WatchedAgent, snapshot *chimera.SessionSnapshot, since string)
	// Observe is given each event of the stream, replayed ones included.
	Observe(ctx context.Context, agent WatchedAgent, event chimera.EventEnvelope)
	// Detach says the execution's stream is no longer followed: its watch
	// ended and no other follows it.
	Detach(executionID string)
}

// ToolCallCapture records the tool calls of every execution whose adapter
// reports the ToolCallStream capability into agent_tool_calls, from the
// first event of its stream: the snapshot read as the stream is attached
// holds the calls made before, and the stream the rest. A gap in the
// stream's event IDs marks the capture partial (ring_overflow).
type ToolCallCapture struct {
	db  *store.Store
	now func() time.Time

	mu       sync.Mutex
	attached map[string]*attachedCapture
}

// attachedCapture is one execution's capture while its stream is followed.
type attachedCapture struct {
	on bool
	// last is the newest event read (or the one the stream was followed
	// since), against which the next is checked for a gap.
	last  string
	noted bool
}

func NewToolCallCapture(db *store.Store) *ToolCallCapture {
	return &ToolCallCapture{db: db, now: time.Now, attached: map[string]*attachedCapture{}}
}

func (c *ToolCallCapture) Cursor(ctx context.Context, executionID string) string {
	capture, err := c.db.GetToolCapture(ctx, executionID)
	if err != nil || capture.BeganMs == nil {
		return ""
	}
	return capture.LastEventID
}

func (c *ToolCallCapture) Attach(ctx context.Context, agent WatchedAgent, snapshot *chimera.SessionSnapshot, since string) {
	if agent.ExecutionID == "" {
		return
	}
	on, err := c.db.BeginToolCapture(ctx, agent.ExecutionID, store.ToolCallSourceNative, c.now())
	if err != nil {
		log.Printf("tool calls: beginning the capture of %s: %v", agent.ExecutionID, err)
	}
	c.mu.Lock()
	c.attached[agent.ExecutionID] = &attachedCapture{on: on, last: since}
	c.mu.Unlock()
	if !on || snapshot == nil {
		return
	}
	calls := snapshotToolCalls(agent.ExecutionID, snapshot.ToolCalls)
	if err := c.db.UpsertToolCalls(ctx, calls); err != nil {
		log.Printf("tool calls: recording %s's calls from its snapshot: %v", agent.ExecutionID, err)
	}
}

// Detach forgets an execution whose stream is no longer followed; what it
// recorded stays, and an Attach follows it again.
func (c *ToolCallCapture) Detach(executionID string) {
	c.mu.Lock()
	delete(c.attached, executionID)
	c.mu.Unlock()
}

func (c *ToolCallCapture) Observe(ctx context.Context, agent WatchedAgent, event chimera.EventEnvelope) {
	c.mu.Lock()
	state := c.attached[agent.ExecutionID]
	if state == nil || !state.on {
		c.mu.Unlock()
		return
	}
	gap := event.EventID != "" && eventGap(state.last, event.EventID)
	if event.EventID != "" {
		state.last = event.EventID
	}
	first := !state.noted && event.EventID != ""
	if first {
		state.noted = true
	}
	c.mu.Unlock()

	// The event was read: what it says is recorded even if the watch is
	// stopping meanwhile.
	ctx = context.WithoutCancel(ctx)
	if gap {
		if err := c.db.MarkToolCapturePartial(ctx, agent.ExecutionID, store.ToolCaptureRingOverflow); err != nil {
			log.Printf("tool calls: marking %s partial: %v", agent.ExecutionID, err)
		}
	}
	if call := eventToolCall(agent.ExecutionID, event); call != nil {
		if err := c.db.RecordToolCallEvent(ctx, *call, event.EventID); err != nil {
			log.Printf("tool calls: recording %s's call %s: %v", agent.ExecutionID, call.CallID, err)
		}
		return
	}
	if first {
		if err := c.db.NoteToolCaptureEvent(ctx, agent.ExecutionID, event.EventID); err != nil {
			log.Printf("tool calls: noting %s's first event: %v", agent.ExecutionID, err)
		}
	}
}

// eventSequence splits an event ID of the form <prefix>-<n> (a Legato
// bridge's replay ring) into its prefix and number; ok is false for any
// other form (Chimera's ULIDs), whose order the ID does not tell.
func eventSequence(id string) (prefix string, n int64, ok bool) {
	cut := strings.LastIndexByte(id, '-')
	if cut <= 0 {
		return "", 0, false
	}
	n, err := strconv.ParseInt(id[cut+1:], 10, 64)
	if err != nil || n <= 0 {
		return "", 0, false
	}
	return id[:cut], n, true
}

// eventBefore is whether event a comes before event b of the same ring.
func eventBefore(a, b string) bool {
	pa, na, okA := eventSequence(a)
	pb, nb, okB := eventSequence(b)
	return okA && okB && pa == pb && na < nb
}

// eventGap is whether events were lost between last and next of one ring:
// next is not the one after last. A new prefix is a new ring (the bridge
// started again), whose events the snapshot read at attach accounts for.
func eventGap(last, next string) bool {
	pl, nl, okL := eventSequence(last)
	pn, nn, okN := eventSequence(next)
	return okL && okN && pl == pn && nn > nl+1
}

// NormalizeToolName is a tool's name as the eval engine reads it, the same
// for every agent tool: lower case, and an MCP tool's mcp__<server>__<tool>
// as <server>/<tool>, with its server. Legato's own server is legato
// whatever name the tool host gave it (legatoServer), so legato/report_stage
// names the same tool on every agent tool.
func NormalizeToolName(raw string) (name, mcpServer string) {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if rest, ok := strings.CutPrefix(lower, "mcp__"); ok {
		if server, tool, ok := strings.Cut(rest, "__"); ok && server != "" && tool != "" {
			if legatoServer(server) {
				server = "legato"
			}
			return server + "/" + tool, server
		}
	}
	return lower, ""
}

// CanonicalToolName is a stored normalized name as NormalizeToolName gives
// it now: a row captured or imported before Legato's server was named
// legato reads as legato/<tool> (LEG-935).
func CanonicalToolName(name string) string {
	if server, tool, ok := strings.Cut(name, "/"); ok && legatoServer(server) {
		return "legato/" + tool
	}
	return name
}

// legatoServer says whether an MCP server name is Legato's own: legato, or
// legato after a separator, as a tool host names a server a plugin brings
// (plugin_<plugin>_legato).
func legatoServer(server string) bool {
	rest, ok := strings.CutSuffix(server, "legato")
	if !ok {
		return false
	}
	if rest == "" {
		return true
	}
	c := rest[len(rest)-1]
	return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9')
}

// fileTools are the normalized names of the tools whose call is about one
// file: only theirs keep a path.
var fileTools = map[string]bool{"read": true, "write": true, "edit": true, "multiedit": true, "notebookedit": true}

// ToolCallPath is the file a call of a file tool names, nil for any other
// tool or a call that names none.
func ToolCallPath(name string, args json.RawMessage) *string {
	if !fileTools[name] || len(args) == 0 {
		return nil
	}
	var fields map[string]any
	if json.Unmarshal(args, &fields) != nil {
		return nil
	}
	for _, key := range []string{"path", "file_path", "notebook_path"} {
		if path, _ := fields[key].(string); path != "" {
			return &path
		}
	}
	return nil
}

// ToolCallArgsDigest is the hash and size of a call's arguments, in a
// canonical JSON form (keys sorted), so the same arguments hash the same
// whatever their order. Arguments are never kept as text. Nil for a call
// whose arguments are not known.
func ToolCallArgsDigest(args json.RawMessage) (*string, *int64) {
	trimmed := strings.TrimSpace(string(args))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	var value any
	if json.Unmarshal(args, &value) != nil {
		return nil, nil
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return nil, nil
	}
	sum := sha256.Sum256(canonical)
	hash := "sha256:" + hex.EncodeToString(sum[:])
	size := int64(len(canonical))
	return &hash, &size
}

// resultOutcome reads whether a call's result says it failed: an error, or
// a command's non-zero exit code.
func resultOutcome(result json.RawMessage) string {
	var fields map[string]any
	if json.Unmarshal(result, &fields) != nil || fields == nil {
		return store.ToolCallOK
	}
	if failed, _ := fields["isError"].(bool); failed {
		return store.ToolCallError
	}
	if message, ok := fields["error"]; ok && message != nil && message != "" && message != false {
		return store.ToolCallError
	}
	for _, key := range []string{"exit_code", "exitCode"} {
		if code, ok := fields[key].(float64); ok && code != 0 {
			return store.ToolCallError
		}
	}
	return store.ToolCallOK
}

// nativeToolEvent is what a native event says of a tool call.
type nativeToolEvent struct {
	Type       string          `json:"type"`
	CallID     string          `json:"callId"`
	Name       string          `json:"name"`
	RawName    string          `json:"rawName"`
	Args       json.RawMessage `json:"args"`
	Result     json.RawMessage `json:"result"`
	SubagentID string          `json:"subagentId"`
	Event      json.RawMessage `json:"event"`
	TS         int64           `json:"ts"`
}

// eventToolCall is what one native event says of a call, nil for an event
// about none.
func eventToolCall(executionID string, event chimera.EventEnvelope) *store.AgentToolCall {
	var parsed nativeToolEvent
	if json.Unmarshal(event.Data, &parsed) != nil {
		return nil
	}
	at := event.Timestamp
	if at == 0 {
		at = parsed.TS
	}
	subagent := ""
	if parsed.Type == "subagent_event" {
		subagent = parsed.SubagentID
		inner := parsed
		parsed = nativeToolEvent{}
		if json.Unmarshal(inner.Event, &parsed) != nil {
			return nil
		}
		if parsed.TS != 0 {
			at = parsed.TS
		}
	}
	return toolCallOf(executionID, subagent, parsed, at)
}

func toolCallOf(executionID, subagent string, event nativeToolEvent, at int64) *store.AgentToolCall {
	if event.CallID == "" {
		return nil
	}
	call := &store.AgentToolCall{ExecutionID: executionID, CallID: event.CallID, Subagent: subagent, Source: store.ToolCallSourceNative}
	var when *int64
	if at > 0 {
		when = &at
	}
	switch event.Type {
	case "tool_call_start":
		setToolCallName(call, event.Name, event.RawName, event.Args)
		call.StartedMs, call.Outcome = when, store.ToolCallRunning
	case "tool_call_result":
		call.EndedMs, call.Outcome = when, resultOutcome(event.Result)
	case "tool_call_error":
		call.EndedMs, call.Outcome = when, store.ToolCallError
	default:
		return nil
	}
	return call
}

// setToolCallName names a call: its raw name is the agent tool's own (a
// bridge that renames a call for the panel sends it as rawName), and its
// normalized name comes from the name on the stream, which a bridge maps to
// the shared vocabulary (bash, edit, spawn_agent).
func setToolCallName(call *store.AgentToolCall, name, raw string, args json.RawMessage) {
	if raw == "" {
		raw = name
	}
	call.RawName = raw
	call.Name, call.MCPServer = NormalizeToolName(name)
	call.ArgsHash, call.ArgsSize = ToolCallArgsDigest(args)
	call.Path = ToolCallPath(call.Name, args)
}

// capturedSnapshotCall is a call as a native snapshot holds it (Chimera's and
// the Claude Code bridge's toolCalls).
type capturedSnapshotCall struct {
	CallID    string          `json:"callId"`
	Name      string          `json:"name"`
	RawName   string          `json:"rawName"`
	Args      json.RawMessage `json:"args"`
	Result    json.RawMessage `json:"result"`
	Error     *string         `json:"error"`
	StartedAt int64           `json:"startedAt"`
	EndedAt   int64           `json:"endedAt"`
	Subagent  *struct {
		SubagentID string            `json:"subagentId"`
		Events     []json.RawMessage `json:"events"`
	} `json:"subagent"`
}

// snapshotToolCalls are the calls a snapshot holds, its sub-agents' calls
// (the events a bridge keeps of each) included.
func snapshotToolCalls(executionID string, raw json.RawMessage) []store.AgentToolCall {
	var records []capturedSnapshotCall
	if len(raw) == 0 || json.Unmarshal(raw, &records) != nil {
		return nil
	}
	var calls []store.AgentToolCall
	for _, record := range records {
		if record.CallID == "" {
			continue
		}
		call := store.AgentToolCall{ExecutionID: executionID, CallID: record.CallID, Source: store.ToolCallSourceNative}
		setToolCallName(&call, record.Name, record.RawName, record.Args)
		if record.StartedAt > 0 {
			started := record.StartedAt
			call.StartedMs = &started
		}
		switch {
		case record.Error != nil && *record.Error != "":
			call.Outcome = store.ToolCallError
		case len(record.Result) > 0 && string(record.Result) != "null":
			call.Outcome = resultOutcome(record.Result)
		case record.EndedAt > 0:
			call.Outcome = store.ToolCallUnknown
		default:
			call.Outcome = store.ToolCallRunning
		}
		if record.EndedAt > 0 && call.Outcome != store.ToolCallRunning {
			ended := record.EndedAt
			call.EndedMs = &ended
		}
		calls = append(calls, call)
		if record.Subagent == nil {
			continue
		}
		for _, inner := range record.Subagent.Events {
			var event nativeToolEvent
			if json.Unmarshal(inner, &event) != nil {
				continue
			}
			if sub := toolCallOf(executionID, record.Subagent.SubagentID, event, event.TS); sub != nil {
				calls = append(calls, *sub)
			}
		}
	}
	return calls
}

// followed is how many executions the capture holds a stream's state for.
func (c *ToolCallCapture) followed() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.attached)
}
