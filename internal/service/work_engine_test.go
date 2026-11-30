package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// engineFixture is a store with threads, its links and the engine after
// them, on one clock.
type engineFixture struct {
	*linkFixture
	engine *WorkEngine
	// computed are the cards of each recompute, in order; told what other
	// processes were told.
	computed [][]string
	told     []events.WorkItemsChangedPayload
}

func newEngineFixture(t *testing.T) *engineFixture {
	t.Helper()
	f := &engineFixture{linkFixture: newLinkFixture(t)}
	f.engine = NewWorkEngine(f.db, WorkEngineOptions{
		Now:     func() time.Time { return f.now },
		OwnRepo: "Acme/Widget",
		Tell:    func(p events.WorkItemsChangedPayload) { f.told = append(f.told, p) },
		Compare: func(_ context.Context, computed []WorkComputed) {
			var cards []string
			for _, c := range computed {
				cards = append(cards, c.Item.TaskID)
			}
			f.computed = append(f.computed, cards)
		},
	})
	f.links.After = f.engine.Linked
	return f
}

func (f *engineFixture) sweepAll() { f.links.SweepNow(context.Background()) }

func (f *engineFixture) list() WorkItems {
	f.t.Helper()
	items, err := f.engine.List(context.Background())
	f.ok(err)
	return items
}

func (f *engineFixture) wantState(card, state string) WorkItem {
	f.t.Helper()
	item, err := f.engine.Get(context.Background(), card)
	if err != nil {
		f.t.Fatalf("%s: %v", card, err)
	}
	if item.State != state {
		f.t.Fatalf("%s is %s by %s (%s), want %s", card, item.State, item.Rule, item.Reason, state)
	}
	return *item
}

// A sweep works out every card, and the next writes nothing while nothing
// changed: only its time goes on.
func TestASweepWritesOnlyWhatChanged(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("building", "parked")
	f.run("wr-1", "building", "")
	f.sweepAll()
	first := f.list()
	if len(first.Items) != 2 || first.Revision == 0 || !first.AsOf.Equal(f.now) {
		t.Fatalf("items %+v", first)
	}
	f.wantState("parked", WorkParked)
	item := f.wantState("building", WorkBuilding)
	if item.Key != "building" || item.Title != "Test building" || item.Column != "Doing" || item.Lane != WorkLaneMoving || item.Reason == "" {
		t.Errorf("item %+v", item)
	}
	stored, err := f.db.GetWorkItem(context.Background(), "building")
	f.ok(err)

	f.now = f.now.Add(time.Minute)
	f.sweepAll()
	second := f.list()
	if second.Revision != first.Revision || !second.AsOf.Equal(f.now) || !second.Items[0].AsOf.Equal(f.now) {
		t.Errorf("revision %d as of %s, want %d as of %s", second.Revision, second.AsOf, first.Revision, f.now)
	}
	again, err := f.db.GetWorkItem(context.Background(), "building")
	f.ok(err)
	if *again != *stored {
		t.Errorf("the row was written again: %+v, was %+v", again, stored)
	}
	if log, _ := f.engine.History(context.Background(), "building", 10); len(log) != 1 || log[0].ToState != WorkBuilding || log[0].Cause != workCauseSweep {
		t.Errorf("history %+v", log)
	}
	if last := f.told[len(f.told)-1]; len(last.TaskIDs) != 0 || !last.Sweep || !last.AsOf.Equal(f.now) {
		t.Errorf("told %+v, want the sweep's time and no card", last)
	}
}

// What no event announced, the sweep finds.
func TestTheSweepFindsAChangeNoEventAnnounced(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	f.sweepAll()
	f.wantState("card", WorkParked)
	f.run("wr-1", "card", "")
	f.now = f.now.Add(time.Minute)
	f.sweepAll()
	f.wantState("card", WorkBuilding)
	log, err := f.engine.History(context.Background(), "card", 10)
	f.ok(err)
	if len(log) != 2 || log[0].FromState != WorkParked || log[0].ToState != WorkBuilding || log[0].Reason == "" || log[0].At != f.now.Format(time.RFC3339) {
		t.Errorf("history %+v", log)
	}
	if last := f.told[len(f.told)-1]; !slices.Equal(last.TaskIDs, []string{"card"}) || last.Revision != f.list().Revision {
		t.Errorf("told %+v, want the card at the last revision", last)
	}
}

