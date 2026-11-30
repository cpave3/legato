package service

import (
	"context"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// WorkItemsNamed is how many work items one EventWorkItemsChanged names: one
// of more names none, and says everything may have changed (Resync).
const WorkItemsNamed = 200

// LimitWorkItems keeps what a write or sweep is told with to WorkItemsNamed
// work items. A sweep that could not read more than that many is none.
func LimitWorkItems(p events.WorkItemsChangedPayload) events.WorkItemsChangedPayload {
	if len(p.TaskIDs) > WorkItemsNamed {
		p.TaskIDs, p.Resync = nil, true
	}
	if len(p.Unread) > WorkItemsNamed {
		p.Unread, p.Sweep = nil, false
	}
	return p
}

// workTimes are when work items were read, as a process computed or heard:
// the last sweep, which is all of them but those it could not read, and
// those computed since.
type workTimes struct {
	mu     sync.Mutex
	swept  time.Time
	items  map[string]time.Time
	unread map[string]bool
	// floor is when the newest row was written, as a process that has heard
	// no sweep first found it.
	floor time.Time
}

// take records a write or sweep. One told late, or out of order, takes no
// time back.
func (t *workTimes) take(p events.WorkItemsChangedPayload) {
	t.mu.Lock()
	defer t.mu.Unlock()
	at := p.AsOf.UTC()
	if p.Sweep && !at.Before(t.swept) {
		kept, unread := map[string]time.Time{}, map[string]bool{}
		for _, id := range p.Unread {
			kept[id], unread[id] = t.of(id), true
		}
		maps.DeleteFunc(t.items, func(_ string, read time.Time) bool { return !read.After(at) })
		maps.Copy(t.items, kept)
		t.swept, t.unread = at, unread
	}
	if p.Sweep {
		return
	}
	for _, id := range p.TaskIDs {
		if at.After(t.of(id)) {
			t.items[id] = at
			delete(t.unread, id)
		}
	}
}

// of is when an item was last read, zero when this process does not know.
func (t *workTimes) of(id string) time.Time {
	if t.unread[id] || t.items[id].After(t.swept) {
		return t.items[id]
	}
	return t.swept
}

// served is when an item was last read, its row's own time at least.
func (t *workTimes) served(row store.WorkItemRow) time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.MaxFunc([]time.Time{t.of(row.TaskID), storeTime(row.AsOf)}, time.Time.Compare)
}

// AsOf is when every item was last computed, zero before this process did
// or heard.
func (e *WorkEngine) AsOf() time.Time {
	e.times.mu.Lock()
	defer e.times.mu.Unlock()
	return e.times.swept
}

// workSwept is the last sweep a process knows of. Late says the agents' and
// runs' facts of every item are behind: a sweep was missed, or none was
// heard of and At is only when the newest row was written.
type workSwept struct {
	At   time.Time
	Late bool
}

func (e *WorkEngine) lastSweep(ctx context.Context) (workSwept, error) {
	e.times.mu.Lock()
	defer e.times.mu.Unlock()
	if at := e.times.swept; !at.IsZero() {
		return workSwept{At: at, Late: e.opts.Now().Sub(at) > workEngineLate}, nil
	}
	if e.times.floor.IsZero() {
		newest, err := e.db.NewestWorkItem(ctx)
		if err != nil {
			return workSwept{}, err
		}
		e.times.floor = storeTime(newest)
	}
	return workSwept{At: e.times.floor, Late: true}, nil
}

// behind are the sources an item is served as behind: those its row says,
// and the agents and runs once their read is too old.
func (e *WorkEngine) behind(swept workSwept, item WorkItem) []string {
	if !swept.Late && e.opts.Now().Sub(item.AsOf) <= workEngineLate {
		return item.Behind
	}
	return append([]string{WorkSourceAgents, WorkSourceRuns}, item.Behind...)
}

// Heard takes in what the process that computes said: a process that does
// not compute serves its times by it.
func (e *WorkEngine) Heard(p events.WorkItemsChangedPayload) { e.times.take(p) }

// Watch hears what bus says of the engine's writes, until ctx ends or stop
// is called.
func (e *WorkEngine) Watch(ctx context.Context, bus *events.Bus) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	written := bus.Subscribe(events.EventWorkItemsChanged)
	go func() {
		defer bus.Unsubscribe(written)
		e.hear(ctx, written)
	}()
	return cancel
}

func (e *WorkEngine) hear(ctx context.Context, written <-chan events.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-written:
			p, _ := ev.Payload.(events.WorkItemsChangedPayload)
			e.Heard(p)
		}
	}
}

// logUnread logs the items whose facts could not be read, each once for as
// long as it fails the same way.
func (c *workCompute) logUnread() {
	logged := c.engine.unreadLogged
	for _, id := range c.cards {
		err := c.unread[id]
		switch {
		case err == nil:
			delete(logged, id)
		case logged[id] != err.Error():
			logged[id] = err.Error()
			log.Printf("work items: %s keeps its last state: %v", id, err)
		}
	}
}
