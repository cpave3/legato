package service

import (
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// A proposed design is a decision for the operator, as a proposed plan is
// (LEG-768): it opens the design's canvas, and a verdict clears it.
func TestAProposedDesignNeedsYou(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	f.session(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"}, store.ActivityWorking)
	at := f.now.Format(time.RFC3339)
	f.exec(`INSERT INTO designs (id, task_id, name, title, status, latest_revision, updated_at) VALUES ('dz-1', 'card', 'sidebar', 'Sidebar', 'proposed', 2, ?)`, at)
	f.sweepAll()
	item := f.item("card")
	if item.Lane != WorkLaneNeedsYou || item.Decision == nil {
		t.Fatalf("item %+v", item)
	}
	d := item.Decision
	if d.ID != "plan:design:dz-1@2" || d.Verb != "Open design" || d.Target != "/designs/dz-1" || d.Reason != `The design "Sidebar" waits for your verdict` {
		t.Fatalf("decision %+v", d)
	}

	if signal := workAttentionInput(&item, d).SignalKind; signal != AttentionSignalWorkDesign {
		t.Fatalf("signal %s", signal)
	}

	f.now = f.now.Add(5 * time.Minute)
	f.exec(`UPDATE designs SET status = 'approved', approved_at = ?`, f.now.Format("2006-01-02 15:04:05"))
	f.linked("card")
	if item := f.item("card"); item.Decision != nil && item.Decision.ID == d.ID {
		t.Fatalf("after the verdict: %+v", item.Decision)
	}
	f.wantLogged("card", "entered plan:design:dz-1@2", "decided plan:design:dz-1@2")
}
