package pibridge

import (
	"encoding/json"
	"strconv"
	"strings"
)

type itemKind int

const (
	itemUser itemKind = iota
	itemAssistant
	itemTool
	itemReasoning
)

type item struct {
	kind    itemKind
	id      string
	text    string
	settled bool
	tool    *toolCall
}

type toolCall struct {
	callID    string
	rawName   string
	name      string
	args      map[string]any
	summary   string
	result    map[string]any
	startedAt int64
	endedAt   int64
}

type contextUsage struct {
	tokens *int
	window int
}

type commandInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body"`
	Path        string `json:"path"`
	Source      string `json:"source"`
}

type skillInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
}

// session holds the conversation state of one Pi RPC session in the shape the
// native panel hydrates from.
type session struct {
	id          string
	sessionFile string
	cwd         string

	running    bool
	compacting bool

	model          piModel
	models         []piModel
	thinkingLevel  string
	thinkingLevels []string

	items      []item
	byID       map[string]int
	openBlocks map[int]int // Pi assistant contentIndex -> index into items
	pending    []uiRequest
	context    contextUsage
	appended   []string
	held       []string
	// streamed says the current assistant message streamed its content as
	// message_update blocks; a message_end that saw none emits the
	// message's content blocks itself, and one that saw any does not.
	streamed bool
	// sentUsers tracks prompts already added by deliver() so Pi's own echoed
	// message_start(role=user) does not duplicate them.
	sentUsers []string

	// lastErr records an assistant stopReason=="error" message within the turn.
	lastErr string

	commands []commandInfo
	skills   []skillInfo
	seq      int
}

func newSession(cwd string) *session {
	return &session{
		cwd:        cwd,
		byID:       map[string]int{},
		openBlocks: map[int]int{},
	}
}

func (s *session) busy() bool { return s.running || s.compacting }

func (s *session) add(entry item) int {
	s.items = append(s.items, entry)
	s.byID[entry.id] = len(s.items) - 1
	return len(s.items) - 1
}

func (s *session) nextID(prefix string) string {
	s.seq++
	return prefix + "-" + strconv.Itoa(s.seq)
}

func (s *session) startBlock(contentIndex int, kind itemKind) int {
	if idx, ok := s.openBlocks[contentIndex]; ok && idx >= 0 && idx < len(s.items) && !s.items[idx].settled {
		return idx
	}
	prefix := "reply"
	if kind == itemReasoning {
		prefix = "thought"
	}
	idx := s.add(item{kind: kind, id: s.nextID(prefix)})
	s.openBlocks[contentIndex] = idx
	return idx
}

func (s *session) deltaBlock(contentIndex int, kind itemKind, delta string) []nativeEvent {
	if delta == "" {
		return nil
	}
	idx := s.startBlock(contentIndex, kind)
	entry := &s.items[idx]
	entry.text += delta
	evType := "assistant_text_delta"
	if kind == itemReasoning {
		evType = "reasoning_text_delta"
	}
	return []nativeEvent{{"type": evType, "id": entry.id, "delta": delta}}
}

func (s *session) endBlock(contentIndex int, kind itemKind, authoritative string) []nativeEvent {
	idx, ok := s.openBlocks[contentIndex]
	if !ok {
		if strings.TrimSpace(authoritative) == "" {
			return nil
		}
		idx = s.startBlock(contentIndex, kind)
	}
	delete(s.openBlocks, contentIndex)
	entry := &s.items[idx]
	if entry.settled {
		return nil
	}
	if authoritative != "" {
		entry.text = authoritative
	}
	entry.settled = true
	if strings.TrimSpace(entry.text) == "" {
		return nil
	}
	if entry.kind == itemReasoning {
		return []nativeEvent{{"type": "reasoning_text_done", "id": entry.id, "text": strings.TrimSpace(entry.text)}}
	}
	return []nativeEvent{{"type": "assistant_text_done", "id": entry.id, "text": entry.text}}
}

func (s *session) closeOpenBlocks() []nativeEvent {
	if len(s.openBlocks) == 0 {
		return nil
	}
	var out []nativeEvent
	// Close in ascending item order so thoughts settle before text.
	indices := make([]int, 0, len(s.openBlocks))
	for k := range s.openBlocks {
		indices = append(indices, k)
	}
	for i := 0; i < len(indices); i++ {
		for j := i + 1; j < len(indices); j++ {
			if s.openBlocks[indices[j]] < s.openBlocks[indices[i]] {
				indices[i], indices[j] = indices[j], indices[i]
			}
		}
	}
	for _, contentIdx := range indices {
		idx := s.openBlocks[contentIdx]
		delete(s.openBlocks, contentIdx)
		entry := &s.items[idx]
		if entry.settled {
			continue
		}
		entry.settled = true
		if strings.TrimSpace(entry.text) == "" {
			continue
		}
		if entry.kind == itemReasoning {
			out = append(out, nativeEvent{"type": "reasoning_text_done", "id": entry.id, "text": strings.TrimSpace(entry.text)})
		} else {
			out = append(out, nativeEvent{"type": "assistant_text_done", "id": entry.id, "text": entry.text})
		}
	}
	return out
}

