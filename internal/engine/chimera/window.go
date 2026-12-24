package chimera

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A session's conversation can hold tens of thousands of entries, and a panel
// draws a few screens of it. Window cuts a snapshot to the newest part, or to
// what follows or precedes a place the panel already has. The endpoint still
// answers with the whole conversation; only the window leaves Legato.

const (
	// DefaultWindowItems is how many entries of a conversation (a message, a
	// thought or a tool call each count as one) a window holds unless asked
	// for another number, and MaxWindowItems the most it may be asked for.
	DefaultWindowItems = 200
	MaxWindowItems     = 1000
	// maxCatchUpItems is how much may have followed a cursor before the
	// newest window alone is sent in place of everything since it.
	maxCatchUpItems = 1000
	// maxWindowCalls bounds the calls a panel may ask after by ID.
	maxWindowCalls = 100
	// inlineTextLimit is the longest string of a tool call sent inside a
	// window, and inlineListLimit the longest list; ToolCall has the rest.
	inlineTextLimit = 2048
	inlineListLimit = 50
)

// ErrWindowMoved says the messages before a cursor are not the ones it was
// made for: the session was compacted, cleared or resumed as another.
var ErrWindowMoved = errors.New("the conversation before this point has changed")

// WindowRequest says which part of a conversation is wanted: the newest
// Limit entries, or those before the cursor Before, or everything from the
// cursor After. Calls names tool calls outside the window to report too.
type WindowRequest struct {
	Limit  int
	Before string
	After  string
	Calls  []string
}

// SnapshotWindow says which messages a cut snapshot holds.
type SnapshotWindow struct {
	// Start is the place of the first message in the whole conversation, and
	// Total how many messages that has.
	Start int `json:"start"`
	Total int `json:"total"`
	// Continues is true when the messages follow on from the After cursor
	// asked for; otherwise what the panel held before is to be dropped.
	Continues bool `json:"continues,omitempty"`
	// Before is the cursor of the messages before Start, "" at the beginning
	// of the conversation, and After the cursor to go on from later.
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	// EarlierCalls are tool calls from before the window that still matter:
	// those whose subagent runs, and those the request named.
	EarlierCalls []json.RawMessage `json:"earlierCalls,omitempty"`
}

type windowPart struct {
	Type       string `json:"type"`
	ToolCallID string `json:"toolCallId"`
}

type windowCall struct {
	CallID           string `json:"callId"`
	ToolCallID       string `json:"toolCallId"`
	Name             string `json:"name"`
	MessageCommitted *bool  `json:"messageCommitted"`
	PendingMessage   *bool  `json:"pendingMessage"`
	Subagent         *struct {
		Status string `json:"status"`
	} `json:"subagent"`
}

func (c windowCall) pending() bool   { return c.PendingMessage != nil && *c.PendingMessage }
func (c windowCall) committed() bool { return c.MessageCommitted != nil && *c.MessageCommitted }

// windowMessage is what the window needs to know of a message.
type windowMessage struct {
	// items is how many entries of the conversation it draws as.
	items int
	// slots are its tool-call parts, by the provider's call ID.
	slots []string
	// opens is true when it starts with something said, so that a window
	// starting here does not start in the middle of a run of steps.
	opens bool
}

func readWindowMessage(raw json.RawMessage) (windowMessage, error) {
	var message struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &message); err != nil {
		return windowMessage{}, err
	}
	content := bytes.TrimSpace(message.Content)
	if len(content) == 0 || content[0] != '[' {
		return windowMessage{items: 1, opens: true}, nil
	}
	var parts []windowPart
	if err := json.Unmarshal(content, &parts); err != nil {
		return windowMessage{}, err
	}
	out := windowMessage{items: len(parts), opens: len(parts) > 0 && parts[0].Type == "text"}
	for _, part := range parts {
		if part.Type == "tool-call" {
			out.slots = append(out.slots, part.ToolCallID)
		}
	}
	return out, nil
}

