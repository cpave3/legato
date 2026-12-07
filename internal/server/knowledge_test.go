package server

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
)

// A page a task wrote tells web clients, so the task's activity can show it.
func TestAKnowledgeChangeTellsWebClientsWhichTask(t *testing.T) {
	t.Parallel()
	bus := events.New()
	srv := NewWithSwarm(nil, nil, nil, "", nil, bus, "")
	messages := make(chan WSMessage, 4)
	srv.hub.add(&wsClient{ctx: context.Background(), sendFn: func(message WSMessage) { messages <- message }})
	srv.StartKnowledgeEvents()

	bus.Publish(events.Event{Type: events.EventKnowledgeChanged, Payload: events.KnowledgeChangedPayload{TaskID: "task-1"}})
	select {
	case message := <-messages:
		if message.Type != MsgKnowledgeChanged || message.TaskID != "task-1" {
			t.Fatalf("message = %+v", message)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no knowledge_changed reached web clients")
	}
}
