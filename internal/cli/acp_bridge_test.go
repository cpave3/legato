package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/acpbridge"
	"github.com/cpave3/legato/internal/engine/store"
)

// fakeBridgeHost records what a bridge tells its host.
type fakeBridgeHost struct {
	mu         sync.Mutex
	endpoint   string
	unbound    bool
	identities []string
	activities []string
	turns      []string
	operator   []string
	holds      []string
	reports    []ManagedHooksReport
	subagents  [][]store.BackgroundJob
}

func (h *fakeBridgeHost) Subagents(_ context.Context, running []store.BackgroundJob) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.subagents = append(h.subagents, running)
	return nil
}

func (h *fakeBridgeHost) Session(context.Context, string, string) (BridgeSession, error) {
	return BridgeSession{RecordsIdentity: true}, nil
}

func (h *fakeBridgeHost) Bind(_ context.Context, endpoint string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.endpoint = endpoint
	return nil
}

func (h *fakeBridgeHost) Unbind(context.Context, string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unbound = true
	return nil
}

func (h *fakeBridgeHost) SaveIdentity(_ context.Context, kind, id, cwd, storage string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.identities = append(h.identities, kind+":"+id+"@"+cwd+":"+storage)
	return nil
}

func (h *fakeBridgeHost) TurnEnded(_ context.Context, reason string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.turns = append(h.turns, reason)
	return nil
}

func (h *fakeBridgeHost) OperatorTurn(_ context.Context, text string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.operator = append(h.operator, text)
	return nil
}

func (h *fakeBridgeHost) ToolCalls(context.Context, time.Time, time.Time) error { return nil }

func (h *fakeBridgeHost) Activity(_ context.Context, activity, _ string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.activities = append(h.activities, activity)
	return nil
}

func (h *fakeBridgeHost) HoldStop(_ context.Context, stopID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.holds = append(h.holds, stopID)
	return nil
}

func (h *fakeBridgeHost) ManagedHooks(_ context.Context, report ManagedHooksReport) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reports = append(h.reports, report)
	return nil
}

func (h *fakeBridgeHost) read(fn func(*fakeBridgeHost) bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return fn(h)
}

// scriptedAgent is an ACP agent on pipes: it opens a session, answers each
// prompt with a reply, and asks for permission when told to.
type scriptedAgent struct {
	t         *testing.T
	stdin     *io.PipeReader
	stdout    *io.PipeWriter
	writeMu   sync.Mutex
	exited    chan struct{}
	exitOnce  sync.Once
	newParams chan map[string]any
	closed    chan struct{}
	signedOut bool
	promptsMu sync.Mutex
	prompts   [][]string
}

// promptTexts are the texts of each session/prompt the agent was sent.
func (a *scriptedAgent) promptTexts() [][]string {
	a.promptsMu.Lock()
	defer a.promptsMu.Unlock()
	return append([][]string(nil), a.prompts...)
}

func (a *scriptedAgent) write(value map[string]any) {
	value["jsonrpc"] = "2.0"
	data, _ := json.Marshal(value)
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	_, _ = a.stdout.Write(append(data, '\n'))
}

