package server

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/chimera"
	"github.com/cpave3/legato/internal/engine/store"
)

type chimeraStreamAgents struct {
	mu      sync.Mutex
	session store.AgentSession
	err     error
	reads   int
}

func (a *chimeraStreamAgents) HasChimeraEndpoint(context.Context, string) bool { return true }
func (a *chimeraStreamAgents) GetAgentSession(context.Context, string) (*store.AgentSession, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reads++
	if a.err != nil {
		return nil, a.err
	}
	session := a.session
	return &session, nil
}

func TestChimeraStreamStopsRefreshingEndedSession(t *testing.T) {
	t.Parallel()
	for _, open := range []bool{false, true} {
		t.Run(fmt.Sprintf("panel_open=%t", open), func(t *testing.T) {
			manager, emit := newTestChimeraStreamManager(t)
			agents := manager.agents.(*chimeraStreamAgents)
			client := newRecordingWSClient()
			manager.subscribe(client.wsClient, "task", "")
			defer manager.unsubscribeAll(client.wsClient)
			emit(chimera.EventEnvelope{EventID: "old"})
			old := manager.streams["task"]
			defer old.cancel()
			if !open {
				manager.unsubscribe(client.wsClient, "task")
			}
			server := &Server{chimeraStreams: manager, hub: newHub()}
			agents.mu.Lock()
			agents.err = fmt.Errorf("database busy")
			agents.mu.Unlock()
			server.NotifyAgentsChanged()
			if old.ctx.Err() != nil {
				t.Fatal("transient lookup failure stopped the stream")
			}
			agents.mu.Lock()
			agents.err = fmt.Errorf("lookup: %w", store.ErrNotFound)
			before := agents.reads
			agents.mu.Unlock()
			for range 5 {
				server.NotifyAgentsChanged()
			}
			agents.mu.Lock()
			reads := agents.reads - before
			agents.mu.Unlock()
			if reads != 1 || old.ctx.Err() == nil {
				t.Fatalf("ended session: %d reads, old upstream error %v", reads, old.ctx.Err())
			}
			if !open && manager.streams["task"] != nil {
				t.Fatal("idle stream kept after the execution ended")
			}
			if open {
				agents.mu.Lock()
				agents.err = nil
				agents.session.ExecutionID = "new"
				agents.mu.Unlock()
				manager.refreshBindings(true)
				manager.mu.Lock()
				current := manager.streams["task"]
				manager.mu.Unlock()
				if current == nil || current.executionID != "new" {
					t.Fatal("open panel did not follow the next execution")
				}
				defer current.cancel()
				manager.publish(current, chimera.EventEnvelope{EventID: "old"})
				got := client.messages(4)
				if len(got) != 4 || got[1].Type != MsgChimeraSyncRequired || got[2].Type != MsgChimeraSyncRequired || eventID(t, got[3]) != "old" {
					t.Fatalf("replacement replayed the old cursor: %+v", got)
				}
			}
		})
	}
}

