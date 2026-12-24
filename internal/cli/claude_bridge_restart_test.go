package cli_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// A Legato restart takes the Claude Code bridge down with it, while the hook
// holding an AskUserQuestion lives on in Claude Code's process tree. These
// tests hold the hook to asking the next bridge (LEG-875).

// restartableClaude is a Claude Code session behind a host broker that a
// test can restart, with its relay running as the mod runs it.
type restartableClaude struct {
	t       *testing.T
	s       *store.Store
	taskID  string
	token   string
	socket  string
	deps    cli.BrokerDeps
	server  *broker.Server
	ready   chan string
	// lines are the commands the relay wrote for the mod, but ready.
	lines   chan map[string]any
	session *store.AgentSession
}

func newRestartableClaude(t *testing.T, taskID string, change ...func(*cli.BrokerDeps)) *restartableClaude {
	t.Helper()
	s := newTestStore(t)
	session := seedRunningClaudeAgent(t, s, taskID)
	linkNativeTestExecution(t, s, session)
	token := "lgb_" + taskID
	if err := s.SetExecutionBrokerToken(context.Background(), "native-"+taskID, service.HashBrokerToken(token)); err != nil {
		t.Fatal(err)
	}
	c := &restartableClaude{
		t: t, s: s, taskID: taskID, token: token, session: session,
		socket: filepath.Join(t.TempDir(), "broker.sock"),
		deps:   cli.BrokerDeps{ClaudeRuntimeDir: t.TempDir()},
		ready:  make(chan string, 8),
		lines:  make(chan map[string]any, 64),
	}
	for _, configure := range change {
		configure(&c.deps)
	}
	c.start()
	t.Cleanup(func() {
		if c.server != nil {
			_ = c.server.Close()
		}
	})
	reader, writer := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		err := cli.RunClaudeRelay(ctx, c.socket, token, writer)
		writer.CloseWithError(err)
	}()
	go func() {
		scanner := bufio.NewScanner(reader)
		for scanner.Scan() {
			var command struct{ Type, URL string }
			if json.Unmarshal(scanner.Bytes(), &command) == nil && command.Type == "ready" {
				c.ready <- command.URL
				continue
			}
			var line map[string]any
			if json.Unmarshal(scanner.Bytes(), &line) == nil {
				select {
				case c.lines <- line:
				default:
				}
			}
		}
	}()
	t.Cleanup(func() { cancel(); reader.Close(); <-done })
	return c
}

func (c *restartableClaude) start() {
	c.t.Helper()
	server, err := broker.Listen(c.socket, cli.NewBrokerHandler(c.s, c.deps))
	if err != nil {
		c.t.Fatal(err)
	}
	c.server = server
}

// restart stops the broker as a Legato shutdown does, its bridges with it,
// and starts another.
func (c *restartableClaude) restart() {
	c.t.Helper()
	if err := c.server.Close(); err != nil {
		c.t.Fatal(err)
	}
	c.start()
}

// nextBridge is the public endpoint of the next bridge the mod is told of.
func (c *restartableClaude) nextBridge() string {
	c.t.Helper()
	select {
	case endpoint := <-c.ready:
		return endpoint
	case <-time.After(15 * time.Second):
		c.t.Fatal("the mod was never told of a bridge")
		return ""
	}
}

// describe posts the mod's hello to a bridge, as it does to every new one.
func (c *restartableClaude) describe(endpoint string) {
	c.t.Helper()
	body := `{"events":[{"type":"hello","sessionId":"claude-1","cwd":"/work","model":"claude-opus-5-5"}]}`
	resp, err := http.Post(endpoint+"/mod/events", "application/json", strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		c.t.Fatalf("hello = %d", resp.StatusCode)
	}
}

