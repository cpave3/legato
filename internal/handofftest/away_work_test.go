package handofftest

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// workEngine is an instance's state engine, as startWork runs it in the
// process that serves the broker.
func workEngine(t testing.TB, db *store.Store, bus *events.Bus, clock *Clock) (*service.WorkEngine, *service.WorkLinks) {
	t.Helper()
	links := service.NewWorkLinks(db, nil)
	engine := service.NewWorkEngine(db, service.WorkEngineOptions{Now: clock.Now, Bus: bus})
	links.After = engine.Linked
	t.Cleanup(links.Watch(context.Background(), bus, func() bool { return true }))
	return engine, links
}

// workItem is a main's work item, after its links and state are worked out.
func workItem(t *testing.T, engine *service.WorkEngine, links *service.WorkLinks, taskID string) service.WorkItem {
	t.Helper()
	links.SweepNow(context.Background())
	item, err := engine.Get(context.Background(), taskID)
	if err != nil {
		t.Fatalf("the main's item: %v", err)
	}
	return *item
}

// A handed-off card carries the state its worker derived: the main serves
// it, with the worker's name and time, and derives none of its own.
func TestAWorkersCardShowsTheWorkersStateOnTheMain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var onWorker *service.WorkEngine
	var workerLinks *service.WorkLinks
	worker := StartWorker(t, WorkerOptions{Name: "vm-1", Wire: func(w *Worker) {
		onWorker, workerLinks = workEngine(t, w.Store, w.Bus, w.Clock)
		w.Handoffs.SetWork(onWorker)
	}})
	main := liveMain(t, worker)
	paired := Pair(t, main, worker)
	onMain, mainLinks := workEngine(t, main.Store, main.Bus, main.Clock)
	main.StartConnections()
	taskID, away := awayOn(t, main, worker, paired.InstanceID, "Fix it")
	eventually(t, "the connection", func() bool { return main.Connections.Connected(paired.InstanceID) })
	workerLinks.SweepNow(ctx)

	// Only the worker knows that the plan waits for a verdict: no event of
	// the handoff, the card or the agent says so.
	if _, err := worker.Store.DB().ExecContext(ctx, `INSERT INTO plans (id, task_id, title, status) VALUES ('pl-1', ?, 'How to fix it', 'proposed')`, away.WorkerTaskID); err != nil {
		t.Fatal(err)
	}
	worker.Clock.Advance(time.Minute)
	worker.Bus.Publish(events.Event{Type: events.EventPlanChanged, Payload: events.PlanChangedPayload{PlanID: "pl-1", TaskID: away.WorkerTaskID}})
	waitUp(t, 10*time.Second, "the worker's state on the main", func() bool {
		return workItem(t, onMain, mainLinks, taskID).State == service.WorkNeedsDecision
	})
	item, theirs := workItem(t, onMain, mainLinks, taskID), workItem(t, onWorker, workerLinks, away.WorkerTaskID)
	if item.Rule != service.WorkRuleOfWorker+theirs.Rule || item.Reason != theirs.Reason || item.Lane != theirs.Lane || !item.LastProgressAt.Equal(theirs.LastProgressAt) {
		t.Errorf("the main has %+v, the worker %+v", item, theirs)
	}
	if item.Worker == nil || item.Worker.Name != "vm-1" || item.Worker.InstanceID != paired.InstanceID || !item.Worker.AsOf.Equal(theirs.AsOf) {
		t.Errorf("worker %+v, want vm-1 as of %s", item.Worker, theirs.AsOf)
	}
	if len(item.Behind) != 0 {
		t.Errorf("behind %v", item.Behind)
	}

	// A pull carries it too.
	pull, err := worker.Handoffs.Pull(ctx, main.InstanceID())
	if err != nil || len(pull.Handoffs) != 1 || pull.Handoffs[0].Work == nil || pull.Handoffs[0].Work.State != service.WorkNeedsDecision {
		t.Fatalf("pull %+v, %v", pull, err)
	}

	// The worker's engine stops: its last state stays, and is marked so.
	worker.Clock.Advance(3 * time.Minute)
	eventually(t, "the mark on the main", func() bool {
		got, err := main.Store.GetAwayTask(ctx, away.HandoffID)
		return err == nil && got.LastSummary != nil && strings.Contains(*got.LastSummary, `"behind"`)
	})
	if item := workItem(t, onMain, mainLinks, taskID); item.State != service.WorkNeedsDecision || len(item.Behind) != 1 || item.Behind[0] != service.WorkSourceWorker {
		t.Errorf("item %+v, want its last state, behind on its worker", item)
	}
}

