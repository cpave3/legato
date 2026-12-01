package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// The operator and the Reeve read what the API serves; an agent its own item
// in full, and of the others the key, title and state, in a lane or in all.
func TestWhoReadsHowMuch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("mine", "theirs", "idle")
	f.session(store.Execution{ID: "ex-1", TaskID: "mine", ExecutionTaskID: "mine"}, store.ActivityWorking)
	f.session(store.Execution{ID: "ex-2", TaskID: "theirs", ExecutionTaskID: "theirs"}, store.ActivityWorking)
	f.sweepAll()
	same := func(got any, err error, want any) {
		t.Helper()
		f.ok(err)
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(want)
		if string(a) != string(b) {
			t.Errorf("read %s\nwant %s", a, b)
		}
	}
	for _, by := range []WorkCaller{OperatorCaller(), {Kind: WorkFromReeve, Name: "reeve"}} {
		view, err := f.engine.View(ctx)
		f.ok(err)
		got, err := f.engine.Read(ctx, by, "")
		same(got, err, view)
		moving, err := view.InLane("moving")
		f.ok(err)
		got, err = f.engine.Read(ctx, by, "moving")
		same(got, err, moving)
		if none, _ := view.InLane("needs"); len(none.Items) != 0 || len(moving.Items) != 2 || none.Lanes[WorkLaneMoving] != 2 {
			t.Errorf("lanes: %d moving, needs %+v", len(moving.Items), none)
		}
		item, err := f.engine.Show(ctx, "theirs")
		f.ok(err)
		got, err = f.engine.ReadItem(ctx, by, "theirs")
		same(got, err, item)
	}

	agent, err := f.engine.ReadingAgent(ctx, "ex-1")
	f.ok(err)
	got, err := f.engine.Read(ctx, agent, "")
	f.ok(err)
	view := got.(WorkAgentView)
	if view.Own == nil || view.Own.TaskID != "mine" || view.Own.Reason == "" || view.AsOf.IsZero() {
		t.Errorf("own: %+v", view.Own)
	}
	if raw, _ := json.Marshal(view.Others); string(raw) != `[{"key":"theirs","title":"Test theirs","state":"building"}]` {
		t.Errorf("others: %s", raw)
	}
	got, err = f.engine.Read(ctx, agent, "blocked")
	f.ok(err)
	if view := got.(WorkAgentView); view.Own != nil || len(view.Others) != 0 {
		t.Errorf("another lane: %+v", view)
	}
	own, err := f.engine.Show(ctx, "mine")
	f.ok(err)
	for _, name := range []string{"", "mine"} {
		got, err := f.engine.ReadItem(ctx, agent, name)
		same(got, err, own)
	}
	got, err = f.engine.ReadItem(ctx, agent, "theirs")
	f.ok(err)
	if raw, _ := json.Marshal(got); string(raw) != `{"key":"theirs","title":"Test theirs","state":"building"}` {
		t.Errorf("another's: %s", raw)
	}
	if _, err := f.engine.ReadItem(ctx, agent, "nothing"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("none: %v", err)
	}
	if _, err := f.engine.Read(ctx, agent, "queued"); !errors.Is(err, ErrWorkLane) {
		t.Errorf("a lane there is not: %v", err)
	}
	if _, err := f.engine.ReadingAgent(ctx, "ex-none"); !errors.Is(err, ErrConditionNotAllowed) {
		t.Errorf("no agent: %v", err)
	}
	if by, ok := f.engine.ReeveCaller(ctx, "ex-1"); ok {
		t.Errorf("an agent is the Reeve: %+v", by)
	}
}
