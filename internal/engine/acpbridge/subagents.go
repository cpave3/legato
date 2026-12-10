package acpbridge

import (
	"path/filepath"
	"strings"

	"github.com/cpave3/legato/internal/leaf/toolsummary"
)

// Subagents, as Antigravity reports them over ACP (agy 1.5.27, captured for
// LEG-1053 in testdata/agy-subagents-*.ndjson):
//
//   - The agent starts one with its own tool call, invoke_subagent (Role,
//     TypeName, Prompt). The call is answered as soon as the subagent is
//     launched: it always runs in the background. Nothing in the answer names
//     the subagent.
//   - There is no session of the subagent's own. Its tool calls arrive on the
//     agent's session as tool_call and tool_call_update, with a toolCallId of
//     "<the subagent's conversation ID>:<its own call ID>", and its permission
//     requests as the agent's are, with that ID. Its words and thoughts are not
//     sent.
//   - Nothing says that it ended. agy holds the turn that started it open
//     until it ends (changelog: "the turn now stays open across background
//     wake-ups until that work finishes"), and cancelling the turn or closing
//     the session stops it.
//
// So a subagent is known by the call that started it, which names it here. A
// conversation ID first seen is a subagent's that has made no call yet: the
// only one whose prompt names what the call runs or touches, else the one
// started longest ago (agy starts them one by one, but their first calls can
// come in the same millisecond, in either order). A subagent's end is its
// turn's end.

// subagentTool is Antigravity's tool that starts a subagent.
const subagentTool = "invoke_subagent"

// nativeSpawnAgent is the panel's subagent card.
const nativeSpawnAgent = "spawn_agent"

// subagentEventLimit bounds the events kept for each subagent: enough for a
// panel that loads later to show what it did lately.
const subagentEventLimit = 200

// Subagent is a subagent the agent started that still runs, for the host
// to list beside the agent.
type Subagent struct {
	// ID is the tool call that started it.
	ID string
	// Label is its role, as the agent named it.
	Label string
	// State is ActivityWorking, or ActivityWaiting while a request of its own
	// waits on the person.
	State string
}

// subagentRecord is what a subagent did, kept on the call that started it.
type subagentRecord struct {
	id      string
	purpose string
	// prompt is what the agent asked of it.
	prompt string
	// conversation is the subagent's own conversation ID, once a call of its
	// own has named it.
	conversation string
	status       string
	reason       string
	startedAt    int64
	endedAt      int64
	// events are its own native events, as sent wrapped in subagent_event,
	// newest last.
	events []nativeEvent
	// calls are its tool calls, by the agent's ID for them.
	calls map[string]*toolCall
}

// subagentArgs is how the panel's subagent card reads an invoke_subagent call.
func subagentArgs(input map[string]any) (map[string]any, string) {
	role, _ := input["Role"].(string)
	args := map[string]any{"purpose": role, "background": true}
	if prompt, _ := input["Prompt"].(string); prompt != "" {
		args["prompt"] = prompt
	}
	if kind, _ := input["TypeName"].(string); kind != "" {
		args["agent"] = kind
	}
	return args, role
}

// spawnSubagent records the subagent a new invoke_subagent call starts.
func (s *session) spawnSubagent(call *toolCall, now int64) []nativeEvent {
	purpose, _ := call.args["purpose"].(string)
	prompt, _ := call.args["prompt"].(string)
	record := &subagentRecord{id: call.callID, purpose: purpose, prompt: prompt, status: "running", startedAt: now, calls: map[string]*toolCall{}}
	call.subagent = record
	s.subagents = append(s.subagents, record)
	return []nativeEvent{{
		"type": "subagent_spawned", "parentCallId": call.callID,
		"subagentId": record.id, "purpose": purpose, "startedAt": now,
	}}
}

// subagentOf is the subagent a tool call with an ID of the form
// "<conversation>:<call>" belongs to, binding a conversation first seen to a
// subagent that has made no call (see the top of this file). nil for a call
// of no subagent Legato knows.
func (s *session) subagentOf(fields toolFields) *subagentRecord {
	conversation, _, found := strings.Cut(fields.ToolCallID, ":")
	if !found || conversation == "" {
		return nil
	}
	var waiting []*subagentRecord
	for _, record := range s.subagents {
		if record.conversation == conversation {
			return record
		}
		if record.conversation == "" && record.status == "running" {
			waiting = append(waiting, record)
		}
	}
	if len(waiting) == 0 {
		return nil
	}
	chosen := waiting[0]
	if len(waiting) > 1 {
		var call acpTool
		call.merge(fields)
		var named []*subagentRecord
		for _, record := range waiting {
			if record.asked(call) {
				named = append(named, record)
			}
		}
		if len(named) == 1 {
			chosen = named[0]
		}
	}
	chosen.conversation = conversation
	return chosen
}

