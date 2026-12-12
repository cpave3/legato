package acpbridge

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// updateHandlers fold one session/update variant each into the
// conversation. Variants not here are ignored, as ACP asks. Each runs with
// b.mu held.
var updateHandlers = map[string]func(b *Bridge, update sessionUpdate) []nativeEvent{
	"agent_message_chunk": func(b *Bridge, u sessionUpdate) []nativeEvent {
		out := b.session.promoteRunningExecutes(b.now().UnixMilli())
		out = append(out, b.session.settleReplayedUser()...)
		return append(out, b.session.chunk(itemAssistant, blockText(u.Content))...)
	},
	"agent_thought_chunk": func(b *Bridge, u sessionUpdate) []nativeEvent {
		out := b.session.promoteRunningExecutes(b.now().UnixMilli())
		out = append(out, b.session.settleReplayedUser()...)
		return append(out, b.session.chunk(itemReasoning, blockText(u.Content))...)
	},
	// The bridge is the session's only client, and shows what it sends as
	// it sends it. A user message is news only in a replayed history.
	"user_message_chunk": func(b *Bridge, u sessionUpdate) []nativeEvent {
		if !b.session.replaying {
			return nil
		}
		return b.session.replayedUser(blockText(u.Content))
	},
	"tool_call":                 (*Bridge).toolUpdate,
	"tool_call_update":          (*Bridge).toolUpdate,
	"plan":                      (*Bridge).planUpdate,
	"usage_update":              (*Bridge).usageUpdate,
	"current_mode_update":       (*Bridge).modeUpdate,
	"config_option_update":      (*Bridge).optionsUpdate,
	"available_commands_update": (*Bridge).commandsUpdate,
}

// sessionUpdate is one update: its variant, its content when it has one,
// and the whole of it for the variant's own fields.
type sessionUpdate struct {
	SessionUpdate string          `json:"sessionUpdate"`
	Content       json.RawMessage `json:"content"`
	raw           json.RawMessage
}

// applyUpdate folds one session/update into the conversation and returns the
// native events it makes. The caller holds b.mu.
func (b *Bridge) applyUpdate(raw json.RawMessage) []nativeEvent {
	var update sessionUpdate
	if json.Unmarshal(raw, &update) != nil {
		return nil
	}
	update.raw = raw
	handle, known := updateHandlers[update.SessionUpdate]
	if !known {
		return nil
	}
	return handle(b, update)
}

// opening closes the text a non-text update interrupts, and a replayed user
// message it follows.
func (s *session) opening() []nativeEvent {
	return append(s.closeOpen(), s.settleReplayedUser()...)
}

func (b *Bridge) toolUpdate(u sessionUpdate) []nativeEvent {
	var fields toolFields
	if json.Unmarshal(u.raw, &fields) != nil || fields.ToolCallID == "" {
		return nil
	}
	return append(b.session.opening(), b.session.applyToolUpdate(fields, b.now().UnixMilli())...)
}

func (b *Bridge) planUpdate(u sessionUpdate) []nativeEvent {
	var plan struct {
		Entries []planEntry `json:"entries"`
	}
	if json.Unmarshal(u.raw, &plan) != nil {
		return nil
	}
	return append(b.session.opening(), b.session.applyPlan(plan.Entries, b.now().UnixMilli())...)
}

func (b *Bridge) usageUpdate(u sessionUpdate) []nativeEvent {
	var usage struct {
		Used int `json:"used"`
		Size int `json:"size"`
	}
	if json.Unmarshal(u.raw, &usage) != nil {
		return nil
	}
	return b.session.applyUsage(usage.Used, usage.Size)
}

func (b *Bridge) modeUpdate(u sessionUpdate) []nativeEvent {
	var mode struct {
		CurrentModeID string `json:"currentModeId"`
	}
	if json.Unmarshal(u.raw, &mode) != nil || mode.CurrentModeID == "" || mode.CurrentModeID == b.session.modes.current {
		return nil
	}
	b.session.modes.current = mode.CurrentModeID
	return []nativeEvent{{"type": "mode_changed", "mode": mode.CurrentModeID}}
}

func (b *Bridge) optionsUpdate(u sessionUpdate) []nativeEvent {
	var options struct {
		ConfigOptions []configOption `json:"configOptions"`
	}
	if json.Unmarshal(u.raw, &options) != nil || options.ConfigOptions == nil {
		return nil
	}
	return b.applyOptions(options.ConfigOptions)
}