// Window cuts the snapshot to the part of its conversation req asks for, and
// long strings in its tool calls to their beginning. A snapshot whose
// messages are not a list is left whole. It fails with ErrWindowMoved when
// Before is a cursor of another conversation; an After that is gives the
// newest window instead.
func (s *SessionSnapshot) Window(req WindowRequest) error {
	var raw []json.RawMessage
	if json.Unmarshal(s.Messages, &raw) != nil || raw == nil {
		return nil
	}
	var rawCalls []json.RawMessage
	if len(s.ToolCalls) > 0 && json.Unmarshal(s.ToolCalls, &rawCalls) != nil {
		return nil
	}
	messages := make([]windowMessage, len(raw))
	for index := range raw {
		message, err := readWindowMessage(raw[index])
		if err != nil {
			return nil
		}
		messages[index] = message
	}
	calls := make([]windowCall, len(rawCalls))
	for index := range rawCalls {
		if json.Unmarshal(rawCalls[index], &calls[index]) != nil {
			return nil
		}
	}

	prefixes := prefixHashes{messages: raw}
	limit := req.Limit
	if limit <= 0 {
		limit = DefaultWindowItems
	}
	limit = min(limit, MaxWindowItems)
	window := &SnapshotWindow{Total: len(raw)}
	end := len(raw)
	if req.Before != "" {
		at, ok := prefixes.resolve(req.Before)
		if !ok {
			return ErrWindowMoved
		}
		end = at
		window.Start = windowStart(messages, end, limit)
	} else {
		after, ok := 0, false
		if req.After != "" {
			after, ok = prefixes.resolve(req.After)
		}
		if ok && itemsBetween(messages, after, end) <= maxCatchUpItems {
			window.Start, window.Continues = after, true
		} else {
			window.Start = windowStart(messages, end, limit)
		}
		// The last message can still grow, so the place to go on from is
		// before it.
		window.After = prefixes.cursor(max(0, end-1))
	}
	if window.Start > 0 {
		window.Before = prefixes.cursor(window.Start)
	}

	pairing := pairCalls(messages, calls, s.Status)
	keep := make([]bool, len(calls))
	for message := window.Start; message < end; message++ {
		for _, call := range pairing.byMessage[message] {
			keep[call] = true
		}
	}
	if req.Before == "" {
		for _, call := range pairing.trailing {
			keep[call] = true
		}
		running := s.runningParents()
		asked := map[string]bool{}
		for _, id := range req.Calls[:min(len(req.Calls), maxWindowCalls)] {
			asked[id] = true
		}
		for index, call := range calls {
			live := running[call.CallID] || (call.Subagent != nil && call.Subagent.Status == "running")
			if !keep[index] && call.CallID != "" && (asked[call.CallID] || (live && pairing.shown[index])) {
				window.EarlierCalls = append(window.EarlierCalls, inlineCall(rawCalls[index], call.Name))
			}
		}
	}
	kept := []json.RawMessage{}
	for index, call := range calls {
		if keep[index] {
			kept = append(kept, inlineCall(rawCalls[index], call.Name))
		}
	}

	var err error
	if s.Messages, err = json.Marshal(raw[window.Start:end]); err != nil {
		return err
	}
	if s.ToolCalls, err = json.Marshal(kept); err != nil {
		return err
	}
	s.WindowOf = window
	return nil
}

// ToolCall is one tool call of the snapshot in full, by its ID.
func (s *SessionSnapshot) ToolCall(callID string) (json.RawMessage, bool) {
	var calls []json.RawMessage
	if json.Unmarshal(s.ToolCalls, &calls) != nil {
		return nil, false
	}
	for _, raw := range slices.Backward(calls) {
		var call windowCall
		if json.Unmarshal(raw, &call) == nil && call.CallID == callID {
			return raw, true
		}
	}
	return nil, false
}

// runningParents are the calls whose subagent the session reports running.
func (s *SessionSnapshot) runningParents() map[string]bool {
	var states []struct {
		SessionID    string `json:"sessionId"`
		ParentCallID string `json:"parentCallId"`
		Status       string `json:"status"`
	}
	out := map[string]bool{}
	if json.Unmarshal(s.SubagentStates, &states) != nil {
		return out
	}
	for _, state := range states {
		if state.SessionID == s.ID && state.Status == "running" && state.ParentCallID != "" {
			out[state.ParentCallID] = true
		}
	}
	return out
}

func itemsBetween(messages []windowMessage, from, to int) int {
	count := 0
	for _, message := range messages[from:to] {
		count += message.items
	}
	return count
}

// windowStart is the first message of the window of at least limit entries
// that ends before end. It goes back further, to twice the limit, to start
// where something was said.
func windowStart(messages []windowMessage, end, limit int) int {
	count := 0
	for index := end - 1; index >= 0; index-- {
		count += messages[index].items
		if count >= 2*limit || (count >= limit && messages[index].opens) {
			return index
		}
	}
	return 0
}

type callPairing struct {
	// byMessage are the calls each message's tool-call parts stand for.
	byMessage [][]int
	// trailing are the calls no message holds yet, drawn after them all.
	trailing []int
	// shown is false for a call whose message a compaction took and which
	// the conversation no longer shows unless its subagent runs.
	shown []bool
}