// A worker that sends no state, an older one or one whose engine has
// computed none, gives the summary the board shows.
func TestAWorkerWithNoStateGivesItsSummary(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{Name: "vm-1"})
	main := liveMain(t, worker)
	paired := Pair(t, main, worker)
	onMain, mainLinks := workEngine(t, main.Store, main.Bus, main.Clock)
	main.StartConnections()
	taskID, away := awayOn(t, main, worker, paired.InstanceID, "Fix it")
	eventually(t, "the connection", func() bool { return main.Connections.Connected(paired.InstanceID) })
	if err := worker.Agents.SetAgentActivity(ctx, away.WorkerTaskID, "working", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "working on the main", func() bool { return mainAway(t, main, taskID).View == service.AwayViewWorking })
	item := workItem(t, onMain, mainLinks, taskID)
	if item.Rule != service.WorkRuleAway || item.Reason != "Away on vm-1: working" || item.Worker == nil || item.Worker.Name != "vm-1" || !item.Worker.AsOf.IsZero() {
		t.Errorf("item %+v, worker %+v", item, item.Worker)
	}

	// One whose engine has computed nothing sends none either.
	engine := service.NewWorkEngine(worker.Store, service.WorkEngineOptions{})
	worker.Handoffs.SetWork(engine)
	pull, err := worker.Handoffs.Pull(ctx, main.InstanceID())
	if err != nil || len(pull.Handoffs) != 1 || pull.Handoffs[0].Work != nil {
		t.Errorf("pull %+v, %v", pull, err)
	}
}

// failingWork is an engine whose states cannot be read while it fails.
type failingWork struct{ fails atomic.Bool }

func (w *failingWork) Carried(context.Context, string) (*service.WorkerWork, error) {
	if w.fails.Load() {
		return nil, errors.New("the database is locked")
	}
	return &service.WorkerWork{WorkState: service.WorkState{State: service.WorkBuilding, Lane: service.WorkLaneMoving, Rule: service.WorkRuleAgentRunning, Conditions: []service.WorkCondition{}}}, nil
}

// A state the worker cannot read is no state it has not: its row is not
// sent, as a row or as gone, and no pull is answered without it, so the main
// keeps the state it has.
func TestAWorkerThatCannotReadAStateSendsNoRow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	work := &failingWork{}
	worker := StartWorker(t, WorkerOptions{Name: "vm-1", Wire: func(w *Worker) { w.Handoffs.SetWork(work) }})
	main := liveMain(t, worker)
	paired := Pair(t, main, worker)
	main.StartConnections()
	_, away := awayOn(t, main, worker, paired.InstanceID, "Fix it")
	kept := func() *service.WorkerWork { return mainAway(t, main, away.TaskID).Work }
	eventually(t, "the state on the main", func() bool { return kept() != nil })

	streaming, stop := context.WithCancel(ctx)
	defer stop()
	sent := make(chan service.HandoffStreamMessage, 16)
	go func() {
		_ = worker.Handoffs.Stream(streaming, main.InstanceID(), func(m service.HandoffStreamMessage) error { sent <- m; return nil })
	}()
	if first := <-sent; first.Type != service.HandoffStreamPull || len(first.Handoffs) != 1 {
		t.Fatalf("first %+v", first)
	}
	work.fails.Store(true)
	if err := worker.Agents.SetAgentActivity(ctx, away.WorkerTaskID, "waiting", ""); err != nil {
		t.Fatal(err)
	}
	if pull, err := worker.Handoffs.Pull(ctx, main.InstanceID()); err == nil {
		t.Errorf("a pull without it: %+v", pull)
	}
	if err := worker.Handoffs.Stream(streaming, main.InstanceID(), func(m service.HandoffStreamMessage) error { return errors.New("sent " + m.Type) }); err == nil || strings.HasPrefix(err.Error(), "sent") {
		t.Errorf("a stream opened without it: %v", err)
	}
	select {
	case m := <-sent:
		t.Errorf("sent %+v", m)
	case <-time.After(300 * time.Millisecond):
	}
	if got := kept(); got == nil || got.State != service.WorkBuilding || mainAway(t, main, away.TaskID).Lost != "" {
		t.Errorf("the main has %+v", got)
	}

	work.fails.Store(false)
	worker.Bus.Publish(events.Event{Type: events.EventWorkItemsChanged})
	select {
	case m := <-sent:
		if m.Type != service.HandoffStreamRow || m.Row.Activity != service.HandoffActivityWaiting || m.Row.Work == nil {
			t.Errorf("sent %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Error("the row was not sent once it could be read")
	}
}
