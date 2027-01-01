package pibridge_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/pibridge"
	"github.com/cpave3/legato/internal/leaf/evalsession"
)

// fakePi speaks Pi's JSONL RPC protocol over in-memory pipes so bridge tests
// exercise the real framing, HTTP handlers, SSE stream, and state machine.
type fakePi struct {
	t *testing.T

	inReader  *io.PipeReader
	inWriter  *io.PipeWriter
	outReader *io.PipeReader
	outWriter *io.PipeWriter

	mu             sync.Mutex
	sessionID      string
	sessionFile    string
	model          map[string]any
	models         []map[string]any
	thinkingLevel  string
	thinkingLevels []string
	messages       []map[string]any
	commands       []map[string]any
	isStreaming    bool
	contextWindow  int
	contextTokens  *int
	commandsSeen   []map[string]any
	uiResponses    []map[string]any
	// getMessagesErr, when set, makes the fake refuse get_messages the way
	// a real Pi fails a resume whose history it cannot serve.
	getMessagesErr string
	// statsBlock, when set, holds get_session_stats until it is closed.
	statsBlock chan struct{}

	onPrompt      func(cmd map[string]any)
	onAbort       func()
	onCompact     func(cmd map[string]any) map[string]any
	onSetModel    func(provider, modelID string) (map[string]any, string)
	onSetThinking func(level string) string
	onUIResponse  func(resp map[string]any)

	done chan struct{}
}

func newFakePi(t *testing.T) *fakePi {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	tokens := 1200
	defaultModel := map[string]any{
		"id":            "Muse Glimmer 1.5 30B INT4 (Q4_K)",
		"name":          "Muse Glimmer 1.5 30B INT4 (Q4_K)",
		"provider":      "citron",
		"input":         []string{"text"},
		"reasoning":     true,
		"contextWindow": 131072,
		"maxTokens":     8192,
	}
	f := &fakePi{
		t:              t,
		inReader:       inR,
		inWriter:       inW,
		outReader:      outR,
		outWriter:      outW,
		sessionID:      "pi-sess-1",
		sessionFile:    "/tmp/pi/sessions/2026_pi-sess-1.jsonl",
		model:          defaultModel,
		models:         []map[string]any{defaultModel},
		thinkingLevel:  "medium",
		thinkingLevels: []string{"off", "minimal", "low", "medium", "high"},
		commands: []map[string]any{
			{"name": "skill:tdd", "description": "Test-driven development", "source": "skill"},
			{"name": "mcp", "description": "Manage MCP servers", "source": "extension"},
		},
		contextWindow: 131072,
		contextTokens: &tokens,
		done:          make(chan struct{}),
	}
	go f.serve()
	t.Cleanup(func() {
		_ = f.inWriter.Close()
		_ = f.outWriter.Close()
		<-f.done
	})
	return f
}

func (f *fakePi) emit(record map[string]any) {
	data, err := json.Marshal(record)
	if err != nil {
		f.t.Errorf("marshal fake pi record: %v", err)
		return
	}
	_, _ = f.outWriter.Write(append(data, '\n'))
}

func (f *fakePi) serve() {
	defer close(f.done)
	defer f.outWriter.Close()
	scanner := bufio.NewScanner(f.inReader)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var cmd map[string]any
		if err := json.Unmarshal(line, &cmd); err != nil {
			f.emit(map[string]any{"type": "response", "command": "parse", "success": false, "error": err.Error()})
			continue
		}
		typ, _ := cmd["type"].(string)
		if typ == "extension_ui_response" {
			f.mu.Lock()
			f.uiResponses = append(f.uiResponses, cmd)
			cb := f.onUIResponse
			f.mu.Unlock()
			if cb != nil {
				cb(cmd)
			}
			continue
		}
		f.mu.Lock()
		f.commandsSeen = append(f.commandsSeen, cmd)
		f.mu.Unlock()
		f.handleCommand(cmd)
	}
}

