package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/chimera"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// contextHarness drives a contextWatcher with a pretend endpoint: what its
// /context answers, and the events its stream delivers.
type contextHarness struct {
	t       *testing.T
	watcher *contextWatcher

	mu        sync.Mutex
	sent      []WSMessage
	handlers  map[string]func(chimera.EventEnvelope)
	stops     map[string]int
	readings  map[string]*chimera.SessionContext
	subscribe map[string]error
	// readGate, when set, holds every read until it is closed.
	readGate chan struct{}
	reads    int
	// dropOnce makes the first subscription return at once, as a dropped
	// stream; onDrop runs before it returns.
	dropOnce bool
	dropped  bool
	onDrop   func(endpoint string)
}

func newContextHarness(t *testing.T) *contextHarness {
	t.Helper()
	h := &contextHarness{t: t, handlers: map[string]func(chimera.EventEnvelope){}, stops: map[string]int{}, readings: map[string]*chimera.SessionContext{}, subscribe: map[string]error{}}
	h.watcher = newContextWatcher(func(message WSMessage) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.sent = append(h.sent, message)
	})
	h.watcher.sessions = func(_ context.Context, taskID string) (*store.AgentSession, error) {
		endpoint, sessionID := "http://"+taskID, "session-"+taskID
		return &store.AgentSession{TaskID: taskID, ChimeraEndpoint: &endpoint, ChimeraSessionID: &sessionID}, nil
	}
	h.watcher.read = func(_ context.Context, endpoint, _ string) (*chimera.SessionContext, error) {
		h.mu.Lock()
		h.reads++
		gate := h.readGate
		h.mu.Unlock()
		if gate != nil {
			<-gate
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		reading, ok := h.readings[endpoint]
		if !ok {
			return nil, errors.New("no reading")
		}
		return reading, nil
	}
	h.watcher.subscribeEvents = func(ctx context.Context, endpoint, _, _ string, onEvent func(chimera.EventEnvelope)) error {
		h.mu.Lock()
		if err := h.subscribe[endpoint]; err != nil {
			h.mu.Unlock()
			return err
		}
		if h.dropOnce && !h.dropped {
			h.dropped = true
			onDrop := h.onDrop
			h.mu.Unlock()
			if onDrop != nil {
				onDrop(endpoint)
			}
			return errors.New("stream dropped")
		}
		h.handlers[endpoint] = onEvent
		h.mu.Unlock()
		<-ctx.Done()
		h.mu.Lock()
		h.stops[endpoint]++
		h.mu.Unlock()
		return ctx.Err()
	}
	h.watcher.retryDelay = time.Millisecond
	h.watcher.reconcileInterval = time.Hour
	t.Cleanup(h.watcher.Stop)
	return h
}

func (h *contextHarness) emitUsage(taskID string, used, window int) {
	h.t.Helper()
	data, _ := json.Marshal(map[string]any{"type": "usage_updated", "usedContextTokens": used, "contextWindow": window})
	h.waitFor(func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.handlers["http://"+taskID] != nil
	})
	h.mu.Lock()
	handler := h.handlers["http://"+taskID]
	h.mu.Unlock()
	handler(chimera.EventEnvelope{Type: "usage_updated", Data: data})
}

func (h *contextHarness) contextMessages() []WSMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []WSMessage
	for _, message := range h.sent {
		if message.Type == MsgAgentContext {
			out = append(out, message)
		}
	}
	return out
}

