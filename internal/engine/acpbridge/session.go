package acpbridge

import (
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/leaf/subagentview"
)

type itemKind int

const (
	itemUser itemKind = iota
	itemAssistant
	itemTool
	itemReasoning
)

// item is one entry of the conversation as the panel shows it.
type item struct {
	kind itemKind
	id   string
	text string
	// settled is false for text still streaming: it is not final.
	settled bool
	tool    *toolCall
}

type toolCall struct {
	callID    string
	name      string
	args      map[string]any
	summary   string
	result    map[string]any
	startedAt int64
	endedAt   int64
	// acp is the call as the agent has described it so far.
	acp acpTool
	// subagent is the subagent the call started, if it started one.
	subagent *subagentRecord
}

type contextUsage struct {
	tokens *int
	window int
}

// session is the conversation state of one ACP session, kept in the shape the
// native panel reads.
type session struct {
	// id is the agent's session ID, once session/new or session/load answered.
	id  string
	cwd string
	// prompts is how many session/prompt calls are unanswered: the turn runs
	// while any is.
	prompts int
	// replaying is set while session/load replays the history.
	replaying bool

	items []item
	byID  map[string]int
	// open is the item streaming text joins: an assistant reply or a thought.
	// A chunk of another kind, or anything else, closes it.
	open int
	// pending are the requests Legato has yet to answer, in the order raised.
	pending []request
	// expired are requests closed unanswered, for the agent to be told.
	expired []request
	context contextUsage
	// appended is context added from Legato for the next message to carry.
	appended []string
	// held are messages waiting to be sent: before the session exists, or
	// during a turn when the agent cannot take one.
	held []string
	// plan is the agent's plan as last sent, to tell an update from a repeat.
	plan    string
	planSeq int
	// modes and options are what the agent offers to change (slice 4).
	modes   modeState
	options []configOption
	// mcpServers are the names of configured MCP servers, used to split
	// single-underscore tool names such as mcp_my_server_tool.
	mcpServers []string
	// shells are execute calls promoted to background shells.
	shells []*shellRecord
	// subagents are the subagents the agent started, oldest first.
	subagents []*subagentRecord
	// stops counts ended turns, to name each item uniquely.
	turns int
	seq   int
}

func newSession(cwd string, mcpServers ...string) *session {
	return &session{cwd: cwd, mcpServers: mcpServers, byID: map[string]int{}, open: -1}
}

func (s *session) busy() bool { return s.prompts > 0 }

func (s *session) add(entry item) int {
	s.items = append(s.items, entry)
	s.byID[entry.id] = len(s.items) - 1
	return len(s.items) - 1
}

// nextID names an item the agent gave no ID of its own.
func (s *session) nextID(prefix string) string {
	s.seq++
	return prefix + "-" + strconv.Itoa(s.seq)
}

// closeOpen settles the reply or thought streaming text joins, so the next
// chunk opens a new one.
func (s *session) closeOpen() []nativeEvent {
	if s.open < 0 {
		return nil
	}
	entry := &s.items[s.open]
	s.open = -1
	if entry.settled {
		return nil
	}
	entry.settled = true
	text := entry.text
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if entry.kind == itemReasoning {
		return []nativeEvent{{"type": "reasoning_text_done", "id": entry.id, "text": strings.TrimSpace(text)}}
	}
	return []nativeEvent{{"type": "assistant_text_done", "id": entry.id, "text": text}}
}

// chunk adds streamed text to the open reply or thought of that kind, opening
// one when there is none.
func (s *session) chunk(kind itemKind, text string) []nativeEvent {
	if text == "" {
		return nil
	}
	var out []nativeEvent
	if s.open >= 0 && s.items[s.open].kind != kind {
		out = s.closeOpen()
	}
	if s.open < 0 {
		prefix := "reply"
		if kind == itemReasoning {
			prefix = "thought"
		}
		s.open = s.add(item{kind: kind, id: s.nextID(prefix)})
	}
	entry := &s.items[s.open]
	entry.text += text
	eventType := "assistant_text_delta"
	if kind == itemReasoning {
		eventType = "reasoning_text_delta"
	}
	return append(out, nativeEvent{"type": eventType, "id": entry.id, "delta": text})
}