func (s *session) userMessage(text string, remember bool) []nativeEvent {
	out := s.closeOpenBlocks()
	s.add(item{kind: itemUser, id: s.nextID("user"), text: text, settled: true})
	if remember {
		s.sentUsers = append(s.sentUsers, text)
	}
	return append(out, nativeEvent{"type": "user_message", "content": text})
}

func (s *session) consumeEchoedUser(text string) bool {
	trimmed := strings.TrimSpace(text)
	for i, sent := range s.sentUsers {
		if strings.TrimSpace(sent) == trimmed || strings.HasSuffix(trimmed, strings.TrimSpace(sent)) {
			s.sentUsers = append(s.sentUsers[:i], s.sentUsers[i+1:]...)
			return true
		}
	}
	return false
}

func (s *session) lastReply() string {
	for i := len(s.items) - 1; i >= 0; i-- {
		switch s.items[i].kind {
		case itemUser:
			return ""
		case itemAssistant:
			if strings.TrimSpace(s.items[i].text) != "" {
				return s.items[i].text
			}
		}
	}
	return ""
}

// applyUsage stores the context fill Pi reports. A nil tokens says the
// fill is unknown (after a compaction, before the next model step): the
// stored reading is cleared and the event carries usedContextTokens as
// null, so a client holding the old fill drops it instead of keeping a
// pre-compaction number.
func (s *session) applyUsage(tokens *int, window int) []nativeEvent {
	if window > 0 {
		s.context.window = window
	}
	had := s.context.tokens != nil
	if tokens != nil {
		v := *tokens
		s.context.tokens = &v
	} else {
		s.context.tokens = nil
	}
	if s.context.window <= 0 || (tokens == nil && !had) {
		return nil
	}
	var used any
	if tokens != nil {
		used = *tokens
	}
	return []nativeEvent{{
		"type":              "usage_updated",
		"contextWindow":     s.context.window,
		"usedContextTokens": used,
	}}
}

func (s *session) status() string {
	for _, p := range s.pending {
		if p.questions == nil {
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

// hydrateMessages populates conversation history from Pi's get_messages
// response (used on resume so the native panel renders the prior turns).
func (s *session) hydrateMessages(rawMessages []json.RawMessage) {
	for _, raw := range rawMessages {
		var msg struct {
			Role       string          `json:"role"`
			Content    json.RawMessage `json:"content"`
			ToolCallID string          `json:"toolCallId"`
			ToolName   string          `json:"toolName"`
			IsError    bool            `json:"isError"`
			Details    map[string]any  `json:"details"`
			Command    string          `json:"command"`
			Output     string          `json:"output"`
			ExitCode   *int            `json:"exitCode"`
			Summary    string          `json:"summary"`
			Timestamp  int64           `json:"timestamp"`
		}
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		switch msg.Role {
		case "user":
			if text := extractText(msg.Content); text != "" {
				s.add(item{kind: itemUser, id: s.nextID("user"), text: text, settled: true})
			}
		case "assistant":
			var blocks []piContentBlock
			if json.Unmarshal(msg.Content, &blocks) != nil {
				if text := extractText(msg.Content); text != "" {
					s.add(item{kind: itemAssistant, id: s.nextID("reply"), text: text, settled: true})
				}
				continue
			}
			for _, b := range blocks {
				switch b.Type {
				case "thinking":
					if strings.TrimSpace(b.Thinking) != "" {
						s.add(item{kind: itemReasoning, id: s.nextID("thought"), text: b.Thinking, settled: true})
					}
				case "text":
					if strings.TrimSpace(b.Text) != "" {
						s.add(item{kind: itemAssistant, id: s.nextID("reply"), text: b.Text, settled: true})
					}
				case "toolCall":
					if b.ID == "" {
						continue
					}
					args, _ := b.Args.(map[string]any)
					name, mapped, summary := mapToolCall(b.Name, args)
					s.add(item{
						kind:    itemTool,
						id:      b.ID,
						settled: true,
						tool: &toolCall{
							callID:    b.ID,
							rawName:   b.Name,
							name:      name,
							args:      mapped,
							summary:   summary,
							startedAt: msg.Timestamp,
						},
					})
				}
			}
		case "toolResult":
			if idx, ok := s.byID[msg.ToolCallID]; ok && s.items[idx].tool != nil {
				tc := s.items[idx].tool
				res, parsed := mapToolResult(tc.name, raw, msg.IsError)
				refineToolArgs(tc.rawName, tc.args, parsed)
				tc.result = res
				tc.endedAt = msg.Timestamp
			}
		case "bashExecution":
			id := s.nextID("bash")
			code := 0
			if msg.ExitCode != nil {
				code = *msg.ExitCode
			}
			res := map[string]any{"stdout": msg.Output, "exit_code": code}
			if code != 0 {
				res = map[string]any{"stderr": msg.Output, "exit_code": code}
			}
			s.add(item{
				kind:    itemTool,
				id:      id,
				settled: true,
				tool: &toolCall{
					callID:    id,
					rawName:   "bash",
					name:      nativeBash,
					args:      map[string]any{"command": msg.Command},
					summary:   msg.Command,
					result:    res,
					startedAt: msg.Timestamp,
					endedAt:   msg.Timestamp,
				},
			})
		case "compactionSummary":
			if strings.TrimSpace(msg.Summary) != "" {
				s.add(item{kind: itemAssistant, id: s.nextID("compaction"), text: msg.Summary, settled: true})
			}
		}
	}
}

func extractText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return strings.TrimSpace(text)
	}
	var blocks []piContentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var out strings.Builder
	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			if out.Len() > 0 {
				out.WriteString("\n")
			}
			out.WriteString(b.Text)
		}
	}
	return strings.TrimSpace(out.String())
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
	CallID    string          `json:"callId"`
	Name      string          `json:"name"`
	RawName   string          `json:"rawName,omitempty"`
	Args      map[string]any  `json:"args"`
	Result    map[string]any  `json:"result,omitempty"`
	StartedAt int64           `json:"startedAt,omitempty"`
	EndedAt   int64           `json:"endedAt,omitempty"`
	Display   snapshotDisplay `json:"display"`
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