// An event works out the card it names and no other, once for all the
// events of a moment.
func TestEventsWorkOutTheirCardOnceAndNoOther(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card", "bystander")
	f.sweepAll()
	f.computed = nil
	computed := make(chan []WorkComputed, 8)
	f.engine.opts.Compare = func(_ context.Context, c []WorkComputed) { computed <- c }
	bus := events.New()
	defer f.links.Watch(context.Background(), bus, func() bool { return true })()
	f.run("wr-1", "card", "")
	f.run("wr-2", "bystander", "")
	for range 5 {
		bus.Publish(events.Event{Type: events.EventAgentActivityChanged, Payload: events.AgentActivityChangedPayload{TaskID: "card"}})
	}
	bus.Publish(events.Event{Type: events.EventWorkflowChanged, Payload: events.WorkflowChangedPayload{RunID: "wr-1"}})
	got := <-computed
	if len(got) != 1 || got[0].Item.TaskID != "card" || !got[0].Changed || got[0].Before == nil || got[0].Before.State != WorkParked || len(got[0].Facts.Runs) != 1 {
		t.Fatalf("computed %+v, want the card alone, from parked", got)
	}
	f.wantState("card", WorkBuilding)
	f.wantState("bystander", WorkParked)
	select {
	case more := <-computed:
		t.Errorf("computed again: %+v", more)
	case <-time.After(2 * workLinkCoalesce):
	}
	log, err := f.engine.History(context.Background(), "card", 1)
	f.ok(err)
	if log[0].Cause != "agent activity, workflow" {
		t.Errorf("caused by %q", log[0].Cause)
	}
}

// Two processes on one database: one computes, the other serves what it
// wrote, at its revision and time.
func TestAnotherProcessServesWhatTheOwnerComputed(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	other := NewWorkEngine(f.db, WorkEngineOptions{Now: func() time.Time { return f.now }})
	bus := events.New()
	defer other.Watch(context.Background(), bus)()
	f.task("card")
	f.run("wr-1", "card", "")
	f.sweepAll()
	f.now = f.now.Add(time.Minute)
	f.sweepAll() // nothing to write
	for _, p := range f.told {
		bus.Publish(events.Event{Type: events.EventWorkItemsChanged, Payload: p})
	}
	f.eventually("the other process has not heard of the last sweep", func() bool { return other.AsOf().Equal(f.now) })
	mine := f.list()
	theirs, err := other.List(context.Background())
	f.ok(err)
	if theirs.Revision != mine.Revision || !theirs.AsOf.Equal(mine.AsOf) || len(theirs.Items) != 1 || theirs.Items[0].State != WorkBuilding || theirs.Items[0].Revision != mine.Items[0].Revision {
		t.Errorf("serves %+v, want %+v", theirs, mine)
	}
	facts, err := other.Facts(context.Background(), "card")
	if err != nil || len(facts.Runs) != 1 {
		t.Errorf("facts %+v, %v", facts, err)
	}
}

// A process that has heard nothing yet serves the rows as of when they were
// written.
func TestAProcessThatHeardNothingServesTheRowsOwnTime(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	f.sweepAll()
	items, err := NewWorkEngine(f.db, WorkEngineOptions{}).List(context.Background())
	f.ok(err)
	if !items.AsOf.Equal(f.now) || !items.Items[0].AsOf.Equal(f.now) {
		t.Errorf("as of %s, want %s", items.AsOf, f.now)
	}
}

// A card that goes takes its item with it, and that is told.
func TestACardThatGoesTakesItsItem(t *testing.T) {
	t.Parallel()
	for name, gone := range map[string]string{
		"deleted":  `DELETE FROM tasks WHERE id = 'card'`,
		"archived": `UPDATE tasks SET archived_at = datetime('now') WHERE id = 'card'`,
	} {
		for way, again := range map[string]func(f *engineFixture){
			"by its event": func(f *engineFixture) { f.engine.Linked(context.Background(), WorkLinked{Cards: []string{"card"}}) },
			"by the sweep": func(f *engineFixture) { f.sweepAll() },
		} {
			t.Run(name+" "+way, func(t *testing.T) {
				t.Parallel()
				f := newEngineFixture(t)
				f.task("card", "other")
				f.sweepAll()
				f.exec(gone)
				again(f)
				if _, err := f.engine.Get(context.Background(), "card"); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("the item: %v, want none", err)
				}
				if last := f.told[len(f.told)-1]; !slices.Equal(last.TaskIDs, []string{"card"}) {
					t.Errorf("told %+v", last)
				}
				if f.wantState("other", WorkParked); len(f.list().Items) != 1 {
					t.Error("another item went too")
				}
			})
		}
	}
}