func (a *scriptedAgent) serve() {
	scanner := bufio.NewScanner(a.stdin)
	scanner.Buffer(make([]byte, 1<<20), 16<<20)
	for scanner.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params map[string]any  `json:"params"`
		}
		if json.Unmarshal(scanner.Bytes(), &m) != nil || m.Method == "" {
			continue
		}
		switch m.Method {
		case "initialize":
			a.write(map[string]any{"id": m.ID, "result": map[string]any{"protocolVersion": 1,
				"agentCapabilities": map[string]any{"loadSession": true, "sessionCapabilities": map[string]any{"close": map[string]any{}}}}})
		case "session/new":
			a.newParams <- m.Params
			if a.signedOut {
				a.write(map[string]any{"id": m.ID, "error": map[string]any{"code": -32000, "message": "Authentication required"}})
				continue
			}
			a.write(map[string]any{"id": m.ID, "result": map[string]any{"sessionId": "agy-1"}})
		case "session/prompt":
			var texts []string
			blocks, _ := m.Params["prompt"].([]any)
			for _, block := range blocks {
				entry, _ := block.(map[string]any)
				if text, _ := entry["text"].(string); text != "" {
					texts = append(texts, text)
				}
			}
			a.promptsMu.Lock()
			a.prompts = append(a.prompts, texts)
			a.promptsMu.Unlock()
			a.write(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": "agy-1",
				"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "Done."}}}})
			a.write(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
		case "session/close":
			a.write(map[string]any{"id": m.ID, "result": map[string]any{}})
			close(a.closed)
		}
	}
	// stdin closed: the agent saves and exits.
	a.exit()
}

func (a *scriptedAgent) exit() {
	a.exitOnce.Do(func() {
		_ = a.stdout.Close()
		close(a.exited)
	})
}

func startScripted(t *testing.T, signedOut bool) (*scriptedAgent, func(context.Context, []string, []string, string) (ACPAgentProcess, error), *[]string) {
	agent := &scriptedAgent{t: t, exited: make(chan struct{}), newParams: make(chan map[string]any, 1), closed: make(chan struct{}), signedOut: signedOut}
	var started []string
	start := func(_ context.Context, command, env []string, _ string) (ACPAgentProcess, error) {
		started = append(append(started, command...), env...)
		stdinR, stdinW := io.Pipe()
		stdoutR, stdoutW := io.Pipe()
		agent.stdin, agent.stdout = stdinR, stdoutW
		go agent.serve()
		return ACPAgentProcess{Stdin: stdinW, Stdout: stdoutR, Exited: agent.exited, Err: func() error { return nil },
			Kill: func() { _ = stdinR.Close(); agent.exit() }}, nil
	}
	return agent, start, &started
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRunACPBridgeServesAnAntigravitySession(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("LEGATO_TASK_ID", "task-1")
	host := &fakeBridgeHost{}
	agent, start, started := startScripted(t, false)
	runtime := t.TempDir()
	var transcript lockedBuffer
	in, typed := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunACPBridge(ctx, nil, ACPBridgeOptions{
			Tool: "antigravity", TaskID: "task-1", RuntimeDir: runtime, Command: []string{"agy", "acp"}, CWD: "/work",
			SystemPrompt: "Role.", LegatoBin: "/bin/legato", Host: host, Transcript: &transcript, In: in, StartAgent: start,
		})
	}()

	opened := <-agent.newParams
	if got := mustMarshal(t, opened["_meta"]); got != `{"antigravity":{"systemPrompt":{"append":"Role."}}}` {
		t.Errorf("_meta = %s", got)
	}
	servers, _ := opened["mcpServers"].([]any)
	legato, _ := servers[0].(map[string]any)
	if legato["name"] != "legato" || legato["command"] != "/bin/legato" || !strings.Contains(mustMarshal(t, legato["env"]), `"LEGATO_TASK_ID"`) {
		t.Errorf("legato server = %v", legato)
	}
	if !strings.Contains(strings.Join(*started, " "), AntigravityTokenEnv) {
		t.Errorf("agy is not told to keep its login in a file: %v", *started)
	}
	waitUntil(t, "binding", func() bool { return host.read(func(h *fakeBridgeHost) bool { return h.endpoint != "" }) })
	lock, err := acpbridge.ReadLockfile(runtime, "task-1")
	if err != nil || lock.URL != host.endpoint {
		t.Fatalf("lockfile = %+v %v", lock, err)
	}
	waitUntil(t, "identity", func() bool {
		return host.read(func(h *fakeBridgeHost) bool { return len(h.identities) == 1 })
	})
	if !strings.HasPrefix(host.identities[0], "antigravity:agy-1@/work:") || !strings.HasSuffix(host.identities[0], "/.gemini/antigravity-cli") {
		t.Errorf("identity = %v", host.identities)
	}

	// A message from Legato's panel.
	resp, err := http.Post(host.endpoint+"/v1/sessions/task-1/messages", "application/json", strings.NewReader(`{"content":"hello"}`))
	if err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("message: %v %v", resp, err)
	}
	resp.Body.Close()
	// A line typed in the pane.
	_, _ = typed.Write([]byte("from the pane\n"))
	waitUntil(t, "turns", func() bool {
		return host.read(func(h *fakeBridgeHost) bool { return len(h.operator) == 2 })
	})
	waitUntil(t, "idle", func() bool {
		return host.read(func(h *fakeBridgeHost) bool { return len(h.activities) > 0 && h.activities[len(h.activities)-1] == "" })
	})
	if host.activities[0] != "working" {
		t.Errorf("activities = %q", host.activities)
	}
	if host.read(func(h *fakeBridgeHost) bool { return len(h.holds)+len(h.reports) > 0 }) {
		t.Errorf("an agent with no managed hooks held stops %v or reported runs %v", host.holds, host.reports)
	}
	waitUntil(t, "transcript", func() bool { return strings.Contains(transcript.String(), "Done.") })

	// The tmux session going away.
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the bridge did not stop")
	}
	select {
	case <-agent.closed:
	default:
		t.Error("the session was not closed")
	}
	if !host.unbound {
		t.Error("not unbound")
	}
	if _, err := acpbridge.ReadLockfile(runtime, "task-1"); err == nil {
		t.Error("lockfile left behind")
	}
	text := transcript.String()
	for _, want := range []string{"> hello", "> from the pane", "Done."} {
		if !strings.Contains(text, want) {
			t.Errorf("transcript lacks %q:\n%s", want, text)
		}
	}
}