// userMessage shows a message the person, or Legato, sent.
func (s *session) userMessage(text string) []nativeEvent {
	out := s.closeOpen()
	s.add(item{kind: itemUser, id: s.nextID("user"), text: text, settled: true})
	return append(out, nativeEvent{"type": "user_message", "content": text})
}

// replayedUser adds a chunk of a user message the agent replays from its
// history: consecutive chunks are one message.
func (s *session) replayedUser(text string) []nativeEvent {
	if text == "" {
		return nil
	}
	last := len(s.items) - 1
	if s.open < 0 && last >= 0 && s.items[last].kind == itemUser && !s.items[last].settled {
		s.items[last].text += text
		return nil
	}
	out := s.closeOpen()
	s.add(item{kind: itemUser, id: s.nextID("user"), text: text})
	return out
}

// settleReplayedUser announces a replayed user message once it is whole.
func (s *session) settleReplayedUser() []nativeEvent {
	last := len(s.items) - 1
	if last < 0 || s.items[last].kind != itemUser || s.items[last].settled {
		return nil
	}
	s.items[last].settled = true
	return []nativeEvent{{"type": "user_message", "content": s.items[last].text}}
}

// lastReply is the text of the current turn's last reply, "" when it has
// none since the last user message.
func (s *session) lastReply() string {
	for index := len(s.items) - 1; index >= 0; index-- {
		switch s.items[index].kind {
		case itemUser:
			return ""
		case itemAssistant:
			return s.items[index].text
		}
	}
	return ""
}

func (s *session) startTurn() []nativeEvent {
	s.prompts++
	if s.prompts > 1 {
		return nil
	}
	return []nativeEvent{{"type": "session_started"}}
}

// finishTurn ends the turn: the last prompt was answered. Requests nobody
// answered went with it.
func (s *session) finishTurn(reason, failure string, now int64) []nativeEvent {
	s.prompts = 0
	s.turns++
	out := s.closeOpen()
	out = append(out, s.settleReplayedUser()...)
	out = append(out, s.expireRequests()...)
	out = append(out, s.endSubagents(reason, now)...)
	for index := range s.items {
		s.items[index].settled = true
	}
	if failure != "" {
		out = append(out, nativeEvent{"type": "error", "error": failure})
	}
	return append(out, nativeEvent{"type": "run_finished", "reason": reason})
}

func (s *session) applyUsage(used, size int) []nativeEvent {
	if size <= 0 {
		return nil
	}
	s.context = contextUsage{tokens: &used, window: size}
	return []nativeEvent{{"type": "usage_updated", "contextWindow": size, "usedContextTokens": used}}
}

func (s *session) status() string {
	for _, pending := range s.pending {
		if pending.questions == nil {
			return "waiting_for_permission"
		}
	}
	if len(s.pending) > 0 {
		return "waiting_for_input"
	}
	if s.busy() {
		return "running"
	}
	return "idle"
}

type snapshotPart struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type snapshotMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type snapshotToolCall struct {
	CallID    string             `json:"callId"`
	Name      string             `json:"name"`
	Args      map[string]any     `json:"args"`
	Result    map[string]any     `json:"result,omitempty"`
	StartedAt int64              `json:"startedAt,omitempty"`
	EndedAt   int64              `json:"endedAt,omitempty"`
	Display   snapshotDisplay    `json:"display"`
	Subagent  *subagentview.View `json:"subagent,omitempty"`
}

type snapshotDisplay struct {
	Summary string `json:"summary,omitempty"`
}

type snapshotModel struct {
	ProviderID       string            `json:"providerId"`
	ModelID          string            `json:"modelId"`
	Settings         map[string]any    `json:"settings"`
	SettingsDefaults map[string]any    `json:"settingsDefaults"`
	Capabilities     modelCapabilities `json:"capabilities"`
}