// control is the endpoint Legato itself holds for the bridge at public:
// the same address with the host's key.
func (c *restartableClaude) control(public string) string {
	c.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		session, err := c.s.GetAgentSessionByTaskID(context.Background(), c.taskID)
		if err != nil {
			c.t.Fatal(err)
		}
		if session.ChimeraEndpoint == nil {
			continue
		}
		bound, err := url.Parse(*session.ChimeraEndpoint)
		if err != nil {
			c.t.Fatal(err)
		}
		withoutKey := *bound
		withoutKey.User = nil
		if withoutKey.String() == public {
			return bound.String()
		}
	}
	c.t.Fatalf("Legato never bound %s", public)
	return ""
}

// watch subscribes to a bridge's events as Legato's viewers do.
func (c *restartableClaude) watch(control string) {
	c.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, control+"/v1/sessions/"+c.taskID+"/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		c.t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, resp.Body) }()
	c.t.Cleanup(func() { cancel(); resp.Body.Close() })
}

type pendingQuestion struct {
	RequestID string `json:"requestId"`
	Questions []struct {
		ID       string `json:"id"`
		Question string `json:"question"`
	} `json:"questions"`
}

// pendingQuestions waits for the bridge at control to list a question.
func (c *restartableClaude) pendingQuestions(control string) []pendingQuestion {
	c.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		resp, err := http.Get(control + "/v1/sessions/" + c.taskID)
		if err != nil {
			continue
		}
		var snap struct {
			PendingQuestions []pendingQuestion `json:"pendingQuestions"`
		}
		err = json.NewDecoder(resp.Body).Decode(&snap)
		resp.Body.Close()
		if err == nil && len(snap.PendingQuestions) > 0 {
			return snap.PendingQuestions
		}
	}
	c.t.Fatal("the bridge never listed the question")
	return nil
}

func TestQuestionOpenAcrossARestartIsAnsweredFromTheNewBridge(t *testing.T) {
	t.Parallel()
	claude := newRestartableClaude(t, "restart-question")
	first := claude.nextBridge()
	claude.describe(first)
	firstControl := claude.control(first)
	claude.watch(firstControl)

	payload, _ := json.Marshal(permissionPayload("AskUserQuestion", colorQuestion()))
	printed := make(chan string, 1)
	go func() {
		printed <- cli.ClaudeBridgeHook(context.Background(), bytes.NewReader(payload), cli.ClaudeBridgeHookOptions{
			URL:     first,
			Resolve: cli.BrokerBridgeEndpoint(claude.socket, claude.token),
		})
	}()
	before := claude.pendingQuestions(firstControl)

	claude.restart()
	second := claude.nextBridge()
	if second == first {
		t.Fatal("the restarted host reused the bridge's address")
	}
	claude.describe(second)
	secondControl := claude.control(second)
	claude.watch(secondControl)

	after := claude.pendingQuestions(secondControl)
	if len(after) != 1 || after[0].RequestID != before[0].RequestID || after[0].Questions[0].Question != "Which color?" {
		t.Fatalf("after the restart the bridge lists %+v, before it listed %+v", after, before)
	}
	answer, _ := json.Marshal(map[string]any{"answers": map[string]any{after[0].Questions[0].ID: []string{"Blue"}}})
	resp, err := http.Post(secondControl+"/v1/sessions/"+claude.taskID+"/questions/"+after[0].RequestID, "application/json", bytes.NewReader(answer))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("answer = %d", resp.StatusCode)
	}

	select {
	case output := <-printed:
		decision := decisionOf(t, output)
		input, _ := decision["updatedInput"].(map[string]any)
		if decision["behavior"] != "allow" || !reflect.DeepEqual(input["answers"], map[string]any{"Which color?": "Blue"}) {
			t.Fatalf("hook printed %s", output)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the answer never reached the hook")
	}
}