// asked says the subagent's prompt names what a call runs or touches: a
// span of it in backticks that the call's command or path holds, or the
// name of the call's file.
func (r *subagentRecord) asked(call acpTool) bool {
	command, path := "", call.path()
	if call.Kind == "execute" {
		command = call.command()
	}
	if name := filepath.Base(path); path != "" && len(name) > 2 && strings.Contains(r.prompt, name) {
		return true
	}
	quoted := strings.Split(r.prompt, "`")
	for index := 1; index < len(quoted); index += 2 {
		span := strings.TrimSpace(quoted[index])
		if span != "" && (strings.Contains(command, span) || strings.Contains(path, span)) {
			return true
		}
	}
	return false
}

// applySubagentTool shows a subagent's tool call as its activity, under the
// call that started it: it never joins the agent's conversation.
func (s *session) applySubagentTool(record *subagentRecord, fields toolFields, now int64) []nativeEvent {
	wrap := func(inner nativeEvent) nativeEvent {
		record.events = append(record.events, inner)
		if over := len(record.events) - subagentEventLimit; over > 0 {
			record.events = append([]nativeEvent(nil), record.events[over:]...)
		}
		return nativeEvent{"type": "subagent_event", "subagentId": record.id, "event": inner}
	}
	var out []nativeEvent
	call := record.calls[fields.ToolCallID]
	if call == nil {
		call = &toolCall{callID: fields.ToolCallID, startedAt: now}
		call.acp.merge(fields)
		call.name, call.args, call.summary = call.acp.native(s.mcpServers...)
		record.calls[fields.ToolCallID] = call
		start := nativeEvent{"type": "tool_call_start", "callId": call.callID, "name": call.name, "display": map[string]any{"summary": call.summary}}
		// A change names its files, and nothing of what it wrote, so Legato
		// can count it as evidence of work in the folder.
		if call.name == nativePatch {
			start["args"] = map[string]any{"changes": changedPaths(call.args)}
		}
		out = append(out, wrap(start))
	} else {
		call.acp.merge(fields)
	}
	if !call.acp.settled() || call.result != nil {
		return out
	}
	call.result = call.acp.result()
	call.endedAt = now
	out = append(out, s.expireRequestsFor(call.callID)...)
	if call.acp.Status == "failed" {
		failure := firstNonEmpty(call.acp.text(), rawText(call.acp.RawOutput), "The call failed.")
		return append(out, wrap(nativeEvent{"type": "tool_call_error", "callId": call.callID, "error": toolsummary.Truncate(toolsummary.FirstLine(failure), 200)}))
	}
	return append(out, wrap(nativeEvent{"type": "tool_call_result", "callId": call.callID, "display": map[string]any{"summary": call.summary}}))
}

// changedPaths are the paths of a patch call's changes, without their text.
func changedPaths(args map[string]any) []map[string]any {
	changes, _ := args["changes"].([]map[string]any)
	out := make([]map[string]any, 0, len(changes))
	for _, change := range changes {
		path, _ := change["path"].(string)
		out = append(out, map[string]any{"path": path})
	}
	return out
}

// endSubagents ends the subagents that run, as their turn ended: "stop" for
// a turn that ended cleanly (agy holds it open until they finish), its
// reason otherwise, since agy stops them with it.
func (s *session) endSubagents(reason string, now int64) []nativeEvent {
	var out []nativeEvent
	for _, record := range s.subagents {
		if record.status != "running" {
			continue
		}
		record.reason = reason
		switch reason {
		case "stop":
			record.status = "finished"
		case "interrupted":
			record.status = "interrupted"
		default:
			record.status = "error"
		}
		record.endedAt = now
		out = append(out, nativeEvent{"type": "subagent_finished", "subagentId": record.id, "reason": reason, "endedAt": now})
	}
	return out
}

// runningSubagents are the subagents that run, oldest first.
func (s *session) runningSubagents() []Subagent {
	var out []Subagent
	for _, record := range s.subagents {
		if record.status != "running" {
			continue
		}
		state := ActivityWorking
		for _, pending := range s.pending {
			if pending.toolCallID != "" && record.calls[pending.toolCallID] != nil {
				state = ActivityWaiting
			}
		}
		out = append(out, Subagent{ID: record.id, Label: record.purpose, State: state})
	}
	return out
}

// snapshotSubagent is a subagent as a snapshot carries it: its events are
// the ones subagent_event carried, for the panel to replay.
type snapshotSubagent struct {
	SubagentID string        `json:"subagentId"`
	Purpose    string        `json:"purpose"`
	Status     string        `json:"status"`
	Reason     string        `json:"reason,omitempty"`
	StartedAt  int64         `json:"startedAt,omitempty"`
	EndedAt    int64         `json:"endedAt,omitempty"`
	Events     []nativeEvent `json:"events"`
}

func (r *subagentRecord) snapshot() *snapshotSubagent {
	if r == nil {
		return nil
	}
	return &snapshotSubagent{
		SubagentID: r.id, Purpose: r.purpose, Status: r.status, Reason: r.reason,
		StartedAt: r.startedAt, EndedAt: r.endedAt, Events: append([]nativeEvent{}, r.events...),
	}
}