func (f *fakePi) handleCommand(cmd map[string]any) {
	id, _ := cmd["id"].(string)
	typ, _ := cmd["type"].(string)
	reply := func(data any) {
		resp := map[string]any{"type": "response", "command": typ, "success": true}
		if id != "" {
			resp["id"] = id
		}
		if data != nil {
			resp["data"] = data
		}
		f.emit(resp)
	}
	fail := func(msg string) {
		resp := map[string]any{"type": "response", "command": typ, "success": false, "error": msg}
		if id != "" {
			resp["id"] = id
		}
		f.emit(resp)
	}
	switch typ {
	case "get_state":
		f.mu.Lock()
		data := map[string]any{
			"model":                 f.model,
			"thinkingLevel":         f.thinkingLevel,
			"isStreaming":           f.isStreaming,
			"isCompacting":          false,
			"steeringMode":          "one-at-a-time",
			"followUpMode":          "one-at-a-time",
			"sessionFile":           f.sessionFile,
			"sessionId":             f.sessionID,
			"autoCompactionEnabled": true,
			"messageCount":          len(f.messages),
			"pendingMessageCount":   0,
		}
		f.mu.Unlock()
		reply(data)
	case "get_messages":
		f.mu.Lock()
		err := f.getMessagesErr
		msgs := append([]map[string]any{}, f.messages...)
		f.mu.Unlock()
		if err != "" {
			fail(err)
			return
		}
		reply(map[string]any{"messages": msgs})
	case "get_available_models":
		f.mu.Lock()
		models := append([]map[string]any{}, f.models...)
		f.mu.Unlock()
		reply(map[string]any{"models": models})
	case "get_available_thinking_levels":
		f.mu.Lock()
		levels := append([]string{}, f.thinkingLevels...)
		f.mu.Unlock()
		reply(map[string]any{"levels": levels})
	case "get_commands":
		f.mu.Lock()
		cmds := append([]map[string]any{}, f.commands...)
		f.mu.Unlock()
		reply(map[string]any{"commands": cmds})
	case "get_session_stats":
		f.mu.Lock()
		statsBlock := f.statsBlock
		f.mu.Unlock()
		if statsBlock != nil {
			<-statsBlock
		}
		f.mu.Lock()
		var cu map[string]any
		if f.contextWindow > 0 {
			cu = map[string]any{"contextWindow": f.contextWindow, "tokens": f.contextTokens}
		}
		data := map[string]any{
			"sessionFile":  f.sessionFile,
			"sessionId":    f.sessionID,
			"contextUsage": cu,
		}
		f.mu.Unlock()
		reply(data)
	case "prompt":
		f.mu.Lock()
		streaming := f.isStreaming
		cb := f.onPrompt
		f.mu.Unlock()
		sb, _ := cmd["streamingBehavior"].(string)
		if streaming && sb == "" {
			fail("agent is already streaming; specify streamingBehavior")
			return
		}
		disp := "started"
		if streaming {
			disp = "queued"
		}
		reply(map[string]any{"disposition": disp})
		if cb != nil {
			go cb(cmd)
		}
	case "switch_session":
		reply(map[string]any{"cancelled": false})
	case "abort":
		f.mu.Lock()
		cb := f.onAbort
		f.mu.Unlock()
		if cb != nil {
			cb()
		}
		reply(nil)
	case "set_model":
		provider, _ := cmd["provider"].(string)
		modelID, _ := cmd["modelId"].(string)
		f.mu.Lock()
		cb := f.onSetModel
		f.mu.Unlock()
		if cb != nil {
			m, errMsg := cb(provider, modelID)
			if errMsg != "" {
				fail(errMsg)
				return
			}
			f.mu.Lock()
			f.model = m
			f.mu.Unlock()
			reply(m)
			return
		}
		f.mu.Lock()
		var found map[string]any
		for _, m := range f.models {
			if m["provider"] == provider && m["id"] == modelID {
				found = m
				break
			}
		}
		if found == nil {
			f.mu.Unlock()
			fail("Model not found: " + provider + "/" + modelID)
			return
		}
		f.model = found
		f.mu.Unlock()
		reply(found)
	case "set_thinking_level":
		level, _ := cmd["level"].(string)
		f.mu.Lock()
		cb := f.onSetThinking
		f.mu.Unlock()
		if cb != nil {
			if errMsg := cb(level); errMsg != "" {
				fail(errMsg)
				return
			}
		}
		f.mu.Lock()
		f.thinkingLevel = level
		f.mu.Unlock()
		reply(nil)
		f.emit(map[string]any{"type": "thinking_level_changed", "level": level})
	case "compact":
		f.mu.Lock()
		cb := f.onCompact
		f.mu.Unlock()
		f.emit(map[string]any{"type": "compaction_start", "reason": "manual"})
		var res map[string]any
		if cb != nil {
			res = cb(cmd)
		} else {
			res = map[string]any{"summary": "Compacted.", "tokensBefore": 50000, "estimatedTokensAfter": 12000}
		}
		f.emit(map[string]any{"type": "compaction_end", "reason": "manual", "result": res, "aborted": false, "willRetry": false})
		reply(res)
	default:
		fail("unsupported command: " + typ)
	}
}