func TestChimeraStreamFollowsReplacementExecution(t *testing.T) {
	t.Parallel()
	for _, sameEndpoint := range []bool{false, true} {
		t.Run(map[bool]string{false: "new endpoint", true: "reused endpoint"}[sameEndpoint], func(t *testing.T) {
			endpoint, sessionID := "http://old", "conversation"
			agents := &chimeraStreamAgents{session: store.AgentSession{ExecutionID: "old", ChimeraEndpoint: &endpoint, ChimeraSessionID: &sessionID}}
			manager := newChimeraStreamManager()
			manager.agents = agents
			type subscription struct {
				ctx             context.Context
				endpoint, since string
				emit            func(chimera.EventEnvelope)
			}
			started := make(chan subscription, 4)
			manager.subscribeEvents = func(ctx context.Context, endpoint, _, since string, emit func(chimera.EventEnvelope)) error {
				started <- subscription{ctx, endpoint, since, emit}
				<-ctx.Done()
				return ctx.Err()
			}
			next := func() subscription {
				t.Helper()
				select {
				case sub := <-started:
					return sub
				case <-time.After(time.Second):
					t.Fatal("replacement subscription never started")
					return subscription{}
				}
			}
			client := newRecordingWSClient()
			manager.subscribe(client.wsClient, "task", "")
			t.Cleanup(func() {
				manager.unsubscribeAll(client.wsClient)
				manager.mu.Lock()
				for _, stream := range manager.streams {
					stream.cancel()
				}
				manager.mu.Unlock()
			})
			old := next()
			old.emit(chimera.EventEnvelope{EventID: "reused-id", Type: "run_finished"})
			if len(client.messages(1)) != 1 {
				t.Fatal("old event not delivered")
			}
			newEndpoint := endpoint
			if !sameEndpoint {
				newEndpoint = "http://new"
			}
			agents.mu.Lock()
			agents.session.ExecutionID = "replacement"
			agents.session.ChimeraEndpoint = &newEndpoint
			agents.mu.Unlock()
			server := &Server{chimeraStreams: manager, hub: newHub()}
			server.NotifyAgentsChanged()
			replacement := next()
			if replacement.endpoint != newEndpoint || replacement.since != "" {
				t.Fatalf("replacement = %+v", replacement)
			}
			select {
			case <-old.ctx.Done():
			default:
				t.Fatal("old upstream still active")
			}
			old.emit(chimera.EventEnvelope{EventID: "stale", Type: "user_message"})
			replacement.emit(chimera.EventEnvelope{EventID: "reused-id", Type: "user_message"})
			messages := client.messages(3)
			if len(messages) != 3 || messages[1].Type != MsgChimeraSyncRequired || eventID(t, messages[2]) != "reused-id" {
				t.Fatalf("replacement messages = %+v", messages)
			}
		})
	}
}

func TestChimeraStreamRefreshesBindingOnReconnect(t *testing.T) {
	t.Parallel()
	endpoint, sessionID := "http://old", "conversation"
	agents := &chimeraStreamAgents{session: store.AgentSession{ChimeraEndpoint: &endpoint, ChimeraSessionID: &sessionID}}
	manager := newChimeraStreamManager()
	manager.agents = agents
	connected := make(chan string, 1)
	manager.subscribeEvents = func(ctx context.Context, endpoint, _, since string, emit func(chimera.EventEnvelope)) error {
		if endpoint == "http://old" {
			emit(chimera.EventEnvelope{EventID: "same-id", Type: "run_finished"})
			newEndpoint := "http://replacement"
			agents.mu.Lock()
			agents.session.ChimeraEndpoint = &newEndpoint
			agents.mu.Unlock()
			return nil
		}
		connected <- since
		emit(chimera.EventEnvelope{EventID: "same-id", Type: "user_message"})
		<-ctx.Done()
		return ctx.Err()
	}
	client := newRecordingWSClient()
	manager.subscribe(client.wsClient, "task", "")
	t.Cleanup(func() {
		manager.unsubscribeAll(client.wsClient)
		manager.mu.Lock()
		for _, stream := range manager.streams {
			stream.cancel()
		}
		manager.mu.Unlock()
	})
	select {
	case since := <-connected:
		if since != "" {
			t.Fatalf("old execution cursor forwarded: %q", since)
		}
	case <-time.After(time.Second):
		t.Fatal("upstream reconnect did not discover replacement binding")
	}
	messages := client.messages(3)
	if len(messages) != 3 || messages[1].Type != MsgChimeraSyncRequired || eventID(t, messages[2]) != "same-id" {
		t.Fatalf("replacement messages = %+v", messages)
	}
}

func TestChimeraStreamReplaysMissedEventsFromCursor(t *testing.T) {
	t.Parallel()
	manager, emit := newTestChimeraStreamManager(t)
	first := newRecordingWSClient()
	manager.subscribe(first.wsClient, "task-1", "")
	emit(chimera.EventEnvelope{EventID: "evt-1", Type: "user_message"})
	manager.unsubscribe(first.wsClient, "task-1")
	emit(chimera.EventEnvelope{EventID: "evt-2", Type: "assistant_text_done"})
	emit(chimera.EventEnvelope{EventID: "evt-3", Type: "run_finished"})

	reconnected := newRecordingWSClient()
	manager.subscribe(reconnected.wsClient, "task-1", "evt-1")

	messages := reconnected.messages(2)
	if len(messages) != 2 {
		t.Fatalf("replayed messages = %+v", messages)
	}
	if got := eventID(t, messages[0]); got != "evt-2" {
		t.Fatalf("first replay event = %q", got)
	}
	if got := eventID(t, messages[1]); got != "evt-3" {
		t.Fatalf("second replay event = %q", got)
	}
}