// An ephemeral task is a work item while something of it is live; a run's
// own task, a swarm part and a Reeve session never are.
func TestWhichTasksAreWorkItems(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card", "reeve")
	f.exec(`UPDATE tasks SET kind = ? WHERE id = 'reeve'`, store.TaskKindReeve)
	f.run("wr-1", "card", "")
	f.exec(`INSERT INTO swarm_subtasks (id, parent_task_id, title) VALUES ('st-1', 'card', 'Part')`)
	scratch := f.ephemeral("scratch")
	idle := f.ephemeral("idle")
	f.session(store.Execution{ID: "ex-1", ExecutionTaskID: scratch}, store.ActivityWorking)
	f.sweepAll()
	var got []string
	for _, item := range f.list().Items {
		got = append(got, item.TaskID)
	}
	want := []string{"card", scratch}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("work items %v, want %v (and not %s)", got, want, idle)
	}
	f.engine.Linked(context.Background(), WorkLinked{Cards: []string{"st-1", "own-wr-1", "reeve", idle}})
	if n := len(f.list().Items); n != 2 {
		t.Errorf("%d items after being asked of tasks that are none", n)
	}
}

// A source that falls past its budget marks the item in a write of its own,
// with its state as it was; back in budget, the mark goes.
func TestAnItemIsMarkedWhenASourceFallsBehind(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	f.track("card", "feat-7", 7)
	f.status(7, "open", "sha-7", f.now)
	f.sweepAll()
	if item := f.wantState("card", WorkReadyToMerge); len(item.Behind) != 0 {
		t.Fatalf("behind %v", item.Behind)
	}
	f.now = f.now.Add(WorkSourceBudgets[WorkSourceGitHub] + time.Second)
	f.sweepAll()
	if item := f.wantState("card", WorkReadyToMerge); !slices.Equal(item.Behind, []string{WorkSourceGitHub}) {
		t.Errorf("behind %v, want GitHub", item.Behind)
	}
	f.status(7, "open", "sha-7", f.now)
	f.sweepAll()
	if item := f.wantState("card", WorkReadyToMerge); len(item.Behind) != 0 {
		t.Errorf("behind %v after a read", item.Behind)
	}
	if log, _ := f.engine.History(context.Background(), "card", 10); len(log) != 1 {
		t.Errorf("history %+v, want no change of state", log)
	}
}

// A pull request and a ticket read again on their schedules are never behind
// between two reads: no sweep writes, up to the last moment a read may be
// due and kept.
func TestASourceReadOnItsScheduleIsNeverBehind(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	prs, tickets := 10*time.Minute, 20*time.Minute // PR tracking's default, and a ticket sync past its budget's floor
	f.engine.opts.Budgets = NewWorkBudgets(prs, map[string]time.Duration{"burnlite": tickets})
	f.task("card")
	f.exec(`UPDATE tasks SET provider = 'burnlite', remote_id = 'LEG-1' WHERE id = 'card'`)
	f.track("card", "feat-7", 7)
	read, synced := f.now, f.now
	f.status(7, "open", "sha-7", read)
	sync := func() {
		f.ok(f.db.SetInstanceValue(context.Background(), ticketReadKey("burnlite"), synced.Format(time.RFC3339)))
	}
	sync()
	f.sweepAll()
	first := f.list().Revision
	for range 3 * 60 {
		// A sweep just before the reads that are due: each is found due on
		// the tick after its interval, and kept some seconds on.
		f.now = f.now.Add(time.Minute)
		f.sweepAll()
		if item := f.wantState("card", WorkReadyToMerge); len(item.Behind) != 0 {
			t.Fatalf("behind %v with a pull request read %s ago and tickets %s", item.Behind, f.now.Sub(read), f.now.Sub(synced))
		}
		if f.now.Sub(read) > prs {
			read = f.now.Add(30 * time.Second)
			f.status(7, "open", "sha-7", read)
		}
		if f.now.Sub(synced) >= 2*tickets {
			synced = f.now.Add(30 * time.Second)
			sync()
		}
	}
	if last := f.list().Revision; last != first {
		t.Errorf("%d writes of an item nothing changed", last-first)
	}
	// No read at all: behind once the schedule was missed.
	f.now = read.Add(prs + prStatusDueEvery + workReadTakes + time.Second)
	f.sweepAll()
	if item := f.wantState("card", WorkReadyToMerge); !slices.Contains(item.Behind, WorkSourceGitHub) {
		t.Errorf("behind %v, want GitHub", item.Behind)
	}
}