func (h *contextHarness) waitFor(ok func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			h.t.Fatal("condition not met in time")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestContextWatcherSendsTheFirstReadingOfAWatchedAgent(t *testing.T) {
	t.Parallel()
	h := newContextHarness(t)
	used := 90_400
	h.readings["http://task-a"] = &chimera.SessionContext{ContextWindow: 1_000_000, LastPromptTokens: &used}

	h.watcher.Reconcile([]string{"task-a"})

	h.waitFor(func() bool { return len(h.contextMessages()) == 1 })
	got := h.contextMessages()[0]
	if got.AgentID != "task-a" || got.ContextUsed != 90_400 || got.ContextWindow != 1_000_000 {
		t.Fatalf("message = %+v", got)
	}
	if reading, ok := h.watcher.Context("task-a"); !ok || reading.Used != 90_400 {
		t.Fatalf("Context(task-a) = %+v, %v", reading, ok)
	}
}

func TestContextWatcherPushesAChangeAndNothingWhenTheFillStaysTheSame(t *testing.T) {
	t.Parallel()
	h := newContextHarness(t)
	h.watcher.Reconcile([]string{"task-a"})

	h.emitUsage("task-a", 1000, 200_000)
	h.emitUsage("task-a", 1000, 200_000)
	h.emitUsage("task-a", 5000, 200_000)

	h.waitFor(func() bool { return len(h.contextMessages()) == 2 })
	if got := h.contextMessages(); got[0].ContextUsed != 1000 || got[1].ContextUsed != 5000 {
		t.Fatalf("messages = %+v", got)
	}
}

// A turn that ended without a usage_updated still leaves the meter at the
// last reading: the watcher re-reads the session at run_finished and picks
// up what the event stream missed.
func TestContextWatcherRefreshesTheReadingWhenATurnFinishes(t *testing.T) {
	t.Parallel()
	h := newContextHarness(t)
	used := 1000
	h.readings["http://task-a"] = &chimera.SessionContext{ContextWindow: 200_000, LastPromptTokens: &used}

	h.watcher.Reconcile([]string{"task-a"})
	h.waitFor(func() bool { return len(h.contextMessages()) == 1 })

	// The session moves on without an update event.
	used = 5000
	h.emit("task-a", map[string]any{"type": "run_finished", "reason": "stop"})

	h.waitFor(func() bool { return len(h.contextMessages()) == 2 })
	if got := h.contextMessages()[1]; got.ContextUsed != 5000 || got.ContextWindow != 200_000 {
		t.Fatalf("message = %+v, want the refreshed 5000", got)
	}
}

// Reconciling an existing watch re-reads it (rate-limited), so a list
// refresh recovers a reading the event stream missed.
func TestContextWatcherReconcileReReadsAnExistingWatch(t *testing.T) {
	t.Parallel()
	h := newContextHarness(t)
	used := 1000
	h.readings["http://task-a"] = &chimera.SessionContext{ContextWindow: 200_000, LastPromptTokens: &used}

	h.watcher.Reconcile([]string{"task-a"})
	h.waitFor(func() bool { return len(h.contextMessages()) == 1 })

	used = 5000
	h.watcher.reconcileInterval = 0
	h.watcher.Reconcile([]string{"task-a"})
	h.waitFor(func() bool { return len(h.contextMessages()) == 2 })
	if got := h.contextMessages()[1]; got.ContextUsed != 5000 {
		t.Fatalf("message = %+v, want the reconcile's re-read 5000", got)
	}
}

// A refresh read that answers after a newer event reading landed must not
// overwrite it, and a second turn-end while a refresh is in flight must not
// ask for a second read.
func TestContextWatcherRefreshDropsAReadingSupersededByAnEvent(t *testing.T) {
	t.Parallel()
	h := newContextHarness(t)
	used := 1000
	h.readings["http://task-a"] = &chimera.SessionContext{ContextWindow: 200_000, LastPromptTokens: &used}

	h.watcher.Reconcile([]string{"task-a"})
	h.waitFor(func() bool { return len(h.contextMessages()) == 1 })

	// Hold the next read: two turn ends trigger one refresh, then a newer
	// event reading lands before the refresh answers.
	h.waitFor(func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.handlers["http://task-a"] != nil
	})
	h.mu.Lock()
	h.readGate = make(chan struct{})
	h.mu.Unlock()
	used = 5000
	h.emit("task-a", map[string]any{"type": "run_finished", "reason": "stop"})
	h.emit("task-a", map[string]any{"type": "run_finished", "reason": "stop"})
	h.waitFor(func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.reads == 2
	})
	h.emitUsage("task-a", 9000, 200_000)
	h.mu.Lock()
	close(h.readGate)
	h.mu.Unlock()

	h.waitFor(func() bool { return len(h.contextMessages()) == 2 })
	time.Sleep(20 * time.Millisecond)
	if got := h.contextMessages(); len(got) != 2 || got[1].ContextUsed != 9000 {
		t.Fatalf("messages = %+v, want the initial reading and the event's 9000", got)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.reads != 2 {
		t.Fatalf("reads = %d, want one initial and one refresh", h.reads)
	}
}