func startBridge(t *testing.T, fake *fakePi, mutate func(*pibridge.Options)) (*pibridge.Bridge, *httptest.Server) {
	t.Helper()
	opts := pibridge.Options{
		TaskID:      "TASK-1",
		Token:       "secret",
		CWD:         "/work/repo",
		AgentInput:  fake.inWriter,
		AgentOutput: fake.outReader,
	}
	if mutate != nil {
		mutate(&opts)
	}
	b := pibridge.New(opts)
	srv := httptest.NewServer(b.Handler())
	t.Cleanup(func() {
		srv.Close()
		b.Close()
	})
	if err := b.Start(context.Background()); err != nil {
		t.Fatalf("bridge.Start: %v", err)
	}
	return b, srv
}

func getJSON(t *testing.T, url string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func postJSON(t *testing.T, url string, body any) (int, []byte) {
	t.Helper()
	data, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func waitFor(t *testing.T, timeout time.Duration, check func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// readSSEUntil streams the session's events until match fires. A non-nil
// ready is closed once the response headers are in: the server subscribes
// before it writes them, so a caller waiting on ready can then drive the
// turn it wants to observe without racing the subscription.
func readSSEUntil(t *testing.T, url string, ready chan struct{}, match func(map[string]any) bool) []map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("SSE %s: %v", url, err)
	}
	defer resp.Body.Close()
	if ready != nil {
		close(ready)
	}
	var events []map[string]any
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev map[string]any
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev) != nil {
			continue
		}
		events = append(events, ev)
		if match(ev) {
			return events
		}
	}
	t.Fatalf("SSE stream ended before match; saw %d events", len(events))
	return nil
}

func TestQuaverRequiresExtensionBeforeRecordingIdentity(t *testing.T) {
	f := newFakePi(t)
	b := pibridge.New(pibridge.Options{AgentInput: f.inWriter, AgentOutput: f.outReader, Quaver: true,
		OnIdentity: func(string, string) error { t.Error("saved a plain Pi session"); return nil }})
	defer b.Close()
	if err := b.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "Quaver") {
		t.Fatalf("missing extension: %v", err)
	}
}

