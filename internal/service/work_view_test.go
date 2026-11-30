package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// The view lists the items of the lanes, whose counts add up to them, and
// counts the parked ones; one done before today is in neither.
func TestTheViewListsTheLanesAndCountsTheParked(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.engine.opts.Untied = f.links.Untied
	f.engine.opts.Load = func(context.Context) (AgentLoad, error) { return AgentLoad{CPUs: 8}, nil }
	f.task("building", "parked", "asks", "done", "old")
	f.exec(`UPDATE tasks SET status = 'doing' WHERE id = 'parked'`)
	f.task("backlog")
	f.exec(`UPDATE tasks SET status = 'Backlog' WHERE id = 'backlog'`)
	f.run("wr-1", "building", "")
	f.run("wr-2", "", "") // tied to no card
	f.run("wr-3", "asks", "")
	f.exec(`UPDATE workflow_runs SET status = 'waiting' WHERE id = 'wr-3'`)
	f.exec(`UPDATE workflow_steps SET status = 'waiting_manual' WHERE run_id = 'wr-3'`)
	f.exec(`UPDATE tasks SET status = 'Done', created_at = '2026-11-30 05:00:00' WHERE id = 'done'`)
	f.exec(`UPDATE tasks SET status = 'Done', created_at = '2026-11-28 05:00:00' WHERE id = 'old'`)
	f.sweepAll()

	view, err := f.engine.View(context.Background())
	f.ok(err)
	listed := map[string]int{}
	for _, item := range view.Items {
		listed[item.Lane]++
	}
	want := map[string]int{WorkLaneNeedsYou: 1, WorkLaneStalled: 0, WorkLaneBlocked: 0, WorkLaneMoving: 1, WorkLaneDone: 1}
	for lane, n := range want {
		if view.Lanes[lane] != n || listed[lane] != n {
			t.Errorf("%s: %d counted, %d listed, want %d", lane, view.Lanes[lane], listed[lane], n)
		}
	}
	if len(view.Items) != 3 || len(view.Lanes) != len(want) || view.Parked != 2 || view.ParkedStarted != 1 {
		t.Errorf("items %+v, lanes %v, parked %d, %d of them started", view.Items, view.Lanes, view.Parked, view.ParkedStarted)
	}
	if len(view.Untied) != 1 || view.Untied[0].ThreadID != "wr-2" {
		t.Errorf("untied %+v", view.Untied)
	}
	if view.Load == nil || view.Load.CPUs != 8 || len(view.Sources) == 0 || view.Revision == 0 || !view.AsOf.Equal(f.now) {
		t.Errorf("view %+v", view)
	}

	// A sweep that changes nothing: the revision stays, the time goes on.
	f.now = f.now.Add(time.Minute)
	f.sweepAll()
	if again, err := f.engine.View(context.Background()); err != nil || again.Revision != view.Revision || !again.AsOf.Equal(f.now) {
		t.Errorf("then %d as of %s, %v", again.Revision, again.AsOf, err)
	}
}

// One item is shown with the facts it rests on, its rule and its changes.
func TestOneItemIsShownWithItsFactsAndHistory(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	f.sweepAll()
	f.run("wr-1", "card", "")
	f.sweepAll()
	view, err := f.engine.Show(context.Background(), "card")
	f.ok(err)
	if view.State != WorkBuilding || view.Rule == "" || view.Facts == nil || len(view.Facts.Runs) != 1 || len(view.Sources) == 0 {
		t.Errorf("view %+v", view)
	}
	if len(view.History) != 2 || view.History[0].FromState != WorkParked || view.History[0].ToState != WorkBuilding {
		t.Errorf("history %+v", view.History)
	}
	if _, err := f.engine.Show(context.Background(), "nobody"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no item: %v", err)
	}
}