// When the session reports no current fill after a compaction, the meter
// clears instead of keeping the pre-compaction reading.
func TestContextWatcherClearsAReadingTheSessionNoLongerReports(t *testing.T) {
	t.Parallel()
	h := newContextHarness(t)
	used := 180_000
	h.readings["http://task-a"] = &chimera.SessionContext{ContextWindow: 200_000, LastPromptTokens: &used}

	h.watcher.Reconcile([]string{"task-a"})
	h.waitFor(func() bool { return len(h.contextMessages()) == 1 })

	h.mu.Lock()
	h.readings["http://task-a"] = &chimera.SessionContext{ContextWindow: 200_000, LastPromptTokens: nil}
	h.mu.Unlock()
	h.emit("task-a", map[string]any{"type": "compaction_finished", "tokensBefore": 180_000})
	h.waitFor(func() bool { return len(h.contextMessages()) == 2 })
	if got := h.contextMessages()[1]; got.ContextUsed != 0 || got.ContextWindow != 200_000 {
		t.Fatalf("message = %+v, want a window-only clear", got)
	}
	if _, ok := h.watcher.Context("task-a"); ok {
		t.Fatal("a cleared reading is still held")
	}
}

// A stream that drops re-reads the session before subscribing again, so
// what changed while it was down is not lost.
func TestContextWatcherReReadsWhenItsStreamDrops(t *testing.T) {
	t.Parallel()
	h := newContextHarness(t)
	used := 1000
	h.readings["http://task-a"] = &chimera.SessionContext{ContextWindow: 200_000, LastPromptTokens: &used}
	h.dropOnce = true
	h.onDrop = func(endpoint string) {
		used = 5000
		h.mu.Lock()
		h.readings[endpoint] = &chimera.SessionContext{ContextWindow: 200_000, LastPromptTokens: &used}
		h.mu.Unlock()
	}

	h.watcher.Reconcile([]string{"task-a"})
	h.waitFor(func() bool { return len(h.contextMessages()) == 2 })
	if got := h.contextMessages()[1]; got.ContextUsed != 5000 {
		t.Fatalf("message = %+v, want the re-read 5000", got)
	}
}

func TestContextWatcherIgnoresOtherEvents(t *testing.T) {
	t.Parallel()
	h := newContextHarness(t)
	h.watcher.Reconcile([]string{"task-a"})
	h.waitFor(func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.handlers["http://task-a"] != nil
	})
	h.mu.Lock()
	handler := h.handlers["http://task-a"]
	h.mu.Unlock()
	handler(chimera.EventEnvelope{Type: "assistant_text_delta", Data: json.RawMessage(`{"type":"assistant_text_delta","delta":"hi"}`)})

	if got := h.contextMessages(); len(got) != 0 {
		t.Fatalf("messages = %+v", got)
	}
}

func TestContextWatcherStopsWatchingAnAgentNoLongerListed(t *testing.T) {
	t.Parallel()
	h := newContextHarness(t)
	h.watcher.Reconcile([]string{"task-a", "task-b"})
	h.emitUsage("task-a", 10, 100)

	h.watcher.Reconcile([]string{"task-b"})

	h.waitFor(func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.stops["http://task-a"] == 1
	})
	if _, ok := h.watcher.Context("task-a"); ok {
		t.Fatal("an agent no longer watched still has a reading")
	}
}

func TestContextWatcherGivesUpOnAnEndpointThatKeepsFailing(t *testing.T) {
	t.Parallel()
	h := newContextHarness(t)
	h.subscribe["http://task-a"] = errors.New("connection refused")

	h.watcher.Reconcile([]string{"task-a"})

	h.waitFor(func() bool { return !h.watcher.watching("task-a") })
}

func TestAgentsEndpointCarriesTheLastContextReading(t *testing.T) {
	t.Parallel()
	agents := &promptAgentService{agent: service.AgentSession{TaskID: "task-a", AgentKind: "claude-code", Status: "running"}, chimeraEndpoint: "http://bridge", chimeraSessionID: "session"}
	srv := New(&mockBoardService{}, agents, nil, ":0")
	t.Cleanup(srv.agentContexts.Stop)
	srv.agentContexts.read = func(context.Context, string, string) (*chimera.SessionContext, error) {
		used := 4200
		return &chimera.SessionContext{ContextWindow: 200_000, LastPromptTokens: &used}, nil
	}
	srv.agentContexts.subscribeEvents = func(ctx context.Context, _, _, _ string, _ func(chimera.EventEnvelope)) error {
		<-ctx.Done()
		return ctx.Err()
	}
	srv.agentContexts.sessions = func(_ context.Context, taskID string) (*store.AgentSession, error) {
		endpoint, sessionID := "http://bridge", "session"
		return &store.AgentSession{TaskID: taskID, ChimeraEndpoint: &endpoint, ChimeraSessionID: &sessionID}, nil
	}

	get := func() AgentResponse {
		req := httptest.NewRequest(http.MethodGet, "/api/agents", nil)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		var resp []AgentResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || len(resp) != 1 {
			t.Fatalf("body = %s, err = %v", w.Body.String(), err)
		}
		return resp[0]
	}
	get()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := get(); got.ContextUsed == 4200 && got.ContextWindow == 200_000 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("agent = %+v", get())
		}
		time.Sleep(time.Millisecond)
	}
}

