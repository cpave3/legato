package acpbridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// fakeAgent stands in for an ACP agent such as `agy acp`: it reads the
// bridge's JSON-RPC lines from its stdin and writes its own to its stdout. A
// test speaks for it: it answers the bridge's calls, reports updates and
// makes requests of the bridge.
type fakeAgent struct {
	t *testing.T

	stdinR  *io.PipeReader
	stdinW  *io.PipeWriter
	stdoutR *io.PipeReader
	stdoutW *io.PipeWriter

	mu      sync.Mutex
	replies map[string]func(params map[string]any) (any, *RPCError)
	calls   []call
	// held are the ids of session/prompt calls the test answers itself.
	held    chan json.RawMessage
	holding bool
	answers chan message
	closed  bool
	writeMu sync.Mutex
}

type call struct {
	Method string
	ID     json.RawMessage
	Params map[string]any
}

func newFakeAgent(t *testing.T) *fakeAgent {
	t.Helper()
	a := &fakeAgent{
		t:       t,
		replies: map[string]func(map[string]any) (any, *RPCError){},
		held:    make(chan json.RawMessage, 16),
		answers: make(chan message, 16),
	}
	a.stdinR, a.stdinW = io.Pipe()
	a.stdoutR, a.stdoutW = io.Pipe()
	a.on("initialize", func(map[string]any) (any, *RPCError) {
		return map[string]any{
			"protocolVersion": 1,
			"agentCapabilities": map[string]any{
				"loadSession":         true,
				"sessionCapabilities": map[string]any{"close": map[string]any{}, "resume": map[string]any{}},
			},
		}, nil
	})
	a.on("session/new", func(map[string]any) (any, *RPCError) {
		return map[string]any{"sessionId": "sess-1"}, nil
	})
	a.on("session/prompt", func(map[string]any) (any, *RPCError) {
		return map[string]any{"stopReason": "end_turn"}, nil
	})
	go a.serve()
	t.Cleanup(a.exit)
	return a
}

func (a *fakeAgent) serve() {
	scanner := bufio.NewScanner(a.stdinR)
	scanner.Buffer(make([]byte, 1<<20), 32<<20)
	for scanner.Scan() {
		var m message
		if json.Unmarshal(scanner.Bytes(), &m) != nil {
			continue
		}
		if m.Method == "" {
			a.answers <- m
			continue
		}
		var params map[string]any
		_ = json.Unmarshal(m.Params, &params)
		a.mu.Lock()
		a.calls = append(a.calls, call{Method: m.Method, ID: m.ID, Params: params})
		reply := a.replies[m.Method]
		holding := a.holding && m.Method == "session/prompt"
		a.mu.Unlock()
		if len(m.ID) == 0 {
			continue
		}
		if holding {
			a.held <- m.ID
			continue
		}
		var result any = map[string]any{}
		var failure *RPCError
		if reply != nil {
			result, failure = reply(params)
		}
		a.reply(m.ID, result, failure)
	}
}

func (a *fakeAgent) write(value map[string]any) {
	value["jsonrpc"] = "2.0"
	data, err := json.Marshal(value)
	if err != nil {
		a.t.Error(err)
		return
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	_, _ = a.stdoutW.Write(append(data, '\n'))
}

func (a *fakeAgent) reply(id json.RawMessage, result any, failure *RPCError) {
	if failure != nil {
		a.write(map[string]any{"id": id, "error": failure})
		return
	}
	a.write(map[string]any{"id": id, "result": result})
}

// on sets how the agent answers one of the bridge's calls from here on.
func (a *fakeAgent) on(method string, reply func(params map[string]any) (any, *RPCError)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.replies[method] = reply
}

// holdPrompts makes the test answer each session/prompt itself, with turn.
func (a *fakeAgent) holdPrompts() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.holding = true
}

// turn waits for a held session/prompt and returns its id.
func (a *fakeAgent) turn() json.RawMessage {
	a.t.Helper()
	select {
	case id := <-a.held:
		return id
	case <-time.After(3 * time.Second):
		a.t.Fatal("the bridge never sent a prompt")
		return nil
	}
}

func (a *fakeAgent) endTurn(id json.RawMessage, stopReason string) {
	a.reply(id, map[string]any{"stopReason": stopReason}, nil)
}

