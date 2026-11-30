package handofftest

import (
	"context"
	"strings"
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
