package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// ipcWorkItemsChanged tells the other Legato processes of the state
// engine's writes and sweeps; Content is the event's payload as JSON, with
// the instance whose items they are: a broadcast reaches every Legato of the
// user, those on another data folder too.
const ipcWorkItemsChanged = "work_items_changed"

// workItemsSendWait is how long one socket may take to accept a message.
const workItemsSendWait = 2 * time.Second

func broadcastWorkItems(ctx context.Context, msg ipc.Message) {
	ipc.BroadcastEach(ctx, workItemsSendWait, msg)
}

// workItemsTeller tells the other processes what the engine wrote, one
// message after another so that revisions arrive in order: what is told
// while one is sent goes as one message. The engine never waits. The message
// names this process, which ignores it, and this Legato. Nil sends nothing.
func workItemsTeller(ctx context.Context, db *store.Store, send func(context.Context, ipc.Message)) func(events.WorkItemsChangedPayload) {
	if send == nil {
		return nil
	}
	instance, err := service.InstanceID(ctx, db)
	if err != nil {
		log.Printf("work items: other processes are not told: %v", err)
		return nil
	}
	t := &workTeller{instance: instance, send: send, wake: make(chan struct{}, 1)}
	go t.run(ctx)
	return t.tell
}

type workTeller struct {
	instance string
	send     func(context.Context, ipc.Message)
	wake     chan struct{}

	mu   sync.Mutex
	told *events.WorkItemsChangedPayload
}

func (t *workTeller) tell(p events.WorkItemsChangedPayload) {
	t.mu.Lock()
	if t.told != nil {
		p = toldTogether(*t.told, p)
	}
	t.told = &p
	t.mu.Unlock()
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

func (t *workTeller) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.wake:
		}
		t.mu.Lock()
		p := t.told
		t.told = nil
		t.mu.Unlock()
		if p == nil {
			continue
		}
		p.Instance = t.instance
		if raw, err := json.Marshal(p); err == nil {
			t.send(ctx, ipc.Message{Type: ipcWorkItemsChanged, Content: string(raw), PID: os.Getpid()})
		}
	}
}

// toldTogether is two messages as one, at the later's revision. Its time is
// the sweep's when one is (the last, of two), else the earlier's: no item
// was read before it.
func toldTogether(first, then events.WorkItemsChangedPayload) events.WorkItemsChangedPayload {
	both := then
	if !then.Sweep {
		both.AsOf, both.Sweep, both.Unread = first.AsOf, first.Sweep, first.Unread
	}
	both.Revision = max(first.Revision, then.Revision)
	both.TaskIDs = slices.Concat(first.TaskIDs, then.TaskIDs)
	slices.Sort(both.TaskIDs)
	both.TaskIDs = slices.Compact(both.TaskIDs)
	both.Resync = first.Resync || then.Resync
	if both.Resync {
		both.TaskIDs = nil
	}
	return service.LimitWorkItems(both)
}

// workItemsHearer takes the messages of other processes' engines, and puts
// on bus what those on this database wrote: not this process's own message,
// nor another Legato's, nor one that cannot be read. It says whether a
// message was one of them.
func workItemsHearer(db *store.Store, bus *events.Bus) func(ipc.Message) bool {
	instance, err := service.InstanceID(context.Background(), db)
	if err != nil {
		log.Printf("work items: other processes are not heard: %v", err)
	}
	return func(msg ipc.Message) bool {
		if msg.Type != ipcWorkItemsChanged {
			return false
		}
		var p events.WorkItemsChangedPayload
		if err == nil && msg.PID != os.Getpid() && json.Unmarshal([]byte(msg.Content), &p) == nil && p.Instance == instance {
			bus.Publish(events.Event{Type: events.EventWorkItemsChanged, At: time.Now(), Payload: p})
		}
		return true
	}
}