// update is the agent reporting something of the session.
func (a *fakeAgent) update(update map[string]any) {
	a.write(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": "sess-1", "update": update}})
}

// ask is the agent asking the bridge to decide something.
func (a *fakeAgent) ask(id int, method string, params map[string]any) {
	a.write(map[string]any{"id": id, "method": method, "params": params})
}

func (a *fakeAgent) answer() message {
	a.t.Helper()
	select {
	case answered := <-a.answers:
		return answered
	case <-time.After(3 * time.Second):
		a.t.Fatal("the bridge never answered the agent's request")
		return message{}
	}
}

// called waits for the bridge to have made a call, and returns its latest.
func (a *fakeAgent) called(method string) call {
	a.t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		if found, ok := a.lastCall(method); ok {
			return found
		}
		select {
		case <-deadline:
			a.t.Fatalf("the bridge never called %s; calls: %v", method, a.methods())
			return call{}
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func (a *fakeAgent) lastCall(method string) (call, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for index := len(a.calls) - 1; index >= 0; index-- {
		if a.calls[index].Method == method {
			return a.calls[index], true
		}
	}
	return call{}, false
}

func (a *fakeAgent) count(method string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, made := range a.calls {
		if made.Method == method {
			n++
		}
	}
	return n
}

func (a *fakeAgent) methods() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, made := range a.calls {
		out = append(out, made.Method)
	}
	return out
}

// exit is the agent's process ending.
func (a *fakeAgent) exit() {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed = true
	a.mu.Unlock()
	_ = a.stdoutW.Close()
	_ = a.stdinR.Close()
}

// harness is a bridge on a fake agent, served over HTTP.
type harness struct {
	t      *testing.T
	agent  *fakeAgent
	bridge *Bridge
	server *httptest.Server

	mu         sync.Mutex
	events     []map[string]any
	activities []string
	ended      []string
	operator   []string
	identities []string
}

func newHarness(t *testing.T, configure func(*Options)) *harness {
	t.Helper()
	h := &harness{t: t, agent: newFakeAgent(t)}
	opts := Options{
		TaskID: "task-1", CWD: "/work",
		Profile:    Profile{Kind: "fake", Label: "Fake", ModelProvider: "fake", SignInHint: "run `fake login`"},
		AgentInput: h.agent.stdinW, AgentOutput: h.agent.stdoutR,
		OnEvent: func(event map[string]any) {
			copied := map[string]any{}
			for key, value := range event {
				copied[key] = value
			}
			h.mu.Lock()
			h.events = append(h.events, copied)
			h.mu.Unlock()
		},
		OnActivity: func(activity string) {
			h.mu.Lock()
			h.activities = append(h.activities, activity)
			h.mu.Unlock()
		},
		OnTurnEnded: func(reason string) {
			h.mu.Lock()
			h.ended = append(h.ended, reason)
			h.mu.Unlock()
		},
		OnUserMessage: func(text string) {
			h.mu.Lock()
			h.operator = append(h.operator, text)
			h.mu.Unlock()
		},
		OnIdentity: func(id, cwd string) error {
			h.mu.Lock()
			h.identities = append(h.identities, id+"@"+cwd)
			h.mu.Unlock()
			return nil
		},
	}
	if configure != nil {
		configure(&opts)
	}
	h.bridge = New(opts)
	h.server = httptest.NewServer(h.bridge.Handler())
	t.Cleanup(func() {
		h.server.Close()
		h.bridge.Close()
	})
	return h
}

func (h *harness) start() {
	h.t.Helper()
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if err := h.bridge.Start(ctx); err != nil {
		h.t.Fatalf("start: %v", err)
	}
}

func (h *harness) snapshot() sessionSnapshot {
	h.t.Helper()
	resp, err := http.Get(h.server.URL + "/v1/sessions/task-1")
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	var snap sessionSnapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		h.t.Fatal(err)
	}
	return snap
}

func (h *harness) post(path string, body any) *http.Response {
	h.t.Helper()
	data, _ := json.Marshal(body)
	resp, err := http.Post(h.server.URL+"/v1/sessions/task-1"+path, "application/json", bytes.NewReader(data))
	if err != nil {
		h.t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// event waits for a published event of a type that matches, and returns it.
func (h *harness) event(kind string, matches func(map[string]any) bool) map[string]any {
	h.t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		h.mu.Lock()
		for _, event := range h.events {
			if event["type"] == kind && (matches == nil || matches(event)) {
				h.mu.Unlock()
				return event
			}
		}
		h.mu.Unlock()
		select {
		case <-deadline:
			h.t.Fatalf("no %s event; events: %v", kind, h.eventTypes())
			return nil
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func (h *harness) eventTypes() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, event := range h.events {
		out = append(out, event["type"].(string))
	}
	return out
}

// waitFor polls a condition on the harness's records.
func (h *harness) waitFor(what string, ok func() bool) {
	h.t.Helper()
	deadline := time.After(3 * time.Second)
	check := func() bool {
		// Unlocked even when ok panics, so the test fails instead of
		// hanging the bridge's goroutines on the harness's lock.
		h.mu.Lock()
		defer h.mu.Unlock()
		return ok()
	}
	for {
		if check() {
			return
		}
		select {
		case <-deadline:
			h.t.Fatalf("timed out waiting for %s", what)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func (h *harness) lastActivity() string {
	if len(h.activities) == 0 {
		return ""
	}
	return h.activities[len(h.activities)-1]
}

func text(value string) map[string]any { return map[string]any{"type": "text", "text": value} }

func promptTexts(params map[string]any) []string {
	var out []string
	blocks, _ := params["prompt"].([]any)
	for _, block := range blocks {
		entry, _ := block.(map[string]any)
		if value, _ := entry["text"].(string); value != "" {
			out = append(out, value)
		}
	}
	return out
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// normalJSON is JSON as mustJSON writes it, with its keys sorted.
func normalJSON(t *testing.T, text string) string {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatal(err)
	}
	return mustJSON(t, value)
}

// decodeQuestions reads the questions of a question_request event.
func decodeQuestions(t *testing.T, raw any) []question {
	t.Helper()
	var out []question
	if err := json.Unmarshal([]byte(mustJSON(t, raw)), &out); err != nil {
		t.Fatal(err)
	}
	return out
}
