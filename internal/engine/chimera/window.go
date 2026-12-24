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

// legacy is a call from a host that does not say which message holds it.
func (c windowCall) legacy() bool { return c.MessageCommitted == nil && !c.pending() }

// identified is a call its message's part names by the provider's ID.
func (c windowCall) identified() bool {
	return c.ToolCallID != "" && c.committed() && !c.pending()
}

func (c windowCall) subagentRuns() bool { return c.Subagent != nil && c.Subagent.Status == "running" }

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

// windowSource is a snapshot's conversation, read as far as a window needs.
type windowSource struct {
	rawMessages []json.RawMessage
	messages    []windowMessage
	rawCalls    []json.RawMessage
	calls       []windowCall
}

func (s *SessionSnapshot) windowSource() (windowSource, bool) {
	var source windowSource
	if json.Unmarshal(s.Messages, &source.rawMessages) != nil || source.rawMessages == nil {
		return source, false
	}
	if len(s.ToolCalls) > 0 && (json.Unmarshal(s.ToolCalls, &source.rawCalls) != nil || json.Unmarshal(s.ToolCalls, &source.calls) != nil) {
		return source, false
	}
	source.messages = make([]windowMessage, len(source.rawMessages))
	for index, raw := range source.rawMessages {
		message, err := readWindowMessage(raw)
		if err != nil {
			return source, false
		}
		source.messages[index] = message
	}
	return source, true
}

// Window cuts the snapshot to the part of its conversation req asks for, and
// long strings in its tool calls to their beginning. A snapshot whose
// messages are not a list is left whole. It fails with ErrWindowMoved when
// Before is a cursor of another conversation; an After that is gives the
// newest window instead.
func (s *SessionSnapshot) Window(req WindowRequest) error {
	source, ok := s.windowSource()
	if !ok {
		return nil
	}
	window, end, err := source.place(req)
	if err != nil {
		return err
	}
	pairing := pairCalls(source.messages, source.calls, s.Status)
	keep := make([]bool, len(source.calls))
	for _, calls := range pairing.byMessage[window.Start:end] {
		mark(keep, calls)
	}
	if req.Before == "" {
		mark(keep, pairing.trailing)
		window.EarlierCalls = source.earlierCalls(keep, pairing.shown, s.runningParents(), req.Calls)
	}
	kept := []json.RawMessage{}
	for index, call := range source.calls {
		if keep[index] {
			kept = append(kept, inlineCall(source.rawCalls[index], call.Name))
		}
	}
	if s.Messages, err = json.Marshal(source.rawMessages[window.Start:end]); err != nil {
		return err
	}
	if s.ToolCalls, err = json.Marshal(kept); err != nil {
		return err
	}
	s.WindowOf = window
	return nil
}

func mark(marks []bool, indexes []int) {
	for _, index := range indexes {
		marks[index] = true
	}
}

// place says where the window req asks for starts, with its cursors, and
// where it ends.
func (c windowSource) place(req WindowRequest) (window *SnapshotWindow, end int, err error) {
	prefixes := prefixHashes{messages: c.rawMessages}
	limit := req.Limit
	if limit <= 0 {
		limit = DefaultWindowItems
	}
	limit = min(limit, MaxWindowItems)
	end = len(c.messages)
	window = &SnapshotWindow{Total: end}
	if req.Before == "" {
		var after int
		if after, window.Continues = prefixes.resolve(req.After); window.Continues {
			window.Continues = itemsBetween(c.messages, after, end) <= maxCatchUpItems
		}
		if window.Continues {
			window.Start = after
		}
		// The last message can still grow, so the place to go on from is
		// before it.
		window.After = prefixes.cursor(max(0, end-1))
	} else {
		known := false
		if end, known = prefixes.resolve(req.Before); !known {
			return nil, 0, ErrWindowMoved
		}
	}
	if !window.Continues {
		window.Start = windowStart(c.messages, end, limit)
	}
	if window.Start > 0 {
		window.Before = prefixes.cursor(window.Start)
	}
	return window, end, nil
}

