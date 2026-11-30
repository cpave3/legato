package service

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
)

// reader is an engine in a process that does not compute.
func (f *engineFixture) reader() *WorkEngine {
	return NewWorkEngine(f.db, WorkEngineOptions{Now: func() time.Time { return f.now }})
}

// event works out one card as an event that names it does.
func (f *engineFixture) event(card string) {
	f.t.Helper()
	f.sweep()
	f.ok(f.engine.Recompute(context.Background(), []string{card}, "workflow"))
}

func sourceNamed(t *testing.T, sources []WorkSource, name string) WorkSource {
	t.Helper()
	for _, s := range sources {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no source %s in %+v", name, sources)
	return WorkSource{}
}

// wantServed says as of when an engine serves the card, its list and the
// agents' and runs' facts, and whether those are behind, in every answer it
// gives.
func (f *engineFixture) wantServed(engine *WorkEngine, card string, swept time.Time, behind bool) {
	f.t.Helper()
	ctx := context.Background()
	items, err := engine.List(ctx)
	f.ok(err)
	if !items.AsOf.Equal(swept) {
		f.t.Errorf("the list is as of %s, want the last sweep, %s", items.AsOf, swept)
	}
	sources, err := engine.Sources(ctx)
	f.ok(err)
	for _, name := range []string{WorkSourceAgents, WorkSourceRuns} {
		if s := sourceNamed(f.t, sources, name); !s.ReadAt.Equal(swept) || s.Behind != behind {
			f.t.Errorf("%s: %+v, want read at %s, behind %v", name, s, swept, behind)
		}
	}
	item, err := engine.Get(ctx, card)
	f.ok(err)
	shown, err := engine.Show(ctx, card)
	f.ok(err)
	carried, err := engine.Carried(ctx, card)
	f.ok(err)
	listed := items.Items[slices.IndexFunc(items.Items, func(i WorkItem) bool { return i.TaskID == card })]
	for way, got := range map[string][]string{"Get": item.Behind, "List": listed.Behind, "Show": shown.Behind, "Carried": carried.Behind} {
		if slices.Contains(got, WorkSourceAgents) != behind || slices.Contains(got, WorkSourceRuns) != behind {
			f.t.Errorf("%s: behind %v, want agents and runs behind: %v", way, got, behind)
		}
	}
}

// Only a sweep reads every item: an event's recompute of one card moves on
// neither the list's time nor the agents' and runs', here or in a process
// that hears of it.
func TestOneRecomputeIsNoSweep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("card", "other")
	f.sweepAll()
	swept := f.now
	reader := f.reader()
	f.now = f.now.Add(30 * time.Second)
	f.run("wr-1", "card", "")
	f.event("card")
	for _, p := range f.told {
		reader.Heard(p)
	}
	for _, engine := range []*WorkEngine{f.engine, reader} {
		f.wantServed(engine, "card", swept, false)
		card, err := engine.Get(ctx, "card")
		f.ok(err)
		other, err := engine.Get(ctx, "other")
		f.ok(err)
		if !card.AsOf.Equal(f.now) || !other.AsOf.Equal(swept) {
			t.Errorf("the card is as of %s and the other %s, want %s and %s", card.AsOf, other.AsOf, f.now, swept)
		}
	}
}

// An owner that died is seen in every answer of a process that only serves:
// its last sweep is too old for the agents' and runs' facts, whatever one
// event wrote after it.
func TestAnOwnerThatDiedLeavesItsItemsBehind(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	reader := f.reader()
	f.task("card")
	f.sweepAll()
	swept := f.now
	f.now = f.now.Add(time.Minute)
	f.run("wr-1", "card", "")
	f.event("card")
	for _, p := range f.told {
		reader.Heard(p)
	}
	f.now = swept.Add(workEngineLate)
	f.wantServed(reader, "card", swept, false)
	f.now = f.now.Add(time.Second)
	f.wantServed(reader, "card", swept, true)
}

// A process that has heard no sweep never says its items are fresh: it knows
// no more than when the newest row was written, as it found it, and an event
// it hears of is no sweep.
func TestAProcessThatHeardNoSweepIsBehind(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	f.sweepAll()
	written := f.now
	reader := f.reader()
	f.wantServed(reader, "card", written, true)
	f.now = f.now.Add(10 * time.Second)
	f.run("wr-1", "card", "")
	f.event("card")
	reader.Heard(f.told[len(f.told)-1])
	f.wantServed(reader, "card", written, true)
	f.sweepAll()
	reader.Heard(f.told[len(f.told)-1])
	f.wantServed(reader, "card", f.now, false)
}