func TestBridgeEndpointIsTheLiveBridgesPublicAddress(t *testing.T) {
	t.Parallel()
	claude := newRestartableClaude(t, "endpoint-claude")
	public := claude.nextBridge()

	resolved, err := cli.BrokerBridgeEndpoint(claude.socket, claude.token)(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if resolved != public {
		t.Fatalf("resolved %q, want %q", resolved, public)
	}
	if u, _ := url.Parse(resolved); u.User != nil {
		t.Fatal("the endpoint carries the host's key")
	}
}

func TestBridgeEndpointIsOnlyForAClaudeSession(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	_, token := brokerSession(t, s, "shell-session")
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{})
	if _, err := call(h, token, "claude.bridge.endpoint", nil); code(err) != "forbidden" {
		t.Fatalf("non-Claude caller: %v", err)
	}
}

func TestBridgeEndpointWaitsThenSaysTheHostHasNoBridge(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	session := seedRunningClaudeAgent(t, s, "no-bridge-yet")
	linkNativeTestExecution(t, s, session)
	token := "lgb_no_bridge_yet"
	if err := s.SetExecutionBrokerToken(context.Background(), "native-no-bridge-yet", service.HashBrokerToken(token)); err != nil {
		t.Fatal(err)
	}
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{ClaudeBridgeWait: 50 * time.Millisecond})
	if _, err := call(h, token, "claude.bridge.endpoint", nil); code(err) != "host_unavailable" {
		t.Fatalf("with no bridge: %v", err)
	}
}

func TestBridgeHookGivesUpWhenNoBridgeComesBack(t *testing.T) {
	t.Parallel()
	gone := newFakeBridge(t)
	gone.server.Close()
	resolves := 0
	output := cli.ClaudeBridgeHook(context.Background(),
		strings.NewReader(mustJSON(t, permissionPayload("AskUserQuestion", colorQuestion()))),
		cli.ClaudeBridgeHookOptions{
			URL: gone.url(),
			Resolve: func(context.Context) (string, error) {
				resolves++
				return "", broker.ErrUnreachable
			},
			RecoveryBudget: 100 * time.Millisecond,
			RetryDelay:     10 * time.Millisecond,
		})
	if output != "" || resolves == 0 {
		t.Fatalf("hook printed %q after %d resolves", output, resolves)
	}
}

func TestBridgeHookGivesUpWhenTheHostRefusesToSay(t *testing.T) {
	t.Parallel()
	closing := newFakeBridge(t, map[string]any{"decision": "closed"})
	resolves := 0
	output := cli.ClaudeBridgeHook(context.Background(),
		strings.NewReader(mustJSON(t, permissionPayload("AskUserQuestion", colorQuestion()))),
		cli.ClaudeBridgeHookOptions{
			URL: closing.url(),
			Resolve: func(context.Context) (string, error) {
				resolves++
				return "", &broker.Error{Code: "unknown_op", Message: "no such operation"}
			},
			RecoveryBudget: time.Minute,
			RetryDelay:     10 * time.Millisecond,
		})
	if output != "" || resolves != 1 {
		t.Fatalf("hook printed %q after %d resolves", output, resolves)
	}
}

func TestBridgeHookAsksTheNextBridgeWithTheSameRequest(t *testing.T) {
	t.Parallel()
	closing := newFakeBridge(t, map[string]any{"decision": "closed"})
	next := newFakeBridge(t, map[string]any{"decision": "allow", "answers": map[string]any{"Which color?": "Red"}})
	output := cli.ClaudeBridgeHook(context.Background(),
		strings.NewReader(mustJSON(t, permissionPayload("AskUserQuestion", colorQuestion()))),
		cli.ClaudeBridgeHookOptions{
			URL:        closing.url(),
			Resolve:    func(context.Context) (string, error) { return next.url(), nil },
			RetryDelay: 10 * time.Millisecond,
		})
	if decision := decisionOf(t, output); decision["behavior"] != "allow" {
		t.Fatalf("hook printed %s", output)
	}
	if len(next.asked) != 1 || next.asked[0]["requestId"] != closing.asked[0]["requestId"] || next.asked[0]["resumed"] != true {
		t.Fatalf("first bridge was asked %v, the next %v", closing.asked, next.asked)
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