// pairCalls joins the messages' tool-call parts with the calls of the flat
// list, as stateFromNativeSnapshot in web/src/lib/nativeAgentSync.ts does for
// a whole snapshot. The window's own list then holds exactly the calls of
// its messages, which that function pairs again to the same result.
func pairCalls(messages []windowMessage, calls []windowCall, status string) callPairing {
	occurrences, slots := map[string]int{}, 0
	for _, message := range messages {
		for _, id := range message.slots {
			slots++
			if id != "" {
				occurrences[id]++
			}
		}
	}
	identified := map[string][]int{}
	var legacy []int
	canonical := false
	for index, call := range calls {
		if call.ToolCallID != "" && call.committed() && !call.pending() {
			identified[call.ToolCallID] = append(identified[call.ToolCallID], index)
		}
		if call.MessageCommitted == nil && !call.pending() {
			legacy = append(legacy, index)
		}
		canonical = canonical || call.MessageCommitted != nil || call.PendingMessage != nil
	}
	// A provider may reuse its ID, and compaction removes the oldest
	// occurrences, so the newest records go with the parts that are left.
	legacyFirst, identifiedSlots := map[string]int{}, 0
	for id, matches := range identified {
		count := occurrences[id]
		identifiedSlots += min(count, len(matches))
		if count > len(matches) {
			legacyFirst[id] = count - len(matches)
		}
		identified[id] = matches[len(matches)-min(count, len(matches)):]
	}
	next := 0
	if status == "idle" || canonical {
		next = max(0, len(legacy)-(slots-identifiedSlots))
	}
	out := callPairing{byMessage: make([][]int, len(messages)), shown: make([]bool, len(calls))}
	for _, index := range legacy[:next] {
		out.shown[index] = true
	}
	for index, call := range calls {
		out.shown[index] = out.shown[index] || call.committed()
	}
	for at, message := range messages {
		for _, id := range message.slots {
			call := -1
			if matches, ok := identified[id]; ok && id != "" && legacyFirst[id] == 0 {
				if len(matches) > 0 {
					call, identified[id] = matches[0], matches[1:]
				}
			} else {
				if next < len(legacy) {
					call = legacy[next]
				}
				next++
				if legacyFirst[id] > 0 {
					legacyFirst[id]--
				}
			}
			if call >= 0 {
				out.byMessage[at] = append(out.byMessage[at], call)
				out.shown[call] = true
			}
		}
	}
	if canonical {
		for index, call := range calls {
			if call.pending() {
				out.trailing = append(out.trailing, index)
			}
		}
	} else if next < len(legacy) {
		out.trailing = legacy[next:]
	}
	return out
}

// prefixHashes makes and reads cursors. A cursor is a place among the
// messages and a hash of all those before it, so one from before a
// compaction or a /clear is recognised, without Legato keeping anything.
type prefixHashes struct {
	messages []json.RawMessage
	at       int
	state    hash.Hash
}

func (p *prefixHashes) hash(index int) string {
	if p.state == nil || index < p.at {
		p.state, p.at = sha256.New(), 0
	}
	var size [8]byte
	for ; p.at < index; p.at++ {
		binary.LittleEndian.PutUint64(size[:], uint64(len(p.messages[p.at])))
		p.state.Write(size[:])
		p.state.Write(p.messages[p.at])
	}
	return hex.EncodeToString(p.state.Sum(nil)[:12])
}

func (p *prefixHashes) cursor(index int) string {
	return strconv.Itoa(index) + ":" + p.hash(index)
}

func (p *prefixHashes) resolve(cursor string) (int, bool) {
	place, sum, _ := strings.Cut(cursor, ":")
	index, err := strconv.Atoi(place)
	if err != nil || index < 0 || index > len(p.messages) || p.hash(index) != sum {
		return 0, false
	}
	return index, true
}

// inlineCall is a tool call as a window carries it: strings and lists too
// long to send with every window are cut, and "trimmed" says so. What the
// conversation draws without being opened is left whole: a subagent's prompt
// and result, and what Legato's own tools show or say.
func inlineCall(raw json.RawMessage, name string) json.RawMessage {
	if len(raw) <= inlineTextLimit || name == "spawn_agent" || strings.Contains(name, "legato") || name == "speak" {
		return raw
	}
	var call map[string]json.RawMessage
	if json.Unmarshal(raw, &call) != nil {
		return raw
	}
	trimmed := false
	for _, field := range []string{"args", "result", "error"} {
		if len(call[field]) <= inlineTextLimit {
			continue
		}
		decoder := json.NewDecoder(bytes.NewReader(call[field]))
		decoder.UseNumber()
		var value any
		if decoder.Decode(&value) != nil {
			continue
		}
		cut := false
		value = trimValue(value, &cut)
		if !cut {
			continue
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			continue
		}
		call[field], trimmed = encoded, true
	}
	if !trimmed {
		return raw
	}
	call["trimmed"] = json.RawMessage("true")
	out, err := json.Marshal(call)
	if err != nil {
		return raw
	}
	return out
}

func trimValue(value any, cut *bool) any {
	switch value := value.(type) {
	case string:
		if len(value) <= inlineTextLimit {
			return value
		}
		*cut = true
		end := inlineTextLimit
		for end > 0 && !utf8.RuneStart(value[end]) {
			end--
		}
		return value[:end] + "…"
	case []any:
		if len(value) > inlineListLimit {
			*cut = true
			value = value[:inlineListLimit]
		}
		for index := range value {
			value[index] = trimValue(value[index], cut)
		}
		return value
	case map[string]any:
		for key := range value {
			value[key] = trimValue(value[key], cut)
		}
		return value
	}
	return value
}