// With the service layer's approval watcher holding each agent's stream, the
// context watcher opens none of its own and reads the events it is given.
func TestContextWatcherReadsTheEventsItIsGivenInsteadOfItsOwnStream(t *testing.T) {
	t.Parallel()
	h := newContextHarness(t)
	subscribed := false
	h.watcher.subscribeEvents = func(context.Context, string, string, string, func(chimera.EventEnvelope)) error {
		subscribed = true
		return nil
	}
	h.watcher.UseExternalEvents()
	h.watcher.Reconcile([]string{"task-a"})
	h.waitFor(func() bool { return h.watcher.watching("task-a") })

	data, _ := json.Marshal(map[string]any{"type": "usage_updated", "usedContextTokens": 1200, "contextWindow": 200_000})
	h.watcher.Observe("task-a", chimera.EventEnvelope{Type: "usage_updated", Data: data})
	h.watcher.Observe("task-b", chimera.EventEnvelope{Type: "usage_updated", Data: data})

	h.waitFor(func() bool { return len(h.contextMessages()) == 1 })
	if got := h.contextMessages()[0]; got.AgentID != "task-a" || got.ContextUsed != 1200 {
		t.Fatalf("message = %+v", got)
	}
	time.Sleep(20 * time.Millisecond)
	if subscribed {
		t.Fatal("the context watcher opened its own stream")
	}
	if !h.watcher.watching("task-a") {
		t.Fatal("the agent is no longer watched")
	}
}

// A reviewer slot's events fill the reviewer's context meter, which the
// agents list names LEG-1_reviewer, and not its task's main agent's.
func TestAReviewerSlotsContextIsItsOwn(t *testing.T) {
	t.Parallel()
	h := newContextHarness(t)
	s := New(nil, nil, nil, "")
	s.agentContexts = h.watcher
	events := &fakeAgentEvents{}
	s.UseAgentEvents(events)
	h.watcher.Reconcile([]string{"LEG-1", "LEG-1_reviewer"})
	h.waitFor(func() bool { return h.watcher.watching("LEG-1_reviewer") })

	data, _ := json.Marshal(map[string]any{"type": "usage_updated", "usedContextTokens": 900, "contextWindow": 200_000})
	for _, listener := range events.listeners {
		listener(service.WatchedAgent{TaskID: "LEG-1", Slot: service.SlotReviewer, ExecutionID: "ex-r"}, chimera.EventEnvelope{Type: "usage_updated", Data: data})
	}

	h.waitFor(func() bool { return len(h.contextMessages()) == 1 })
	if got := h.contextMessages()[0]; got.AgentID != "LEG-1_reviewer" || got.ContextUsed != 900 {
		t.Fatalf("message = %+v, want the reviewer's", got)
	}
	if _, ok := h.watcher.Context("LEG-1"); ok {
		t.Fatal("the main agent got the reviewer's reading")
	}
}

func (h *contextHarness) emit(taskID string, event map[string]any) {
	h.t.Helper()
	data, _ := json.Marshal(event)
	h.mu.Lock()
	handler := h.handlers["http://"+taskID]
	h.mu.Unlock()
	handler(chimera.EventEnvelope{Type: event["type"].(string), Data: data})
}

// A finished compaction says how full the context is now: Chimera's says so
// without a usage_updated, so the meter follows it for every tool.
func TestContextWatcherFollowsAFinishedCompaction(t *testing.T) {
	t.Parallel()
	h := newContextHarness(t)
	h.watcher.Reconcile([]string{"task-a"})
	h.emitUsage("task-a", 180_000, 200_000)

	h.emit("task-a", map[string]any{"type": "compaction_finished", "tokensBefore": 180_000, "tokensAfter": 31_000})
	h.emit("task-a", map[string]any{"type": "compaction_finished"})

	h.waitFor(func() bool { return len(h.contextMessages()) == 2 })
	if got := h.contextMessages()[1]; got.ContextUsed != 31_000 || got.ContextWindow != 200_000 {
		t.Fatalf("message = %+v", got)
	}
	time.Sleep(20 * time.Millisecond)
	if got := len(h.contextMessages()); got != 2 {
		t.Fatalf("%d messages, want none for a compaction without a size", got)
	}
}
