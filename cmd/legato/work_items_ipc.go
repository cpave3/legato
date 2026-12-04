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

// ipcWorkConditionsChanged tells them which cards' declared conditions changed
// in this process; Content is workConditionsTold as JSON.
const ipcWorkConditionsChanged = "work_conditions_changed"

type workConditionsTold struct {
	Instance string   `json:"instance"`
	TaskIDs  []string `json:"task_ids"`
}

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

// workConditionsTeller tells the other processes of cards whose declared
// conditions changed here, before it returns: a command that declared one
// ends after. Nil sends nothing.
func workConditionsTeller(ctx context.Context, db *store.Store, send func(context.Context, ipc.Message)) func(taskIDs []string) {
	if send == nil {
		return nil
	}
	return func(taskIDs []string) {
		instance, err := service.InstanceID(ctx, db)
		if err != nil {
			log.Printf("work items: other processes are not told of conditions: %v", err)
			return
		}
		if raw, err := json.Marshal(workConditionsTold{Instance: instance, TaskIDs: taskIDs}); err == nil {
			send(ctx, ipc.Message{Type: ipcWorkConditionsChanged, Content: string(raw), PID: os.Getpid()})
		}
	}
}

// workItemsHearer takes the messages of other processes' engines, and of
// conditions declared there, and puts on bus what those on this database
// said: not this process's own message, nor another Legato's, nor one that
// cannot be read. It says whether a message was one of them.
func workItemsHearer(db *store.Store, bus *events.Bus) func(ipc.Message) bool {
	instance, err := service.InstanceID(context.Background(), db)
	// codeeval-ignore lost-errors/log-and-continue: without this Legato's instance ID no message can be told as its own, so the hearer below (which checks err) hears none, the safe side
	if err != nil {
		log.Printf("work items: other processes are not heard: %v", err)
	}
	return func(msg ipc.Message) bool {
		hear := map[string]func(string) (events.Event, string){ipcWorkItemsChanged: heardWorkItems, ipcWorkConditionsChanged: heardWorkConditions}[msg.Type]
		if hear == nil {
			return false
		}
		if ev, of := hear(msg.Content); err == nil && msg.PID != os.Getpid() && of == instance && of != "" {
			ev.At = time.Now()
			bus.Publish(ev)
		}
		return true
	}
}

// heardWorkItems is what a message says, and of which Legato: "" for one that
// cannot be read.
func heardWorkItems(content string) (ev events.Event, instance string) {
	var p events.WorkItemsChangedPayload
	if json.Unmarshal([]byte(content), &p) != nil {
		return ev, ""
	}
	return events.Event{Type: events.EventWorkItemsChanged, Payload: p}, p.Instance
}

func heardWorkConditions(content string) (ev events.Event, instance string) {
	var told workConditionsTold
	if json.Unmarshal([]byte(content), &told) != nil {
		return ev, ""
	}
	return events.Event{Type: events.EventWorkConditionsChanged, Payload: events.CardsPayload{TaskIDs: append([]string{}, told.TaskIDs...)}}, told.Instance
}
