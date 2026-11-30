package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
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
	owning := startWork(ctx, &config.Config{}, db, events.New(), func() bool { return true }, func(_ context.Context, m ipc.Message) { sent <- m })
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
	if !workItemsHearer(db, own)(msg) || len(heard) != 0 {
		t.Error("a process acted on its own message")
	}
	mine, err := owner.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	msg.PID++
	workItemsHearer(db, theirs)(msg)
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

// workMessage is what another process of a Legato says its engine wrote.
func workMessage(t *testing.T, db *store.Store, p events.WorkItemsChangedPayload) ipc.Message {
	t.Helper()
	sent := make(chan ipc.Message, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	workItemsTeller(ctx, db, func(_ context.Context, m ipc.Message) { sent <- m })(p)
	msg := <-sent
	msg.PID++
	return msg
}

// Sockets are every Legato's of the user, whatever its data folder: another's
// work items, and the time of its sweeps, are none of this one's.
func TestWorkItemsOfAnotherDataFolderAreNotHeard(t *testing.T) {
	t.Parallel()
	mine, other := storetest.New(t), storetest.New(t)
	sweep := events.WorkItemsChangedPayload{TaskIDs: []string{"card"}, Revision: 7, AsOf: time.Now(), Sweep: true}
	bus := events.New()
	ch := bus.Subscribe(events.EventWorkItemsChanged)
	hear := workItemsHearer(mine, bus)
	for name, msg := range map[string]ipc.Message{
		"another's":     workMessage(t, other, sweep),
		"of no Legato":  {Type: ipcWorkItemsChanged, Content: `{"task_ids":["card"],"revision":7}`, PID: -1},
		"not a payload": {Type: ipcWorkItemsChanged, Content: `card`, PID: -1},
	} {
		if !hear(msg) {
			t.Errorf("%s: left to another handler", name)
		}
		if len(ch) != 0 {
			t.Errorf("%s was heard: %+v", name, <-ch)
		}
	}
	if !hear(workMessage(t, mine, sweep)) {
		t.Error("its own Legato's was left to another handler")
	}
	p, ok := drainEvent(t, ch).Payload.(events.WorkItemsChangedPayload)
	if !ok || p.Revision != 7 || len(p.TaskIDs) != 1 || p.TaskIDs[0] != "card" || !p.Sweep {
		t.Errorf("payload %+v", p)
	}
	if hear(ipc.Message{Type: "task_update", TaskID: "card"}) {
		t.Error("took a message that is not of work items")
	}
}

// Writes are sent one at a time and in order, whatever the wait: those made
// while one is sent go as one, at the last revision, with no time later than
// its first.
func TestWorkItemsAreToldInOrder(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sending, sent := make(chan struct{}), make(chan events.WorkItemsChangedPayload, 8)
	release := make(chan struct{})
	tell := workItemsTeller(ctx, storetest.New(t), func(_ context.Context, m ipc.Message) {
		sending <- struct{}{}
		<-release
		var p events.WorkItemsChangedPayload
		if err := json.Unmarshal([]byte(m.Content), &p); err != nil {
			t.Error(err)
		}
		sent <- p
	})
	at := time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)
	tell(events.WorkItemsChangedPayload{TaskIDs: []string{"a"}, Revision: 1, AsOf: at})
	<-sending
	tell(events.WorkItemsChangedPayload{TaskIDs: []string{"b"}, Revision: 2, AsOf: at.Add(time.Second)})
	tell(events.WorkItemsChangedPayload{TaskIDs: []string{"c", "b"}, Revision: 3, AsOf: at.Add(2 * time.Second)})
	close(release)
	<-sending
	first, second := <-sent, <-sent
	if first.Revision != 1 || second.Revision != 3 || !slices.Equal(second.TaskIDs, []string{"b", "c"}) || !second.AsOf.Equal(at.Add(time.Second)) || second.Sweep {
		t.Errorf("sent %+v then %+v", first, second)
	}
}

func TestToldTogether(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)
	many := func(from string) (ids []string) {
		for i := range service.WorkItemsNamed - 50 {
			ids = append(ids, fmt.Sprintf("%s-%d", from, i))
		}
		return ids
	}
	sweep := events.WorkItemsChangedPayload{Revision: 4, AsOf: at, Sweep: true, Unread: []string{"x"}}
	write := events.WorkItemsChangedPayload{TaskIDs: []string{"a"}, Revision: 5, AsOf: at.Add(time.Second)}
	for name, got := range map[string]events.WorkItemsChangedPayload{"a write after a sweep": toldTogether(sweep, write), "a sweep after a write": toldTogether(write, sweep)} {
		if !got.Sweep || !got.AsOf.Equal(at) || !slices.Equal(got.TaskIDs, []string{"a"}) || !slices.Equal(got.Unread, []string{"x"}) {
			t.Errorf("%s: %+v, want the sweep at its time", name, got)
		}
	}
	if got := toldTogether(events.WorkItemsChangedPayload{TaskIDs: many("a")}, events.WorkItemsChangedPayload{TaskIDs: many("b")}); !got.Resync || len(got.TaskIDs) != 0 {
		t.Errorf("too many together: %+v, want a resync", got)
	}
	if got := toldTogether(events.WorkItemsChangedPayload{Resync: true}, write); !got.Resync {
		t.Errorf("after a resync: %+v", got)
	}
}

// A condition declared in one process of a Legato reaches the others on its
// database, and no other Legato's.
func TestDeclaredConditionsAreToldToThisLegatosProcesses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mine, other := storetest.New(t), storetest.New(t)
	message := func(db *store.Store) ipc.Message {
		var sent ipc.Message
		workConditionsTeller(ctx, db, func(_ context.Context, m ipc.Message) { sent = m })([]string{"card"})
		return sent
	}
	bus := events.New()
	ch := bus.Subscribe(events.EventWorkConditionsChanged)
	hear := workItemsHearer(mine, bus)
	theirs, own, said := message(other), message(mine), message(mine)
	theirs.PID++
	said.PID++
	if !hear(theirs) || !hear(own) || !hear(ipc.Message{Type: ipcWorkConditionsChanged, Content: "card", PID: -1}) || len(ch) != 0 {
		t.Errorf("heard %d messages that were not for it, or left them", len(ch))
	}
	if !hear(said) {
		t.Error("its own Legato's was left to another handler")
	}
	if p, _ := drainEvent(t, ch).Payload.(events.CardsPayload); len(p.TaskIDs) != 1 || p.TaskIDs[0] != "card" {
		t.Errorf("payload %+v", p)
	}
	if workConditionsTeller(ctx, mine, nil) != nil {
		t.Error("tells with nothing to send with")
	}
}