func (b *Bridge) commandsUpdate(u sessionUpdate) []nativeEvent {
	var commands struct {
		AvailableCommands []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"availableCommands"`
	}
	if json.Unmarshal(u.raw, &commands) != nil {
		return nil
	}
	b.commands = b.commands[:0]
	for _, command := range commands.AvailableCommands {
		if command.Name != "" {
			b.commands = append(b.commands, commandInfo{Name: command.Name, Description: command.Description, Source: b.profile.Kind})
		}
	}
	return nil
}

// applyOptions takes the agent's config options as they now stand, and
// announces a change of model or of its settings. The caller holds b.mu.
func (b *Bridge) applyOptions(options []configOption) []nativeEvent {
	s := b.session
	before, beforeSettings := s.modelID(), s.settingsState(b.profile.ModelProvider).Effective[effortSetting]
	beforeModelChoices, beforeThoughtChoices := optionValues(s, categoryModel), optionValues(s, categoryThought)
	s.options = options
	switch {
	case s.modelID() != before:
		return b.modelChanged()
	case s.settingsState(b.profile.ModelProvider).Effective[effortSetting] != beforeSettings,
		!slices.Equal(optionValues(s, categoryModel), beforeModelChoices),
		!slices.Equal(optionValues(s, categoryThought), beforeThoughtChoices):
		return []nativeEvent{b.settingsChanged()}
	}
	return nil
}

func optionValues(s *session, category string) []string {
	option, ok := s.option(category)
	if !ok {
		return nil
	}
	return option.values()
}

func (b *Bridge) modelChanged() []nativeEvent {
	return []nativeEvent{{"type": "model_changed", "to": b.session.modelRef(b.profile.ModelProvider)}, b.settingsChanged()}
}

func (b *Bridge) settingsChanged() nativeEvent {
	return nativeEvent{"type": "model_settings_changed", "settingsState": b.session.settingsState(b.profile.ModelProvider)}
}

// blockText is the text of a content block; other blocks (images, links)
// are not shown.
func blockText(raw json.RawMessage) string {
	var block contentBlock
	if json.Unmarshal(raw, &block) != nil || block.Type != "text" {
		return ""
	}
	return block.Text
}

// applyToolUpdate folds a tool_call or tool_call_update in: a subagent's
// call into its subagent, any other into the conversation.
func (s *session) applyToolUpdate(fields toolFields, now int64) []nativeEvent {
	if _, known := s.byID[fields.ToolCallID]; !known {
		if record := s.subagentOf(fields); record != nil {
			return s.applySubagentTool(record, fields, now)
		}
	}
	return s.applyTool(fields, now)
}

// openTool adds a call the bridge has not seen, as it is described, and
// the subagent it starts, if it starts one.
func (s *session) openTool(fields toolFields, now int64) (int, []nativeEvent) {
	call := &toolCall{callID: fields.ToolCallID, startedAt: now}
	call.acp.merge(fields)
	call.name, call.args, call.summary = call.acp.native(s.mcpServers...)
	index := s.add(item{kind: itemTool, id: fields.ToolCallID, tool: call, settled: true})
	out := []nativeEvent{{
		"type": "tool_call_start", "callId": call.callID, "name": call.name, "args": call.args,
		"display": map[string]any{"summary": call.summary},
	}}
	if call.name == nativeSpawnAgent {
		out = append(out, s.spawnSubagent(call, now)...)
	}
	return index, out
}

// applyTool folds a tool_call or tool_call_update into the conversation.
// A call the bridge has not seen opens as it is described; once it is over,
// its result is reported, and any request still open on it was answered.
func (s *session) applyTool(fields toolFields, now int64) []nativeEvent {
	index, known := s.byID[fields.ToolCallID]
	var out []nativeEvent
	if !known || s.items[index].tool == nil {
		index, out = s.openTool(fields, now)
	} else {
		call := s.items[index].tool
		call.acp.merge(fields)
		if call.result == nil {
			// What the call is grows as it is drafted; the panel reads it
			// from the snapshot.
			_, call.args, call.summary = call.acp.native(s.mcpServers...)
		}
	}
	call := s.items[index].tool
	if !call.acp.settled() {
		if call.result == nil && call.name == nativeBash && call.acp.isBackground() && !s.hasPendingForCall(call.callID) {
			out = append(out, s.promoteShell(call, now)...)
		}
		return out
	}
	if call.result != nil {
		return append(out, s.finishShell(call, now)...)
	}
	call.result = call.acp.result()
	call.endedAt = now
	out = append(out, s.expireRequestsFor(call.callID)...)
	return append(out, nativeEvent{
		"type": "tool_call_result", "callId": call.callID, "result": call.result,
		"display": map[string]any{"summary": call.summary},
	})
}

// expireRequestsFor closes the requests open on one tool call: it is over,
// so the agent no longer waits on them.
func (s *session) expireRequestsFor(toolCallID string) []nativeEvent {
	var out []nativeEvent
	kept := s.pending[:0]
	for _, pending := range s.pending {
		if pending.toolCallID != "" && pending.toolCallID == toolCallID {
			out = append(out, pending.timeoutEvent())
			continue
		}
		kept = append(kept, pending)
	}
	s.pending = kept
	return out
}

type planEntry struct {
	Content  string `json:"content"`
	Priority string `json:"priority"`
	Status   string `json:"status"`
}

// applyPlan shows the agent's plan, which each update replaces whole, as a
// settled call named plan with the list as its output. A plan sent again
// unchanged is not shown twice.
func (s *session) applyPlan(entries []planEntry, now int64) []nativeEvent {
	var text strings.Builder
	done := 0
	for _, entry := range entries {
		mark := "[ ]"
		switch entry.Status {
		case "completed":
			mark = "[x]"
			done++
		case "in_progress":
			mark = "[~]"
		}
		text.WriteString("- " + mark + " " + entry.Content + "\n")
	}
	rendered := strings.TrimRight(text.String(), "\n")
	if rendered == s.plan {
		return nil
	}
	s.plan = rendered
	s.planSeq++
	id := "plan-" + strconv.Itoa(s.planSeq)
	summary := "Plan: " + strconv.Itoa(done) + " of " + strconv.Itoa(len(entries)) + " done"
	args := map[string]any{"entries": entries}
	result := map[string]any{"output": rendered}
	s.add(item{kind: itemTool, id: id, settled: true, tool: &toolCall{
		callID: id, name: "plan", args: args, summary: summary, result: result, startedAt: now, endedAt: now,
	}})
	return []nativeEvent{
		{"type": "tool_call_start", "callId": id, "name": "plan", "args": args, "display": map[string]any{"summary": summary}},
		{"type": "tool_call_result", "callId": id, "result": result, "display": map[string]any{"summary": summary}},
	}
}