type sessionSnapshot struct {
	ID                     string                    `json:"id"`
	Name                   string                    `json:"name"`
	CWD                    string                    `json:"cwd"`
	Model                  snapshotModel             `json:"model"`
	Mode                   string                    `json:"mode"`
	Status                 string                    `json:"status"`
	Messages               []snapshotMessage         `json:"messages"`
	ToolCalls              []snapshotToolCall        `json:"toolCalls"`
	ModelSettingsOverrides map[string]map[string]any `json:"modelSettingsOverrides"`
	PendingPermissions     []snapshotPermission      `json:"pendingPermissions"`
	PendingQuestions       []snapshotQuestion        `json:"pendingQuestions"`
	BackgroundShells       []any                     `json:"backgroundShells"`
	ContextWindow          int                       `json:"contextWindow,omitempty"`
	UsedContextTokens      *int                      `json:"usedContextTokens,omitempty"`
}

func (s *session) snapshot(taskID string) sessionSnapshot {
	// Leading empty system message ensures the panel does not hide the first
	// user message as a Chimera-style launch prompt.
	messages := []snapshotMessage{{Role: "system", Content: ""}}
	toolCalls := []snapshotToolCall{}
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
				CallID:    entry.tool.callID,
				Name:      entry.tool.name,
				RawName:   entry.tool.rawName,
				Args:      entry.tool.args,
				Result:    entry.tool.result,
				StartedAt: entry.tool.startedAt,
				EndedAt:   entry.tool.endedAt,
				Display:   snapshotDisplay{Summary: entry.tool.summary},
			})
		}
	}
	flush()
	perms, qs := s.pendingSnapshot()
	settings := s.settingsState()
	overrides := map[string]map[string]any{}
	if settings.Model != "" {
		overrides[settings.Model] = settings.Overrides
	}
	return sessionSnapshot{
		ID:   taskID,
		Name: taskID,
		CWD:  s.cwd,
		Model: snapshotModel{
			ProviderID:       s.model.Provider,
			ModelID:          s.model.ID,
			Settings:         settings.Effective,
			SettingsDefaults: settings.Defaults,
			Capabilities:     settings.Capabilities,
		},
		Mode:                   "",
		Status:                 s.status(),
		Messages:               messages,
		ToolCalls:              toolCalls,
		ModelSettingsOverrides: overrides,
		PendingPermissions:     perms,
		PendingQuestions:       qs,
		BackgroundShells:       []any{},
		ContextWindow:          s.context.window,
		UsedContextTokens:      s.context.tokens,
	}
}