func TestRunACPBridgeSaysHowToSignIn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	host := &fakeBridgeHost{}
	agent, start, _ := startScripted(t, true)
	var transcript lockedBuffer
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunACPBridge(ctx, nil, ACPBridgeOptions{Tool: "antigravity", TaskID: "task-1", RuntimeDir: t.TempDir(),
			Command: []string{"agy", "acp"}, CWD: "/work", Host: host, Transcript: &transcript, StartAgent: start})
	}()
	<-agent.newParams
	waitUntil(t, "error activity", func() bool {
		return host.read(func(h *fakeBridgeHost) bool {
			return len(h.activities) > 0 && h.activities[len(h.activities)-1] == "error"
		})
	})
	waitUntil(t, "hint", func() bool { return strings.Contains(transcript.String(), AntigravitySignIn) })
	// The panel says so too.
	resp, err := http.Get(host.endpoint + "/v1/sessions/task-1/events")
	if err == nil {
		resp.Body.Close()
	}
	cancel()
	<-done
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func mustMarshal(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A bridge's running subagents are the agent's subagent jobs, the one that
// waits on a request of its own as waiting.
func TestABridgesSubagentsAreTheAgentsSubagentJobs(t *testing.T) {
	t.Parallel()
	got := subagentJobs([]acpbridge.Subagent{
		{ID: "spawn-1", Label: "Researcher", State: acpbridge.ActivityWorking},
		{ID: "spawn-2", Label: "Writer", State: acpbridge.ActivityWaiting},
	})
	want := []store.BackgroundJob{
		{Kind: store.JobSubagent, ID: "spawn-1", Label: "Researcher", State: store.ActivityWorking},
		{Kind: store.JobSubagent, ID: "spawn-2", Label: "Writer", State: store.ActivityWaiting},
	}
	if mustMarshal(t, got) != mustMarshal(t, want) {
		t.Errorf("jobs = %+v", got)
	}
	if jobs := subagentJobs(nil); jobs == nil || len(jobs) != 0 {
		t.Errorf("none running = %#v, want an empty list", jobs)
	}
}