// No schedule takes a budget below the ticket's floor.
func TestABudgetIsNeverBelowItsFloor(t *testing.T) {
	t.Parallel()
	for _, b := range []WorkBudgets{{}, NewWorkBudgets(time.Minute, map[string]time.Duration{"jira": time.Minute})} {
		if github, jira, agents := b.of(WorkSourceGitHub, ""), b.of(WorkSourceTickets, "jira"), b.of(WorkSourceAgents, ""); github != 10*time.Minute || jira != 15*time.Minute || agents != time.Minute {
			t.Errorf("%+v: GitHub %s, tickets %s, agents %s", b, github, jira, agents)
		}
	}
}

// The sources as a whole: what the engine computed and when each other
// source was read.
func TestTheEnginesSources(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	f.track("card", "feat-7", 7)
	f.track("card", "feat-8", 8)
	read := f.now.Add(-4 * time.Minute)
	f.status(7, "open", "sha-7", read)
	f.status(8, "open", "sha-8", f.now)
	f.ok(f.db.SetInstanceValue(context.Background(), ticketReadKey("jira"), f.now.Add(-16*time.Minute).Format(time.RFC3339)))
	f.sweepAll()
	f.now = f.now.Add(workEngineLate)
	sources, err := f.engine.Sources(context.Background())
	f.ok(err)
	byName := map[string]WorkSource{}
	for _, s := range sources {
		byName[s.Name] = s
	}
	if s := byName[WorkSourceGitHub]; !s.ReadAt.Equal(read) || s.Behind {
		t.Errorf("GitHub %+v, want the oldest read, in budget", s)
	}
	if s := byName[WorkSourceTickets]; !s.Behind || s.Of != "jira" {
		t.Errorf("tickets %+v, want behind", s)
	}
	if byName[WorkSourceAgents].Behind || byName[WorkSourceRuns].Behind {
		t.Errorf("agents %+v, runs %+v: the next sweep is not late yet", byName[WorkSourceAgents], byName[WorkSourceRuns])
	}
	f.now = f.now.Add(time.Second)
	if sources, _ = f.engine.Sources(context.Background()); !sources[0].Behind || sources[0].Name != WorkSourceAgents {
		t.Errorf("%+v, want agents behind once the engine has missed a sweep", sources[0])
	}
}

// Done leaves its lane when the day ends, with no event.
func TestTheSweepTakesDoneOutOfItsLaneAtMidnight(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	f.exec(`UPDATE tasks SET status = 'Done', created_at = '2026-11-30 05:00:00' WHERE id = 'card'`)
	f.sweepAll()
	if item := f.wantState("card", WorkDone); item.Lane != WorkLaneDone {
		t.Errorf("lane %q on the day", item.Lane)
	}
	f.now = f.now.Add(24 * time.Hour)
	f.sweepAll()
	if item := f.wantState("card", WorkDone); item.Lane != "" {
		t.Errorf("lane %q the day after", item.Lane)
	}
}

// Changes are kept 90 days.
func TestTheSweepPrunesTheLog(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	f.sweepAll()
	f.now = f.now.Add(workStateLogKept + time.Hour)
	f.run("wr-1", "card", "")
	f.sweepAll()
	if log, err := f.engine.History(context.Background(), "card", 10); err != nil || len(log) != 1 || log[0].FromState != WorkParked {
		t.Errorf("history %+v, %v; want the new change only", log, err)
	}
}

// What was declared and cleared goes with the log of states.
func TestClearedConditionsGoWithTheLog(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("card")
	old := f.declared("card", WorkPredicateMerged, "acme/widget#1")
	f.ok(f.db.ClearWorkCondition(ctx, old, "operator", f.now.Add(-workStateLogKept-time.Second)))
	kept := f.declared("card", WorkPredicateMerged, "acme/widget#2")
	f.ok(f.db.ClearWorkCondition(ctx, kept, "operator", f.now.Add(-workStateLogKept)))
	f.sweepAll()
	if _, err := f.db.GetWorkCondition(ctx, old); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("kept past its time: %v", err)
	}
	if _, err := f.db.GetWorkCondition(ctx, kept); err != nil {
		t.Errorf("dropped before its time: %v", err)
	}
}