func TestEvalSessionOnlyResetsWhenSettled(t *testing.T) {
	fake := newFakePi(t)
	n := 131072
	fake.model["legatoCapacity"] = 524288
	fake.commands = append(fake.commands, map[string]any{"name": "legato-eval", "source": "extension"})
	done := make(chan evalsession.Report, 1)
	prompted := make(chan string, 2)
	fake.onPrompt = func(cmd map[string]any) { prompted <- cmd["message"].(string) }
	startBridge(t, fake, func(o *pibridge.Options) {
		o.Prompt = "begin"
		o.Eval = &evalsession.Plan{ContextWindow: &n, Checkpoints: []evalsession.Checkpoint{{Prompt: "continue", Compact: true, Reopen: true}}}
		o.OnEval = func(r evalsession.Report) error { done <- r; return nil }
	})
	for _, want := range []string{"begin", "continue"} {
		select {
		case got := <-prompted:
			if got != want {
				t.Fatal(got)
			}
		case <-time.After(time.Second):
			t.Fatal("missing " + want)
		}
		fake.emit(map[string]any{"type": "agent_start"})
		fake.emit(map[string]any{"type": "agent_end"})
		fake.emit(map[string]any{"type": "agent_settled"})
	}
	select {
	case r := <-done:
		if r.Turns != 2 || len(r.Compactions) != 1 || r.Reopens != 1 || r.Capacity != 524288 || r.Compactions[0].Before.Tokens != 50000 {
			t.Fatalf("%+v", r)
		}
	case <-time.After(time.Second):
		t.Fatal("no report")
	}
}

func TestEvalRejectsUnobservedOrUnsafeWindowBeforePrompt(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		request, capacity, observed int
	}{
		{"invented", 262144, 131072, 262144},
		{"ignored", 32768, 262144, 262144},
		{"no-output-room", 8192, 262144, 8192},
		{"missing-extension", 32768, 0, 32768},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakePi(t)
			f.model["contextWindow"] = tc.observed
			f.model["legatoCapacity"] = tc.capacity
			b := pibridge.New(pibridge.Options{AgentInput: f.inWriter, AgentOutput: f.outReader, Prompt: "never send", Eval: &evalsession.Plan{ContextWindow: &tc.request}, OnEval: func(evalsession.Report) error { return nil }})
			defer b.Close()
			if err := b.Start(t.Context()); err == nil {
				t.Fatal("accepted unsafe override")
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			for _, c := range f.commandsSeen {
				if c["type"] == "prompt" {
					t.Fatal("sent prompt")
				}
			}
		})
	}
}

func TestEvalNeverInterruptsAnOutstandingWrite(t *testing.T) {
	f := newFakePi(t)
	f.model["legatoCapacity"] = 131072
	f.commands = append(f.commands, map[string]any{"name": "legato-eval", "source": "extension"})
	failed := make(chan struct{}, 1)
	b, srv := startBridge(t, f, func(o *pibridge.Options) {
		o.Eval = &evalsession.Plan{Checkpoints: []evalsession.Checkpoint{{Compact: true, Reopen: true, Prompt: "resume"}}}
		o.OnEval = func(evalsession.Report) error { t.Error("unexpected completion"); return nil }
		o.OnActivity = func(a string) {
			if a == "error" {
				failed <- struct{}{}
			}
		}
	})
	f.emit(map[string]any{"type": "agent_start"})
	f.emit(map[string]any{"type": "tool_execution_start", "toolCallId": "write", "toolName": "write"})
	waitFor(t, time.Second, func() bool {
		code, s := getJSON(t, srv.URL+"/secret/v1/sessions/TASK-1")
		return code == 200 && strings.Contains(string(mustMessage(s)), "write")
	}, "write started")
	if err := b.Interrupt(); err == nil {
		t.Error("accepted interrupt mid-write")
	}
	f.emit(map[string]any{"type": "agent_settled"})
	select {
	case <-failed:
	case <-time.After(time.Second):
		t.Fatal("no failure")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, cmd := range f.commandsSeen {
		switch cmd["type"] {
		case "abort", "compact", "switch_session":
			t.Fatal(cmd)
		}
	}
}

func mustMessage(x any) []byte { data, _ := json.Marshal(x); return data }