func TestChimeraStreamRemovesDisconnectedClientAfterGrace(t *testing.T) {
	t.Parallel()
	manager, _ := newTestChimeraStreamManager(t)
	manager.gracePeriod = time.Millisecond
	client := newRecordingWSClient()
	manager.subscribe(client.wsClient, "task-1", "")

	manager.unsubscribeAll(client.wsClient)

	deadline := time.Now().Add(time.Second)
	for {
		manager.mu.Lock()
		_, exists := manager.streams["task-1"]
		manager.mu.Unlock()
		if !exists {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("idle stream was not removed after grace period")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestChimeraStreamReplaysRetainedEventsAfterSyncForCursorlessSubscriber(t *testing.T) {
	t.Parallel()
	manager, emit := newTestChimeraStreamManager(t)
	first := newRecordingWSClient()
	manager.subscribe(first.wsClient, "task-1", "")
	emit(chimera.EventEnvelope{EventID: "spawn-call", Type: "tool_call_start"})
	emit(chimera.EventEnvelope{EventID: "spawned", Type: "subagent_spawned"})

	loadedMidRun := newRecordingWSClient()
	manager.subscribe(loadedMidRun.wsClient, "task-1", "")

	messages := loadedMidRun.messages(3)
	if len(messages) != 3 || messages[0].Type != MsgChimeraSyncRequired {
		t.Fatalf("messages = %+v", messages)
	}
	if got := eventID(t, messages[1]); got != "spawn-call" {
		t.Fatalf("first retained event = %q", got)
	}
	if got := eventID(t, messages[2]); got != "spawned" {
		t.Fatalf("second retained event = %q", got)
	}
}

func TestChimeraStreamRequestsSyncForUnknownCursor(t *testing.T) {
	t.Parallel()
	manager, _ := newTestChimeraStreamManager(t)
	client := newRecordingWSClient()

	manager.subscribe(client.wsClient, "task-1", "expired-event")

	messages := client.messages(1)
	if len(messages) != 1 || messages[0].Type != MsgChimeraSyncRequired {
		t.Fatalf("messages = %+v", messages)
	}
}

func newTestChimeraStreamManager(t *testing.T) (*chimeraStreamManager, func(chimera.EventEnvelope)) {
	t.Helper()
	endpoint, sessionID := "http://chimera", "session-1"
	manager := newChimeraStreamManager()
	manager.agents = &chimeraStreamAgents{session: store.AgentSession{ChimeraEndpoint: &endpoint, ChimeraSessionID: &sessionID}}
	manager.gracePeriod = time.Hour
	var mu sync.Mutex
	var handler func(chimera.EventEnvelope)
	manager.subscribeEvents = func(ctx context.Context, _, _, _ string, onEvent func(chimera.EventEnvelope)) error {
		mu.Lock()
		handler = onEvent
		mu.Unlock()
		<-ctx.Done()
		return ctx.Err()
	}
	emit := func(event chimera.EventEnvelope) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for {
			mu.Lock()
			current := handler
			mu.Unlock()
			if current != nil {
				current(event)
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("upstream subscription did not start")
			}
			time.Sleep(time.Millisecond)
		}
	}
	return manager, emit
}

type recordingWSClient struct {
	*wsClient
	mu       sync.Mutex
	received []WSMessage
}

func newRecordingWSClient() *recordingWSClient {
	recording := &recordingWSClient{}
	recording.wsClient = &wsClient{ctx: context.Background(), sendFn: func(message WSMessage) {
		recording.mu.Lock()
		recording.received = append(recording.received, message)
		recording.mu.Unlock()
	}}
	return recording
}

func (c *recordingWSClient) messages(want int) []WSMessage {
	deadline := time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		messages := append([]WSMessage(nil), c.received...)
		c.mu.Unlock()
		if len(messages) >= want || time.Now().After(deadline) {
			return messages
		}
		time.Sleep(time.Millisecond)
	}
}

func eventID(t *testing.T, message WSMessage) string {
	t.Helper()
	var event chimera.EventEnvelope
	if err := json.Unmarshal([]byte(message.Content), &event); err != nil {
		t.Fatalf("decode event: %v", err)
	}
	return event.EventID
}