// One item shown has the kept state with its own time, and facts that are
// read as it is shown, which say so apart.
func TestAnItemIsShownWithTheTimeOfItsStateAndOfItsFacts(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	f.sweepAll()
	swept := f.now
	f.now = f.now.Add(40 * time.Second)
	view, err := f.engine.Show(context.Background(), "card")
	f.ok(err)
	if !view.AsOf.Equal(swept) || view.FactsReadAt == nil || !view.FactsReadAt.Equal(f.now) || !view.Facts.ReadAt.Equal(f.now) {
		t.Errorf("as of %s, facts read at %v; want %s and %s", view.AsOf, view.FactsReadAt, swept, f.now)
	}
	if s := sourceNamed(t, view.Sources, WorkSourceAgents); !s.ReadAt.Equal(swept) || s.Behind {
		t.Errorf("agents %+v, want read with the state", s)
	}
}

// A write of more items than are named is told as a resync, with none.
func TestAWriteOfManyItemsNamesNone(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	for i := range WorkItemsNamed + 1 {
		f.exec(`INSERT INTO tasks (id, title, status, created_at, updated_at) VALUES (?, 'A card', 'Doing', '2026-11-30 05:00:00', '2026-11-30 05:00:00')`, fmt.Sprintf("c-%03d", i))
	}
	f.sweepAll()
	if told := f.told[0]; len(told.TaskIDs) != 0 || !told.Resync || !told.Sweep || told.Revision == 0 {
		t.Errorf("told %+v, want a resync that names none", told)
	}
	f.run("wr-1", "c-001", "")
	f.sweepAll()
	if told := f.told[1]; !slices.Equal(told.TaskIDs, []string{"c-001"}) || told.Resync {
		t.Errorf("told %+v, want the card", told)
	}
}

// The times a process hears out of order never go back.
func TestTimesHeardOutOfOrderNeverGoBack(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	f.sweepAll()
	reader := f.reader()
	for _, after := range []time.Duration{40 * time.Second, 20 * time.Second} {
		reader.Heard(events.WorkItemsChangedPayload{TaskIDs: []string{"card"}, AsOf: f.now.Add(after)})
	}
	item, err := reader.Get(context.Background(), "card")
	f.ok(err)
	if !item.AsOf.Equal(f.now.Add(40 * time.Second)) {
		t.Errorf("as of %s, want %s", item.AsOf, f.now.Add(40*time.Second))
	}
}

// A card one of whose runs cannot be read keeps its last state and time, and
// is logged; every other is worked out, and it is again once it can be read.
func TestAnItemThatCannotBeReadKeepsItsLastRow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("card", "other")
	f.run("wr-1", "card", "")
	f.sweepAll()
	read := f.now
	reader := f.reader()
	reader.Heard(f.told[0])

	f.exec(`UPDATE workflow_steps SET step_order = 'x' WHERE run_id = 'wr-1'`)
	f.run("wr-2", "other", "")
	for range 2 {
		f.now = f.now.Add(90 * time.Second)
		f.sweepAll()
		reader.Heard(f.told[len(f.told)-1])
	}
	f.wantState("other", WorkBuilding)
	for _, engine := range []*WorkEngine{f.engine, reader} {
		card, err := engine.Get(ctx, "card")
		f.ok(err)
		other, err := engine.Get(ctx, "other")
		f.ok(err)
		if card.State != WorkBuilding || !card.AsOf.Equal(read) || !slices.Contains(card.Behind, WorkSourceRuns) {
			t.Errorf("the card is %s as of %s, behind %v; want building as of %s, behind", card.State, card.AsOf, card.Behind, read)
		}
		if !other.AsOf.Equal(f.now) || len(other.Behind) != 0 {
			t.Errorf("the other is as of %s, behind %v", other.AsOf, other.Behind)
		}
	}
	if log, _ := f.engine.History(ctx, "card", 10); len(log) != 1 {
		t.Errorf("history %+v, want no change", log)
	}
	if len(f.engine.unreadLogged) != 1 {
		t.Errorf("logged %v, want the card once", f.engine.unreadLogged)
	}

	f.exec(`UPDATE workflow_steps SET step_order = 0 WHERE run_id = 'wr-1'`)
	f.sweepAll()
	if card := f.wantState("card", WorkBuilding); !card.AsOf.Equal(f.now) || len(card.Behind) != 0 || len(f.engine.unreadLogged) != 0 {
		t.Errorf("then %+v, logged %v", card, f.engine.unreadLogged)
	}
}

// A state that cannot be read is an error, never no state.
func TestAStateThatCannotBeReadIsNotNoState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("card")
	if work, err := f.engine.Carried(ctx, "card"); work != nil || err != nil {
		t.Errorf("none worked out: %+v, %v", work, err)
	}
	f.sweepAll()
	f.exec(`ALTER TABLE work_items RENAME TO gone`)
	if work, err := f.engine.Carried(ctx, "card"); work != nil || err == nil {
		t.Errorf("unreadable: %+v, %v; want an error", work, err)
	}
}