// earlierCalls are the calls a window does not keep that it reports beside
// its own: those whose subagent runs, and those asked after by ID.
func (c windowSource) earlierCalls(keep, shown []bool, running map[string]bool, ids []string) []json.RawMessage {
	asked := map[string]bool{"": false}
	for _, id := range ids[:min(len(ids), maxWindowCalls)] {
		asked[id] = id != ""
	}
	var out []json.RawMessage
	for index, call := range c.calls {
		if keep[index] {
			continue
		}
		live := shown[index] && (running[call.CallID] || call.subagentRuns())
		if live || asked[call.CallID] {
			out = append(out, inlineCall(c.rawCalls[index], call.Name))
		}
	}
	return out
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
	queue, canonical := newCallQueue(messages, calls, status)
	out := callPairing{byMessage: make([][]int, len(messages)), shown: make([]bool, len(calls))}
	mark(out.shown, queue.legacy[:queue.next])
	for index, call := range calls {
		out.shown[index] = out.shown[index] || call.committed()
	}
	for at, message := range messages {
		for _, id := range message.slots {
			if call, ok := queue.take(id); ok {
				out.byMessage[at] = append(out.byMessage[at], call)
			}
		}
		mark(out.shown, out.byMessage[at])
	}
	if canonical {
		out.trailing = callsWhere(calls, windowCall.pending)
	} else {
		out.trailing = queue.legacy[min(queue.next, len(queue.legacy)):]
	}
	return out
}

func callsWhere(calls []windowCall, is func(windowCall) bool) []int {
	var out []int
	for index, call := range calls {
		if is(call) {
			out = append(out, index)
		}
	}
	return out
}

// callQueue gives out the calls in the order the messages' parts take them.
type callQueue struct {
	// identified are the calls left for each provider ID, and legacyFirst
	// how many parts with that ID take a legacy call before them.
	identified  map[string][]int
	legacyFirst map[string]int
	// legacy are the calls taken by order alone, next the one up next.
	legacy []int
	next   int
}

// newCallQueue also says whether the host marks which calls its messages
// hold.
func newCallQueue(messages []windowMessage, calls []windowCall, status string) (callQueue, bool) {
	queue := callQueue{identified: map[string][]int{}, legacyFirst: map[string]int{}, legacy: callsWhere(calls, windowCall.legacy)}
	for _, index := range callsWhere(calls, windowCall.identified) {
		id := calls[index].ToolCallID
		queue.identified[id] = append(queue.identified[id], index)
	}
	occurrences, legacySlots := map[string]int{}, 0
	for _, message := range messages {
		legacySlots += len(message.slots)
		for _, id := range message.slots {
			occurrences[id]++
		}
	}
	// A provider may reuse its ID, and compaction removes the oldest
	// occurrences, so the newest records go with the parts that are left.
	for id, matches := range queue.identified {
		joined := min(occurrences[id], len(matches))
		legacySlots -= joined
		queue.legacyFirst[id] = occurrences[id] - joined
		queue.identified[id] = matches[len(matches)-joined:]
	}
	canonical := slices.ContainsFunc(calls, func(call windowCall) bool {
		return call.MessageCommitted != nil || call.PendingMessage != nil
	})
	if status == "idle" || canonical {
		queue.next = max(0, len(queue.legacy)-legacySlots)
	}
	return queue, canonical
}

// take gives the call that a part with this provider ID stands for.
func (q *callQueue) take(id string) (call int, ok bool) {
	matches, identified := q.identified[id]
	if identified && q.legacyFirst[id] == 0 {
		if len(matches) == 0 {
			return 0, false
		}
		q.identified[id] = matches[1:]
		return matches[0], true
	}
	if identified {
		q.legacyFirst[id]--
	}
	q.next++
	if q.next > len(q.legacy) {
		return 0, false
	}
	return q.legacy[q.next-1], true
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
		if value, cut := trimField(call[field]); cut {
			call[field], trimmed = value, true
		}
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

// trimField is one field of a call with what is too long in it cut, and
// whether anything was.
func trimField(raw json.RawMessage) (json.RawMessage, bool) {
	if len(raw) <= inlineTextLimit {
		return raw, false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return raw, false
	}
	cut := false
	out, err := json.Marshal(trimValue(value, &cut))
	return out, cut && err == nil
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
