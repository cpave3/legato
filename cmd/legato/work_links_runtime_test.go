package main

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// The process that serves the broker computes the work items at start, and
// tells the others; one that does not serves what is kept, at its time.
func TestStartWorkComputesInTheBrokersProcessAlone(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := db.CreateTask(ctx, store.Task{ID: "card", Title: "A card", Status: "Doing", CreatedAt: "2026-11-30T00:00:00Z", UpdatedAt: "2026-11-30T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	theirs := events.New()
	reading := startWork(ctx, &config.Config{}, db, theirs, func() bool { return false }, nil)
	defer reading.stop()
	reader := reading.engine
	if items, err := reader.List(ctx); err != nil || len(items.Items) != 0 {
		t.Fatalf("the reader computed %+v, %v", items, err)
	}
	sent := make(chan ipc.Message, 8)
	owning := startWork(ctx, &config.Config{}, db, events.New(), func() bool { return true }, func(m ipc.Message) { sent <- m })
	var msg ipc.Message
	select {
	case msg = <-sent:
	case <-time.After(10 * time.Second):
		t.Fatal("no sweep at start")
	}
	owner := owning.engine
	owning.stop()
	// Its own message comes back to it, and to the process that only reads.
	own := events.New()
	heard := own.Subscribe(events.EventWorkItemsChanged)
	handleServeIPCMessage(msg, own, &recordingServeNotifier{})
	if len(heard) != 0 {
		t.Error("a process acted on its own message")
	}
	mine, err := owner.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	msg.PID++
	handleServeIPCMessage(msg, theirs, &recordingServeNotifier{})
	for deadline := time.Now().Add(5 * time.Second); !reader.AsOf().Equal(mine.AsOf); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the reader is as of %s, want %s", reader.AsOf(), mine.AsOf)
		}
	}
	served, err := reader.List(ctx)
	if err != nil || served.Revision != mine.Revision || len(served.Items) != 1 || served.Items[0].TaskID != "card" || served.Items[0].Revision != mine.Items[0].Revision {
		t.Errorf("serves %+v, %v; want %+v", served, err, mine)
	}
}

func TestWorkItemsChangedReachesTheBusInBothRuntimes(t *testing.T) {
	t.Parallel()
	msg := ipc.Message{Type: ipcWorkItemsChanged, Content: `{"task_ids":["card"],"revision":7}`, PID: -1}
	for name, handle := range map[string]func(ipc.Message, *events.Bus){
		"tui":   func(m ipc.Message, b *events.Bus) { handleIPCMessage(m, b, nil) },
		"serve": func(m ipc.Message, b *events.Bus) { handleServeIPCMessage(m, b, &recordingServeNotifier{}) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bus := events.New()
			ch := bus.Subscribe(events.EventWorkItemsChanged)
			handle(msg, bus)
			p, ok := drainEvent(t, ch).Payload.(events.WorkItemsChangedPayload)
			if !ok || p.Revision != 7 || len(p.TaskIDs) != 1 || p.TaskIDs[0] != "card" {
				t.Errorf("payload %+v", p)
			}
		})
	}
}