// sessionSnapshot is GET /v1/sessions/:id as the native panel hydrates from it.
type sessionSnapshot struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	CWD       string             `json:"cwd"`
	Model     snapshotModel      `json:"model"`
	Mode      string             `json:"mode"`
	Status    string             `json:"status"`
	Messages  []snapshotMessage  `json:"messages"`
	ToolCalls []snapshotToolCall `json:"toolCalls"`
	// ModelSettingsOverrides holds what was chosen in Legato, by model ref.
	ModelSettingsOverrides map[string]map[string]any `json:"modelSettingsOverrides"`
	// Both lists are always present: the panel reads an absent list as
	// "unknown" and keeps showing requests that were since answered. They
	// are what a Legato that restarted shows again (LEG-875).
	PendingPermissions []snapshotPermission `json:"pendingPermissions"`
	PendingQuestions   []snapshotQuestion   `json:"pendingQuestions"`
	BackgroundShells   []snapshotShell      `json:"backgroundShells"`
	ContextWindow      int                  `json:"contextWindow,omitempty"`
	UsedContextTokens  *int                 `json:"usedContextTokens,omitempty"`
}

func (s *session) snapshot(taskID, provider string) sessionSnapshot {
	// The native panel drops a leading user message, which for Chimera is the
	// launch prompt. An empty system entry holds that slot, so every prompt
	// shows, the launch prompt included.
	messages := []snapshotMessage{{Role: "system", Content: ""}}
	toolCalls := []snapshotToolCall{}
	// The panel pairs each assistant message with the next tool calls of the
	// flat list by counting its "tool-call" parts, so a call joins the
	// assistant message it follows and opens one of its own otherwise.
	var open []snapshotPart
	flush := func() {
		if open != nil {
			messages = append(messages, snapshotMessage{Role: "assistant", Content: open})
			open = nil
		}
	}
	for _, entry := range s.items {
		switch entry.kind {
		case itemUser:
			if !entry.settled {
				continue
			}
			flush()
			messages = append(messages, snapshotMessage{Role: "user", Content: entry.text})
		case itemAssistant:
			// Text still streaming reaches the panel as events, and would
			// otherwise show twice.
			if !entry.settled || strings.TrimSpace(entry.text) == "" {
				continue
			}
			if len(open) != 1 || open[0].Type != "reasoning" {
				flush()
			}
			open = append(open, snapshotPart{Type: "text", Text: entry.text})
		case itemReasoning:
			text := strings.TrimSpace(entry.text)
			if !entry.settled || text == "" {
				continue
			}
			flush()
			open = []snapshotPart{{Type: "reasoning", Text: text}}
		case itemTool:
			open = append(open, snapshotPart{Type: "tool-call"})
			toolCalls = append(toolCalls, snapshotToolCall{
				CallID: entry.tool.callID, Name: entry.tool.name, Args: entry.tool.args,
				Result: entry.tool.result, StartedAt: entry.tool.startedAt, EndedAt: entry.tool.endedAt,
				Display: snapshotDisplay{Summary: entry.tool.summary}, Subagent: entry.tool.subagent.snapshot(),
			})
		}
	}
	flush()
	permissions, questions := s.pendingSnapshot()
	settings := s.settingsState(provider)
	return sessionSnapshot{
		ID:   taskID,
		Name: taskID,
		CWD:  s.cwd,
		Model: snapshotModel{
			ProviderID: provider, ModelID: s.modelID(),
			Settings: settings.Effective, SettingsDefaults: settings.Defaults, Capabilities: settings.Capabilities,
		},
		Mode:                   s.modes.current,
		Status:                 s.status(),
		Messages:               messages,
		ToolCalls:              toolCalls,
		ModelSettingsOverrides: map[string]map[string]any{settings.Model: settings.Overrides},
		PendingPermissions:     permissions,
		PendingQuestions:       questions,
		BackgroundShells:       s.shellsSnapshot(),
		ContextWindow:          s.context.window,
		UsedContextTokens:      s.context.tokens,
	}
}
